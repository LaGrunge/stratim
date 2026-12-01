// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// StallBudget says that a step goes silent for longer than its stall_after
// and writes again: the server tells it stalled once it was silent for its
// stall_after, at most MaxLateSeconds later, and then resumed.
type StallBudget struct {
	Workflow string `json:"workflow"`
	Step     string `json:"step"`
	// StallAfterSeconds is the step's stall_after in the config.
	StallAfterSeconds int64 `json:"stall_after_seconds"`
	// MaxLateSeconds is how much later than that the step.stalled may come,
	// by the silence it tells: the server looks at the steps every few
	// seconds, and the last output reaches it a little after it was written.
	MaxLateSeconds int64 `json:"max_late_seconds"`
	// Note says why the budget is what it is; the check does not read it.
	Note string `json:"note,omitempty"`
}

func (b StallBudget) validate(workflows map[string]WorkflowBudget) []error {
	var errs []error
	if _, ok := workflows[b.Workflow]; !ok {
		errs = append(errs, fmt.Errorf("stall of %s/%s: workflow %s has no budget", b.Workflow, b.Step, b.Workflow))
	}
	if b.Step == "" {
		errs = append(errs, fmt.Errorf("stall in %s needs a step", b.Workflow))
	}
	if b.StallAfterSeconds <= 0 || b.MaxLateSeconds <= 0 {
		errs = append(errs, fmt.Errorf("stall of %s/%s needs a positive stall_after_seconds and max_late_seconds", b.Workflow, b.Step))
	}
	return errs
}

// stallSource yields the step.stalled and step.resumed events of a pipeline
// the server still keeps, in their order.
type stallSource func(pipelineID int64) ([]*woodpecker.PipelineEvent, error)

// CheckStalls checks that the step of each stall budget was told stalled in
// time and then resumed.
func CheckStalls(p *woodpecker.Pipeline, budgets []StallBudget, src stallSource) ([]Result, error) {
	if len(budgets) == 0 {
		return nil, nil
	}
	got, err := src(p.ID)
	if err != nil {
		return nil, fmt.Errorf("read the stalls: %w", err)
	}
	var results []Result
	for _, b := range budgets {
		results = append(results, checkStall(p, b, got)...)
	}
	return results, nil
}

func checkStall(p *woodpecker.Pipeline, b StallBudget, got []*woodpecker.PipelineEvent) []Result {
	label := b.Workflow + "/" + b.Step
	stalled := Result{Check: label + " step.stalled", Budget: fmt.Sprintf("%s to %s silent",
		seconds(b.StallAfterSeconds), seconds(b.StallAfterSeconds+b.MaxLateSeconds))}
	resumed := Result{Check: label + " step.resumed", Budget: "after step.stalled"}

	step := findStep(p, b.Workflow, b.Step)
	if v, ok := over(step); !ok {
		stalled.Value, resumed.Value = v, v
		return []Result{stalled, resumed}
	}
	var first, after *woodpecker.PipelineEvent
	for _, e := range got {
		if e.StepID != step.ID {
			continue
		}
		switch {
		case first == nil && e.Type == woodpecker.StepStalled:
			first = e
		case first != nil && after == nil && e.Type == woodpecker.StepResumed:
			after = e
		}
	}

	stalled.Value, resumed.Value = "none", "none"
	if first != nil {
		stalled.Value = silent(first)
		stalled.OK = first.SilentS != nil &&
			*first.SilentS >= b.StallAfterSeconds && *first.SilentS <= b.StallAfterSeconds+b.MaxLateSeconds
	}
	if after != nil {
		resumed.Value, resumed.OK = "after "+silent(after), after.SilentS != nil && *after.SilentS >= b.StallAfterSeconds
		if !resumed.OK {
			resumed.Value += ", shorter than stall_after"
		}
	}
	return []Result{stalled, resumed}
}

func silent(e *woodpecker.PipelineEvent) string {
	if e.SilentS == nil {
		return "no silent_s"
	}
	return seconds(*e.SilentS) + " silent"
}

// stallReadTimeout is how long the events kept are read for: the replay
// comes at once, the stream then stays open without events.
const stallReadTimeout = 15 * time.Second

// apiStallSource reads the step.stalled and step.resumed events of a
// pipeline from /api/v2/events, replaying all the server keeps.
func apiStallSource(cfg apiConfig) stallSource {
	return func(pipelineID int64) ([]*woodpecker.PipelineEvent, error) {
		ctx, cancel := context.WithTimeout(context.Background(), stallReadTimeout)
		defer cancel()
		client := woodpecker.NewClient(cfg.URL, cfg.httpClient(0))
		return readStalls(ctx, client, pipelineID)
	}
}

// errEventsNotKept is a server that no longer keeps the events of the
// pipeline, e.g. it restarted since, or many came after them: the stalls
// cannot be checked.
var errEventsNotKept = errors.New("the server no longer keeps the events of the pipeline: stalls not checked")

// readStalls reads the stalls of the pipeline until the context ends; a
// context that ended is no error. The pipeline.started of the pipeline tells
// that the server still keeps its events.
func readStalls(ctx context.Context, client woodpecker.Client, pipelineID int64) ([]*woodpecker.PipelineEvent, error) {
	stream, err := client.PipelineEvents(ctx, woodpecker.PipelineEventsOptions{
		PipelineID:  pipelineID,
		Types:       []woodpecker.PipelineEventType{woodpecker.PipelineStarted, woodpecker.StepStalled, woodpecker.StepResumed},
		LastEventID: woodpecker.EventsCursorOldest, // all the server keeps
	})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var got []*woodpecker.PipelineEvent
	kept := false
	for {
		f, err := stream.Next()
		switch {
		case ctx.Err() != nil:
			if !kept {
				return got, errEventsNotKept
			}
			return got, nil
		case err != nil:
			return got, err
		case !f.IsPipelineEvent():
			continue
		}
		e := new(woodpecker.PipelineEvent)
		if err := f.Decode(e); err != nil {
			return got, err
		}
		if e.Type == woodpecker.PipelineStarted {
			kept = true
			continue
		}
		got = append(got, e)
	}
}

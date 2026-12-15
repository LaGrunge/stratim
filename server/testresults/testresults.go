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

// Package testresults keeps the tests of each step that ended, read from
// its log by a background job: queued as the step's end comes, before it
// is written, and run once it is, the log read once, the tests counted and
// those that did not pass kept a row each.
package testresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// Kind is the kind of the jobs that read the tests of a step.
const Kind = "tests.read"

const (
	// The wait after a step's end before its log is read: the end is
	// written right after the job is queued.
	readDelay = 2 * time.Second
	// How long reading a log may take.
	readTimeout = 2 * time.Minute
)

// Store is what the reading needs of the store.
type Store interface {
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
	GetPipeline(id int64) (*model.Pipeline, error)
	StepTestsSave(ctx context.Context, stepID int64, tests *model.StepTests, results []*model.TestResult) error
}

// payload is a job's: the step whose tests are read.
type payload struct {
	Pipeline int64 `json:"pipeline"`
	Step     int64 `json:"step"`
}

// Enqueue queues the reading of the tests of a step that ends: before its
// end is written, as the contract of the jobs asks.
func Enqueue(q jobs.Enqueuer, step *model.Step) error {
	_, err := q.Enqueue(Kind, fmt.Sprintf("step:%d", step.ID), payload{Pipeline: step.PipelineID, Step: step.ID}, readDelay)
	return err
}

// Register has the runner read the tests of steps, from the logs of logs
// into s.
func Register(r *jobs.Runner, s Store, logs log.Service) error {
	h := &reader{store: s, logs: logs, now: time.Now}
	return r.Handle(Kind, h.handle, jobs.KindOptions{Timeout: readTimeout})
}

type reader struct {
	store Store
	logs  log.Service
	now   func() time.Time
}

func (h *reader) handle(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	step, err := h.store.StepLoad(p.Pipeline, p.Step)
	if errors.Is(err, types.ErrRecordNotExist) {
		// deleted with its pipeline: nothing to read
		return nil
	}
	if err != nil {
		return err
	}
	if !step.State.IsDone() {
		return jobs.NotYet(fmt.Errorf("step %d is %s", step.ID, step.State))
	}
	pipeline, err := h.store.GetPipeline(step.PipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	r := testparse.NewReader()
	var buf []byte
	if err := h.logs.LogStream(ctx, step, func(entry *model.LogEntry) error {
		buf = ansi.StripLine(buf[:0], entry.Data)
		r.Line(entry.Line+1, buf)
		return nil
	}); err != nil {
		return fmt.Errorf("read the log of step %d: %w", step.ID, err)
	}
	tests, results, err := kept(r.Reports(), pipeline, step, h.now().Unix())
	if err != nil {
		return err
	}
	return h.store.StepTestsSave(ctx, step.ID, tests, results)
}

// kept is what is kept of the reports of a step: those of its first
// framework, nil if none printed results.
func kept(reports []*testparse.Report, pipeline *model.Pipeline, step *model.Step, now int64) (*model.StepTests, []*model.TestResult, error) {
	if len(reports) == 0 {
		return nil, nil, nil
	}
	rep := reports[0]
	c := rep.Count()
	durations := make(map[string]int64, c.Passed)
	var results []*model.TestResult
	for i := range rep.Results {
		res := &rep.Results[i]
		if res.Status == testparse.Passed {
			durations[res.Name] = res.DurationMS
			continue
		}
		results = append(results, &model.TestResult{
			StepID: step.ID, PipelineID: step.PipelineID, RepoID: pipeline.RepoID, Name: res.Name,
			Status: model.TestStatus(res.Status), Runs: res.Runs, DurationMS: res.DurationMS, Line: res.Line,
			Message: res.Message,
		})
	}
	data, err := json.Marshal(durations)
	if err != nil {
		return nil, nil, jobs.Permanent(err)
	}
	return &model.StepTests{
		StepID: step.ID, PipelineID: step.PipelineID, RepoID: pipeline.RepoID, Framework: rep.Framework,
		Total: c.Total, Passed: c.Passed, Failed: c.Failed, Flaky: c.Flaky, Skipped: c.Skipped, Disabled: c.Disabled,
		DurationMS: c.DurationMS, Durations: data, Truncated: rep.Truncated, Created: now,
	}, results, nil
}

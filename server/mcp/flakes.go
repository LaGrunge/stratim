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

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// flakesName is the name of the tool, which its brief names too.
const flakesName = "ci_flakes"

// flakesListed are the steps ci_flakes lists.
const flakesListed = 20

var flakesTool = &Tool{
	Name:  flakesName,
	Title: "Flaky steps",
	Description: "Steps that failed and passed on the same code. With step: is its failure a known flake? With flaky_step, " +
		"the brief to fix one: causes, builds, log.",
	Props: []Prop{
		{Name: "repo", Type: "string", Desc: "owner/name", Default: repoDefault},
		{Name: "step", Type: "integer", Desc: "step id"},
		{Name: "flaky_step", Type: "integer", Desc: "id from the list"},
		{Name: "days", Type: "integer", Desc: "whole weeks, default 28"},
		{Name: "manual", Type: "boolean", Desc: "manual runs too"},
	},
	ReadOnly: true,
	Call:     callFlakes,
}

func callFlakes(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo   string `json:"repo"`
		Step   *Int   `json:"step"`
		Flaky  *Int   `json:"flaky_step"`
		Days   *Int   `json:"days"`
		Manual bool   `json:"manual"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	for _, n := range []*Int{a.Step, a.Flaky, a.Days} {
		if n != nil && *n <= 0 {
			return "", view.InvalidError("step, flaky_step, days: want a number above 0")
		}
	}
	days := 0
	if a.Days != nil {
		days = int(min(*a.Days, view.MaxDays+1)) // more is refused as it is
	}
	if a.Flaky != nil {
		if a.Step != nil {
			return "", view.InvalidError("step and flaky_step: want one of them")
		}
		brief, err := env.Backend.FlakyStepBrief(int64(*a.Flaky), days, a.Manual)
		if err != nil {
			return "", err
		}
		return FlakyBriefText(brief), nil
	}
	q := view.FlakesQuery{Days: days, Manual: a.Manual}
	if a.Step != nil {
		q.StepID, a.Repo = int64(*a.Step), "" // the step tells its repo
	} else if a.Repo == "" {
		a.Repo = env.Defaults().Repo
	}
	if a.Repo != "" {
		q.Repos = []string{a.Repo}
	}
	r, err := env.Backend.Flakes(q)
	if err != nil {
		return "", err
	}
	env.Target(0, q.StepID)
	var o out
	if r.Asked != nil {
		askedLine(&o, r.Asked)
	}
	where := "your repos"
	if r.Asked != nil {
		where = "this step"
	}
	if a.Repo != "" {
		where = oneLine(a.Repo)
	}
	o.linef("%s · %s to %s · %d flakes in %d steps, %d real failures", where, r.From, r.To, r.Total.Flakes, r.StepsTotal, r.Total.Real)
	o.linef("code known of %d of %d workflow runs · %d of %d commits ran more than once: only there a flake shows",
		r.Total.WorkflowRunsKnown, r.Total.WorkflowRuns, r.Total.CommitsRerun, r.Total.Commits)
	switch {
	case r.CountedSince == "":
		o.linef("no day counted whole yet: there may be more flakes")
	case r.CountedSince > r.From:
		o.linef("counted whole only since %s: there may be more flakes before", r.CountedSince)
	}
	if r.UncountedPipelines > 0 {
		o.linef("%d pipelines that ended are not counted: there may be more flakes", r.UncountedPipelines)
	}
	listed := r.Steps[:min(len(r.Steps), flakesListed)]
	for _, st := range listed {
		name := oneLine(st.Workflow+view.MatrixText(st.Matrix)) + " › " + oneLine(st.Name)
		if a.Repo == "" {
			name = oneLine(st.Repo) + " " + name
		}
		o.linef("%d %s · %d flakes of %d runs, %d real · %d PRs · last %s", st.ID, name, st.Flakes, st.Runs, st.Real, st.PullsHit, ago(st.LastFlakeAt, env.Now))
	}
	if more := r.StepsTotal - len(listed); more > 0 {
		o.linef("flaky steps not listed, of fewer flakes: %d", more)
	}
	if len(listed) > 0 {
		o.linef("next: ci_flakes flaky_step=%d", listed[0].ID)
	}
	return o.text(), nil
}

// askedLine tells whether the failure of the step asked for is a known flake.
func askedLine(o *out, a *view.FlakesAsked) {
	known := "no known flake of the days below"
	if a.KnownFlake {
		known = "a known flake"
	}
	run := "no failure of this run is counted: it passed, was stopped, or its workflow has not ended"
	if a.Failure != nil {
		switch model.FlakeOutcome(a.Failure.Outcome) {
		case model.FlakeOutcomeFlake:
			run = fmt.Sprintf("this failure is a flake: the code passed too, in #%d", a.Failure.Passed.PipelineNumber)
		case model.FlakeOutcomeReal:
			run = "this failure is real so far: the step never passed on this code"
		default:
			run = "whether this failure is a flake is not known: what it built is not"
		}
	}
	o.linef("step %d, %s %s › %s: %s · %s", a.StepID, oneLine(a.Repo), oneLine(a.Workflow+view.MatrixText(a.Matrix)), oneLine(a.Name), known, run)
}

// FlakyBriefText is the text of the brief, with the calls of the tools that
// tell more after it.
func FlakyBriefText(b *view.FlakyStepBrief) string {
	calls := fmt.Sprintf("%s flaky_step=%d", flakesName, b.FlakyStepID)
	if b.StepID != 0 {
		calls = fmt.Sprintf("%s step=%d around=cause, %s step=%d, %s", logTool.Name, b.StepID, explainTool.Name, b.StepID, calls)
	}
	return strings.TrimRight(b.Text, "\n") + "\nMCP: " + calls
}

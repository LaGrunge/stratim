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
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// flakesListed are the steps ci_flakes lists.
const flakesListed = 20

var flakesTool = &Tool{
	Name:  "ci_flakes",
	Title: "Flaky steps",
	Description: "Steps that failed and passed on the same code: is a failure a known flake? With flaky_step, the brief " +
		"to fix one: causes, builds, log.",
	Props: []Prop{
		{Name: "repo", Type: "string", Desc: "owner/name", Default: repoDefault},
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
		Step   Int    `json:"flaky_step"`
		Days   Int    `json:"days"`
		Manual bool   `json:"manual"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Step < 0 || a.Days < 0 {
		return "", view.InvalidError("flaky_step, days: want a number above 0")
	}
	days := int(min(a.Days, view.MaxStatsDays+1)) // more is refused as it is
	if a.Step > 0 {
		brief, err := env.Backend.FlakyStepBrief(int64(a.Step), days, a.Manual)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(brief.Text, "\n"), nil
	}
	q := view.FlakesQuery{Days: days, Manual: a.Manual}
	if a.Repo == "" {
		a.Repo = env.Defaults().Repo
	}
	if a.Repo != "" {
		q.Repos = []string{a.Repo}
	}
	r, err := env.Backend.Flakes(q)
	if err != nil {
		return "", err
	}
	var o out
	where := "your repos"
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

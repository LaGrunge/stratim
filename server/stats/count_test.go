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

package stats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// created is when the pipelines are, in the second day.
const created = model.DaySeconds + 1000

// one is the histogram of one duration.
func one(seconds int64) []byte {
	h := model.Histogram{}
	h.Observe(seconds)
	return h.Encode()
}

// ran is a workflow of a step, test, that ran from one to the other.
func ran(state model.StatusValue, from, to int64) *model.Workflow {
	return &model.Workflow{
		Name: "build", Platform: "linux/arm64/v8", State: state, Started: from, Finished: to,
		Children: []*model.Step{{Name: "test", State: state, Started: from, Finished: to}},
	}
}

// The rules, on whole rows: what each case has other than a push to main that
// passed after 100 seconds, 60 of them on an agent.
func TestCountRules(t *testing.T) {
	type rows struct {
		pipeline              *model.StatsPipeline
		event, workflow, step *model.StatsDay
		nothingRan            bool
	}
	for name, tt := range map[string]struct {
		is   func(p *model.Pipeline)
		want func(r *rows)
	}{
		"a push that passed": {},
		"to another branch":  {func(p *model.Pipeline) { p.Branch = "dev" }, func(r *rows) { r.pipeline.Trunk = false }},
		"a timeout on the default branch": {func(p *model.Pipeline) {
			p.Status = model.StatusTimeout
			p.Workflows[0] = ran(model.StatusTimeout, created+40, created+100)
		}, func(r *rows) {
			r.pipeline.Red = true // but how long it takes, a timeout does not tell
			r.workflow.Durations, r.step.Durations = nil, nil
		}},
		"a config that does not parse": {func(p *model.Pipeline) {
			p.Status, p.Workflows = model.StatusError, nil
		}, func(r *rows) {
			r.pipeline.Red, r.pipeline.AgentS, r.pipeline.VerdictS = true, 0, model.StatsNoVerdict
			r.event.AgentS, r.event.Durations = 0, nil
			r.nothingRan = true
		}},
		"approved a while after": {func(p *model.Pipeline) { p.Reviewed = created + 30 }, func(r *rows) {
			r.pipeline.VerdictS, r.event.Durations = 70, one(70)
		}},
		"a restart": {func(p *model.Pipeline) { p.Parent = 1 }, func(r *rows) {
			r.pipeline.Trunk, r.pipeline.VerdictS, r.event.Durations = false, model.StatsNoVerdict, nil
		}},
		"a workflow that went on from a step": {func(p *model.Pipeline) {
			p.Workflows[0].ReusedSteps = []*model.ReusedStep{{Name: "build"}}
		}, func(r *rows) { r.workflow.Durations = nil }},
		"superseded": {func(p *model.Pipeline) {
			p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{SupersededBy: 8}
			p.Workflows[0] = ran(model.StatusKilled, created+40, created+100)
		}, func(r *rows) {
			r.pipeline.Superseded, r.pipeline.Trunk, r.pipeline.VerdictS = true, false, model.StatsNoVerdict
			for _, d := range []*model.StatsDay{r.event, r.workflow, r.step} {
				d.SupersededRuns, d.SupersededS, d.Durations = 1, 60, nil
			}
		}},
		"canceled by a user": {func(p *model.Pipeline) {
			p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "me"}
		}, func(r *rows) {
			r.pipeline.Trunk, r.pipeline.VerdictS, r.event.Durations = false, model.StatsNoVerdict, nil
		}},
		"a detached step": {func(p *model.Pipeline) {
			p.Workflows[0].Children = append(p.Workflows[0].Children,
				&model.Step{Name: "db", State: model.StatusSuccess, StallAfter: model.StallNever, Started: created + 40, Finished: created + 100},
				&model.Step{Name: "db", State: model.StatusSuccess, Type: model.StepTypeService, Started: created + 40, Finished: created + 100},
				&model.Step{Name: "after", State: model.StatusSkipped, Started: created + 40, Finished: created + 100},
				&model.Step{Name: "never", State: model.StatusCanceled})
		}, nil},
		"no time at all": {func(p *model.Pipeline) {
			p.Finished, p.Workflows[0] = created, ran(model.StatusSuccess, created, created)
		}, func(r *rows) {
			r.pipeline.Finished, r.pipeline.AgentS, r.pipeline.VerdictS = created, 0, 0
			for _, d := range []*model.StatsDay{r.event, r.workflow, r.step} {
				d.AgentS, d.Durations = 0, one(0)
			}
		}},
		// its times are all behind: the ends before the pipeline was created
		"an agent whose clock is behind": {func(p *model.Pipeline) {
			p.Finished, p.Workflows[0] = created-500, ran(model.StatusSuccess, created-560, created-500)
		}, func(r *rows) {
			r.pipeline.Finished, r.pipeline.VerdictS, r.event.Durations = created-500, model.StatsNoVerdict, nil
		}},
		// indistinguishable from one that waited for its agent
		"an agent whose clock is ahead": {func(p *model.Pipeline) {
			p.Finished, p.Workflows[0] = created+700, ran(model.StatusSuccess, created+640, created+700)
		}, func(r *rows) {
			r.pipeline.Finished, r.pipeline.VerdictS, r.event.Durations = created+700, 700, one(700)
		}},
		// started by the clock of the agent, ended by that of the server
		"an end before its start": {func(p *model.Pipeline) {
			p.Workflows[0] = ran(model.StatusFailure, created+640, created+100)
			p.Status = model.StatusFailure
		}, func(r *rows) {
			r.pipeline.Red, r.pipeline.AgentS = true, 0
			r.event.AgentS = 0
			r.workflow.AgentS, r.workflow.Durations = 0, nil
			r.step.AgentS, r.step.Durations = 0, nil
		}},
		"a pull request of a long title": {func(p *model.Pipeline) {
			p.Event, p.Ref, p.Title, p.Author = model.EventPull, "refs/pull/7/head", "  "+strings.Repeat("é", 300)+"\nmore", strings.Repeat("я", 256)
		}, func(r *rows) {
			r.pipeline.Event, r.pipeline.PullRequest, r.pipeline.Trunk = model.EventPull, "7", false
			r.pipeline.Title, r.pipeline.Author = strings.Repeat("é", 255), strings.Repeat("я", 255)
			r.event.Event = model.EventPull
		}},
		"no platform": {func(p *model.Pipeline) { p.Workflows[0].Platform = "" }, func(r *rows) {
			r.workflow.Arch, r.step.Arch = ArchUnknown, ArchUnknown
		}},
	} {
		t.Run(name, func(t *testing.T) {
			p := &model.Pipeline{
				ID: 5, RepoID: 3, Number: 7, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess,
				Author: "me", Message: "a commit\n\nof more", Created: created, Finished: created + 100,
				Workflows: []*model.Workflow{ran(model.StatusSuccess, created+40, created+100)},
			}
			day := func(scope string) *model.StatsDay {
				return &model.StatsDay{RepoID: 3, Scope: scope, Day: model.DaySeconds, Runs: 1, AgentS: 60, Durations: one(60)}
			}
			want := &rows{
				pipeline: &model.StatsPipeline{
					RepoID: 3, Day: model.DaySeconds, PipelineID: 5, Number: 7, Event: model.EventPush, Author: "me",
					Title: "a commit", AgentS: 60, VerdictS: 100, Trunk: true, Finished: created + 100,
				},
				event: day(model.StatsEvents), workflow: day(model.StatsWorkflows), step: day(model.StatsSteps("build")),
			}
			want.event.Event, want.event.Durations = model.EventPush, one(100)
			want.workflow.Workflow, want.workflow.Arch = "build", "arm64"
			want.step.Workflow, want.step.Step, want.step.Arch = "build", "test", "arm64"
			if tt.is != nil {
				tt.is(p)
			}
			if tt.want != nil {
				tt.want(want)
			}
			days := []*model.StatsDay{want.event}
			if !want.nothingRan {
				days = append(days, want.workflow, want.step)
			}
			for _, d := range days {
				d.SetKey()
			}

			row, counted := count(&model.Repo{ID: 3, Branch: "main"}, p, func(w *model.Workflow) string { return archOfPlatform(w.Platform) })
			assert.Equal(t, want.pipeline, row)
			assert.ElementsMatch(t, days, counted)
		})
	}
}

// The variants of a workflow are one row, by architecture.
func TestCountVariants(t *testing.T) {
	arm, amd := ran(model.StatusSuccess, 100, 160), ran(model.StatusSuccess, 100, 200)
	amd.Platform = "linux/amd64"
	p := &model.Pipeline{Status: model.StatusSuccess, Event: model.EventCron, Created: 90, Finished: 200, Workflows: []*model.Workflow{arm, ran(model.StatusSuccess, 100, 110), amd}}
	row, days := count(&model.Repo{}, p, func(w *model.Workflow) string { return archOfPlatform(w.Platform) })
	assert.Equal(t, int64(170), row.AgentS)
	assert.Equal(t, int64(model.StatsNoVerdict), row.VerdictS, "nobody waits for a cron")
	took := make(map[string][2]int64)
	for _, d := range days {
		if d.Scope != model.StatsEvents {
			took[d.Workflow+"/"+d.Step+" "+d.Arch] = [2]int64{d.Runs, d.AgentS}
		}
	}
	assert.Equal(t, map[string][2]int64{
		"build/ arm64": {2, 70}, "build/ amd64": {1, 100}, "build/test arm64": {2, 70}, "build/test amd64": {1, 100},
	}, took)
}

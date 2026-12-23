// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package datastore

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type breakFixture struct {
	*storage
	t    *testing.T
	repo *model.Repo
}

func newBreakFixture(t *testing.T) *breakFixture {
	store, repo := newPullStore(t)
	require.NoError(t, store.engine.Sync(new(model.Workflow), new(model.Step)))
	t.Cleanup(func() { _ = store.engine.DropTables(new(model.Workflow), new(model.Step)) })
	repo.Branch = "main"
	require.NoError(t, store.UpdateRepo(repo))
	return &breakFixture{storage: store, t: t, repo: repo}
}

// push runs a push of the commit to main.
func (fx *breakFixture) push(commit, sender string, status model.StatusValue, steps ...string) *model.Pipeline {
	return fx.run(model.Pipeline{Event: model.EventPush, Branch: "main", Commit: commit, Sender: sender, Author: sender, Message: "Change " + commit + "\n\nwhy"}, status, steps...)
}

func (fx *breakFixture) nightly(name, commit string, status model.StatusValue, steps ...string) *model.Pipeline {
	return fx.run(model.Pipeline{Event: model.EventCron, Cron: name, Branch: "main", Commit: commit}, status, steps...)
}

// restart runs the pipeline again.
func (fx *breakFixture) restart(of *model.Pipeline, status model.StatusValue, steps ...string) *model.Pipeline {
	p := *of
	p.ID, p.Number, p.Parent, p.Sender = 0, 0, of.Number, "restarter"
	return fx.run(p, status, steps...)
}

func (fx *breakFixture) run(p model.Pipeline, status model.StatusValue, steps ...string) *model.Pipeline {
	fx.t.Helper()
	p.RepoID, p.Status = fx.repo.ID, status
	require.NoError(fx.t, fx.CreatePipeline(&p))
	p.Finished = 1000 + p.ID
	require.NoError(fx.t, fx.UpdatePipeline(&p))
	w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "test", State: status}
	for i, name := range steps {
		w.Children = append(w.Children, &model.Step{
			UUID: fmt.Sprintf("%d-%d", p.ID, i), PipelineID: p.ID, PID: i + 2, PPID: 1, Name: name, State: model.StatusFailure, Failure: model.FailureFail,
		})
	}
	require.NoError(fx.t, fx.WorkflowsCreate([]*model.Workflow{w}))
	return &p
}

func (fx *breakFixture) cron(name string) *model.Cron {
	fx.t.Helper()
	cron := &model.Cron{RepoID: fx.repo.ID, Name: name, Schedule: "@daily", Enabled: true}
	require.NoError(fx.t, fx.CronCreate(cron))
	return cron
}

// judged judges the repo and gives what is kept, by name.
func (fx *breakFixture) judged() map[string]*model.MainBreak {
	fx.t.Helper()
	main, err := fx.PullMainJudge(fx.repo)
	require.NoError(fx.t, err)
	kept, err := fx.MainBreaks(fx.repo.ID)
	require.NoError(fx.t, err)
	of := make(map[string]*model.MainBreak, len(kept))
	for _, b := range kept {
		of[b.Name] = b
	}
	assert.Equal(fx.t, main, of[fx.repo.Branch], "kept as told")
	return of
}

func suspects(b *model.MainBreak) (commits []string) {
	for _, s := range b.Suspects {
		commits = append(commits, s.Commit)
	}
	return commits
}

func TestMainBreakSuspects(t *testing.T) {
	fx := newBreakFixture(t)
	fail, killed := model.StatusFailure, model.StatusKilled
	c1 := fx.push("c1", "anna", model.StatusSuccess)
	fx.push("c2", "bert", killed)
	c3 := fx.push("c3", "carl", model.StatusRunning)
	c4 := fx.push("c4", "dora", fail, "unit")
	fx.run(model.Pipeline{Event: model.EventPush, Branch: "Main", Commit: "x1"}, fail, "unit")
	fx.run(model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "x2"}, fail, "unit")

	b := fx.judged()["main"]
	assert.False(t, b.Confirmed)
	assert.Equal(t, "dora", b.Owner)
	assert.Equal(t, &model.BreakRun{ID: c4.ID, Number: c4.Number, Commit: "c4", FinishedAt: c4.Finished}, b.Red)
	assert.Equal(t, &model.BreakRun{ID: c1.ID, Number: c1.Number, Commit: "c1", FinishedAt: c1.Finished}, b.Green)
	assert.Equal(t, []string{"c4", "c3", "c2"}, suspects(b), "those stopped and running too")
	assert.EqualValues(t, 3, b.SuspectsTotal)
	assert.Equal(t, "Change c4", b.Suspects[0].Title)

	// the restart has none of the later pushes
	fx.push("c5", "eve", killed)
	fx.restart(c4, fail, "unit")
	b = fx.judged()["main"]
	assert.True(t, b.Confirmed)
	assert.Equal(t, []any{"dora", c4.ID}, []any{b.Owner, b.Red.ID})
	assert.Equal(t, []string{"c4", "c3", "c2"}, suspects(b))

	// an earlier push ends green after a later one ended red
	c3.Status = model.StatusSuccess
	require.NoError(t, fx.UpdatePipeline(c3))
	assert.Equal(t, []string{"c4"}, suspects(fx.judged()["main"]))
	_, err := fx.engine.ID(c3.ID).Delete(new(model.Pipeline))
	require.NoError(t, err)
	assert.Equal(t, []string{"c4", "c2"}, suspects(fx.judged()["main"]), "a push whose pipeline is deleted is not known")

	fx.restart(c4, model.StatusSuccess)
	assert.Empty(t, fx.judged())
	fx.restart(c4, fail, "unit")
	b = fx.judged()["main"]
	assert.Equal(t, []any{"c4", "c4", int64(0), "dora"}, []any{b.Green.Commit, b.Red.Commit, b.SuspectsTotal, b.Owner}, "the same commit was green")
	assert.Empty(t, b.Suspects)

	// the green run is a restart of a push before others
	fx.push("c6", "anna", fail, "e2e")
	assert.Equal(t, []string{"c6", "c5"}, suspects(fx.judged()["main"]))

	fx.repo.Branch = "trunk"
	require.NoError(t, fx.UpdateRepo(fx.repo))
	assert.Empty(t, fx.judged(), "another default branch, that never ran")
}

func TestMainBreakManySuspects(t *testing.T) {
	fx := newBreakFixture(t)
	fx.push("c0", "anna", model.StatusSuccess)
	for i := range model.MaxSuspects + 5 {
		fx.push(fmt.Sprint("k", i), "anna", model.StatusKilled)
	}
	fx.push("c1", "anna", model.StatusFailure, "unit")
	b := fx.judged()["main"]
	assert.Len(t, b.Suspects, model.MaxSuspects)
	assert.Equal(t, "c1", b.Suspects[0].Commit)
	assert.EqualValues(t, model.MaxSuspects+6, b.SuspectsTotal)
}

// TestMainBreakLong: the first run of a break is found beyond the last
// MainBreakRuns.
func TestMainBreakLong(t *testing.T) {
	fx := newBreakFixture(t)
	fx.push("c0", "anna", model.StatusSuccess)
	fx.push("c1", "anna", model.StatusFailure, "e2e")
	first := fx.push("c2", "anna", model.StatusFailure, "unit")
	for i := range model.MainBreakRuns + 5 {
		fx.push(fmt.Sprint("r", i), "bert", model.StatusFailure, "unit", "e2e")
	}
	b := fx.judged()["main"]
	// the last failed e2e too, as c1 did
	assert.Equal(t, "c1", b.Red.Commit)
	fx.push("last", "carl", model.StatusFailure, "unit")
	b = fx.judged()["main"]
	assert.Equal(t, []any{first.ID, "c0", "carl", true}, []any{b.Red.ID, b.Green.Commit, b.Owner, b.Confirmed})
	assert.Equal(t, []string{"c2", "c1"}, suspects(b))
}

// TestMainBreakCrons: each enabled cron of a repo has its own, for who pushed to
// its branch last, with the pushes between its runs, whatever its workflow.
func TestMainBreakCrons(t *testing.T) {
	fx := newBreakFixture(t)
	fail, ok := model.StatusFailure, model.StatusSuccess
	asan, soak := fx.cron("asan"), fx.cron("soak")
	fx.cron("fine")
	fx.push("c1", "anna", ok)
	fx.nightly("asan", "c1", ok)
	fx.nightly("soak", "c1", ok)
	fx.nightly("fine", "c1", ok)
	fx.push("c2", "bert", ok)
	fx.nightly("asan", "c2", ok)
	fx.push("c3", "carl", ok)
	fx.push("c4", "dep[bot]", ok)
	red := fx.nightly("asan", "c4", fail, "leak")
	fx.nightly("soak", "c4", fail, "long")
	fx.nightly("fine", "c4", ok)
	fx.push("c5", "dora", ok)

	of := fx.judged()
	require.Len(t, of, 2, "neither main nor the green cron")
	assert.Equal(t, []any{model.MainBreakCron, "main", "dora", false, red.ID}, []any{of["asan"].Kind, of["asan"].Branch, of["asan"].Owner, of["asan"].Confirmed, of["asan"].Red.ID})
	assert.Equal(t, []string{"c4", "c3"}, suspects(of["asan"]))
	assert.Equal(t, []string{"c4", "c3", "c2"}, suspects(of["soak"]), "since its own green run")

	// once restarted, no night is waited for
	fx.restart(red, fail, "leak")
	of = fx.judged()
	assert.Equal(t, []any{true, false, red.ID}, []any{of["asan"].Confirmed, of["soak"].Confirmed, of["asan"].Red.ID})
	assert.Equal(t, []string{"c4", "c3"}, suspects(of["asan"]))

	// a break of main is another
	fx.push("c6", "eve", fail, "leak")
	of = fx.judged()
	require.Len(t, of, 3)
	assert.Equal(t, "c5", of["main"].Green.Commit)
	kept, err := fx.MainBreaks(fx.repo.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"main", "asan", "soak"}, []string{kept[0].Name, kept[1].Name, kept[2].Name})

	asan.Enabled = false
	require.NoError(t, fx.CronUpdate(fx.repo, asan))
	assert.NotContains(t, fx.judged(), "asan", "disabled")
	asan.Enabled, asan.Name = true, "sanitizers"
	require.NoError(t, fx.CronUpdate(fx.repo, asan))
	assert.Len(t, fx.judged(), 2, "it never ran by its new name")
	require.NoError(t, fx.CronDelete(fx.repo, soak.ID))
	assert.Len(t, fx.judged(), 1)
}

// TestMainBreakCronBranch: the runs of a cron before it was changed to another
// branch tell nothing of that.
func TestMainBreakCronBranch(t *testing.T) {
	fx := newBreakFixture(t)
	fx.cron("nightly")
	fx.nightly("nightly", "c1", model.StatusSuccess)
	run := func() {
		fx.run(model.Pipeline{Event: model.EventCron, Cron: "nightly", Branch: "stable", Commit: "s1"}, model.StatusFailure, "unit")
	}
	fx.nightly("nightly", "c1", model.StatusFailure, "unit")
	run()
	b := fx.judged()["nightly"]
	assert.Equal(t, "stable", b.Branch)
	assert.False(t, b.Confirmed)
	assert.Nil(t, b.Green)
	run()
	assert.True(t, fx.judged()["nightly"].Confirmed)
}

// TestMainBreakKept: what did not change is not written.
func TestMainBreakKept(t *testing.T) {
	fx := newBreakFixture(t)
	fx.cron("nightly")
	fx.push("c1", "anna", model.StatusSuccess)
	fx.push("c2", "bert", model.StatusFailure, "unit")
	fx.nightly("nightly", "c2", model.StatusError)
	require.Len(t, fx.judged(), 2)
	asked := &askedQueries{all: true}
	fx.engine.AddHook(asked)
	require.Len(t, fx.judged(), 2)
	assert.False(t, slices.ContainsFunc(asked.queries, func(q askedQuery) bool { return q.sql[0] == 'D' || q.sql[0] == 'I' }))
}

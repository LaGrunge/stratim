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
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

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
	fx.t.Helper()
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
	require.NoError(fx.t, fx.CronCreate(cron, model.ChangedBy{}))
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
	require.NoError(t, fx.CronUpdate(fx.repo, asan.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *asan; return nil }))
	assert.NotContains(t, fx.judged(), "asan", "disabled")
	asan.Enabled, asan.Name = true, "sanitizers"
	require.NoError(t, fx.CronUpdate(fx.repo, asan.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *asan; return nil }))
	assert.Len(t, fx.judged(), 2, "it never ran by its new name")
	require.NoError(t, fx.CronDelete(fx.repo, soak.ID, model.ChangedBy{}))
	assert.Len(t, fx.judged(), 1)
}

// TestMainBreakCronBranch: the runs of a cron before it was changed to another
// branch tell nothing of that.
func TestMainBreakCronBranch(t *testing.T) {
	fx := newBreakFixture(t)
	cron := fx.cron("nightly")
	cron.Branch = "stable"
	require.NoError(t, fx.CronUpdate(fx.repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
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

// TestMainBreakOldRestart: a restart of an old push tells of that push, not of what
// the branch has since.
func TestMainBreakOldRestart(t *testing.T) {
	ok, fail := model.StatusSuccess, model.StatusFailure
	t.Run("red over a fix", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		c2 := fx.push("c2", "bert", fail, "unit")
		fx.push("c3", "carl", ok)
		again := fx.restart(c2, fail, "unit")
		assert.Empty(t, fx.judged())
		fx.restart(again, fail, "unit")
		assert.Empty(t, fx.judged(), "a restart of a restart")
		// it neither confirms what broke since
		fx.push("c4", "dora", fail, "unit")
		b := fx.judged()["main"]
		assert.Equal(t, []any{"dora", false, "c4", "c3"}, []any{b.Owner, b.Confirmed, b.Red.Commit, b.Green.Commit})
	})
	t.Run("green under a new red", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		c2 := fx.push("c2", "bert", fail, "net")
		fx.push("c3", "carl", fail, "unit")
		green := fx.restart(c2, ok)
		b := fx.judged()["main"]
		require.NotNil(t, b)
		assert.Equal(t, []any{"carl", "c3", green.ID}, []any{b.Owner, b.Red.Commit, b.Green.ID})
		assert.Equal(t, []string{"c3"}, suspects(b))
	})
	t.Run("more restarts than are read at first", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		c2 := fx.push("c2", "bert", fail, "unit")
		fx.push("c3", "carl", ok)
		c4 := fx.push("c4", "dora", fail, "e2e")
		for range model.MainBreakRuns + 1 {
			fx.restart(c2, ok)
		}
		b := fx.judged()["main"]
		require.NotNil(t, b)
		assert.Equal(t, []any{c4.ID, "c3", "dora"}, []any{b.Red.ID, b.Green.Commit, b.Owner})
		for range model.MainBreakLook + 1 {
			fx.restart(c4, fail, "e2e")
		}
		b = fx.judged()["main"]
		assert.Equal(t, []any{"c4", "c3", true}, []any{b.Red.Commit, b.Green.Commit, b.Confirmed})
	})
	t.Run("the last green one", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		c2 := fx.push("c2", "bert", fail, "net")
		fx.push("c3", "carl", fail, "e2e")
		for i := range model.MainBreakRuns {
			fx.push(fmt.Sprint("r", i), "carl", fail, fmt.Sprint("s", i))
		}
		fx.push("d", "dora", fail, "unit")
		fx.push("e", "dora", fail, "unit")
		again := fx.restart(c2, fail, "net")
		green := fx.restart(again, ok)
		b := fx.judged()["main"]
		assert.Equal(t, []any{green.ID, "d", int64(model.MainBreakRuns + 2)}, []any{b.Green.ID, b.Red.Commit, b.SuspectsTotal})
	})
	t.Run("of one deleted", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		c2 := fx.push("c2", "bert", fail, "unit")
		fx.push("c3", "carl", ok)
		fx.restart(c2, fail, "unit")
		_, err := fx.engine.ID(c2.ID).Delete(new(model.Pipeline))
		require.NoError(t, err)
		assert.Empty(t, fx.judged())
	})
	t.Run("of a commit pushed before", func(t *testing.T) {
		fx := newBreakFixture(t)
		fx.push("c1", "anna", ok)
		fx.push("c2", "bert", fail, "unit")
		fx.push("c3", "carl", fail, "unit")
		again := fx.push("c1", "anna", fail, "net")
		fx.restart(again, ok)
		fx.push("c4", "dora", fail, "e2e")
		assert.Equal(t, []string{"c4"}, suspects(fx.judged()["main"]), "a force push took c2 and c3 away")
	})
}

// TestMainBreakConfirmed: an earlier run that failed the same confirms a break, one
// between that failed otherwise does not end it; a failure taken over is one.
func TestMainBreakConfirmed(t *testing.T) {
	ok, fail := model.StatusSuccess, model.StatusFailure
	fx := newBreakFixture(t)
	fx.push("c0", "anna", fail, "unit")
	fx.push("c1", "anna", ok)
	fx.push("c2", "bert", fail, "unit")
	fx.push("c3", "carl", fail, "build")
	assert.False(t, fx.judged()["main"].Confirmed)
	c4 := fx.push("c4", "dora", fail, "unit")
	b := fx.judged()["main"]
	assert.Equal(t, []any{true, c4.ID, "dora"}, []any{b.Confirmed, b.Red.ID, b.Owner})

	// the same step failed further back than is read at first
	for i := range model.MainBreakRuns + 1 {
		fx.push(fmt.Sprint("r", i), "eve", fail, fmt.Sprint("s", i))
	}
	fx.push("c5", "eve", fail, "unit")
	assert.True(t, fx.judged()["main"].Confirmed)

	fx.push("c6", "anna", ok)
	p := fx.push("c7", "bert", fail, "flaky")
	late := &model.Workflow{PipelineID: p.ID, PID: 50, Name: "late", State: fail, Children: []*model.Step{{
		UUID: "late", PipelineID: p.ID, PID: 51, PPID: 50, Name: "soak", State: fail, Failure: model.FailureFail,
	}}}
	require.NoError(t, fx.WorkflowsCreate([]*model.Workflow{late}))
	r := *p
	r.ID, r.Number, r.Parent, r.PartialRestart = 0, 0, p.Number, true
	r.ReusedWorkflows = []*model.ReusedWorkflow{{Name: "late", PipelineNumber: p.Number, WorkflowID: late.ID, State: fail}}
	fx.run(r, fail)
	b = fx.judged()["main"]
	assert.False(t, b.Confirmed, "soak failed once")
	assert.Equal(t, p.ID, b.Red.ID)
}

// TestMainBreakCronOwner: a cron is for who pushed last, though that run was
// stopped or did not end.
func TestMainBreakCronOwner(t *testing.T) {
	fx := newBreakFixture(t)
	fx.cron("nightly")
	fx.push("c1", "anna", model.StatusSuccess)
	fx.nightly("nightly", "c1", model.StatusSuccess)
	c2 := fx.push("c2", "bert", model.StatusKilled)
	fx.nightly("nightly", "c2", model.StatusFailure, "leak")
	b := fx.judged()["nightly"]
	assert.Equal(t, "bert", b.Owner)
	assert.Equal(t, []string{"c2"}, suspects(b))
	fx.push("c3", "carl", model.StatusRunning)
	fx.restart(c2, model.StatusSuccess)
	assert.Equal(t, "carl", fx.judged()["nightly"].Owner)
}

// TestMainBreakCronRestart: the restart of a run of a cron is of that run, though
// another cron ran the same commit before.
func TestMainBreakCronRestart(t *testing.T) {
	fx := newBreakFixture(t)
	fx.cron("asan")
	fx.cron("soak")
	fx.push("c1", "anna", model.StatusSuccess)
	fx.nightly("soak", "c1", model.StatusFailure, "long")
	fx.push("c2", "bert", model.StatusSuccess)
	night := fx.nightly("asan", "c1", model.StatusFailure, "leak")
	fx.restart(night, model.StatusSuccess)
	fx.push("c3", "carl", model.StatusSuccess)
	fx.nightly("asan", "c3", model.StatusFailure, "leak")
	assert.Equal(t, []string{"c3"}, suspects(fx.judged()["asan"]))
}

// TestMainBreakCronMoved: a cron changed to another branch is not broken by its runs
// of the one before, though it ran none of the new one yet; nor by those of another
// name but for the case of its letters.
func TestMainBreakCronMoved(t *testing.T) {
	fx := newBreakFixture(t)
	cron := fx.cron("nightly")
	fx.nightly("nightly", "c1", model.StatusFailure, "leak")
	require.Len(t, fx.judged(), 1)
	cron.Branch = "stable"
	require.NoError(t, fx.CronUpdate(fx.repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	assert.Empty(t, fx.judged())
	cron.Branch, cron.Name = "", "Nightly"
	require.NoError(t, fx.CronUpdate(fx.repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	assert.Empty(t, fx.judged())
	found, err := fx.PipelineFind(fx.repo.ID, &model.PipelineQuery{Cron: "Nightly", Limit: 9})
	require.NoError(t, err)
	assert.Empty(t, found)
	found, err = fx.PipelineFind(fx.repo.ID, &model.PipelineQuery{Branch: "Main", Limit: 9})
	require.NoError(t, err)
	assert.Empty(t, found)
}

// endsBetween has a run end as soon as the runs of a branch are read once.
type endsBetween struct {
	end  func()
	read bool
}

func (e *endsBetween) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	if end := e.end; end != nil && e.read {
		e.end, e.read = nil, false
		end()
	}
	return c.Ctx, nil
}

func (e *endsBetween) AfterProcess(c *contexts.ContextHook) error {
	if e.end != nil && strings.HasPrefix(c.SQL, "SELECT") && strings.Contains(c.SQL, "finished") {
		e.read = true
	}
	return nil
}

// TestMainBreakEndsBetween: a run that ends green while the runs are read does no
// harm: the branch is not red, or red since.
func TestMainBreakEndsBetween(t *testing.T) {
	fx := newBreakFixture(t)
	fx.push("c1", "anna", model.StatusSuccess)
	for i := range model.MainBreakRuns - 1 {
		fx.push(fmt.Sprint("r", i), "bert", model.StatusFailure, "unit")
	}
	late := fx.push("late", "carl", model.StatusRunning)
	fx.push("last", "dora", model.StatusFailure, "unit")
	hook := new(endsBetween)
	fx.engine.AddHook(hook)
	end := func(p *model.Pipeline) func() {
		return func() {
			p.Status = model.StatusSuccess
			assert.NoError(t, fx.UpdatePipeline(p))
		}
	}
	hook.end = end(late)
	b := fx.judged()["main"]
	require.Nil(t, hook.end)
	assert.Equal(t, []any{"last", "late", false}, []any{b.Red.Commit, b.Green.Commit, b.Confirmed})

	for i := range model.MainBreakRuns {
		fx.push(fmt.Sprint("s", i), "bert", model.StatusFailure, fmt.Sprint("s", i))
	}
	newest := fx.push("newest", "eve", model.StatusRunning)
	hook.end = end(newest)
	fx.judged()
	require.Nil(t, hook.end)
	assert.Empty(t, fx.judged())

	// the last two tell all but the last green run, looked for by itself then
	others := func(name string) {
		for i := range model.MainBreakRuns {
			fx.push(fmt.Sprint(name, i), "bert", model.StatusFailure, fmt.Sprint(name, i))
		}
	}
	others("u")
	fx.push("u", "bert", model.StatusFailure, "unit")
	late = fx.push("late2", "carl", model.StatusRunning)
	fx.push("last2", "dora", model.StatusFailure, "unit")
	hook.end = end(late)
	b = fx.judged()["main"]
	require.Nil(t, hook.end)
	assert.Equal(t, []any{"last2", "late2", false}, []any{b.Red.Commit, b.Green.Commit, b.Confirmed})
	others("v")
	fx.push("v", "bert", model.StatusFailure, "unit")
	last := fx.push("last3", "dora", model.StatusFailure, "unit")
	hook.end = end(last)
	assert.NotPanics(t, func() { assert.Empty(t, fx.judged()) })
	require.Nil(t, hook.end)

	// the newest of the red ones read is green then
	for i := range model.MainBreakRuns {
		last = fx.push(fmt.Sprint("t", i), "bert", model.StatusFailure, "unit", fmt.Sprint("t", i))
	}
	hook.end = end(last)
	assert.NotPanics(t, func() { fx.judged() })
	assert.Empty(t, fx.judged())
}

// TestMainBreakOne: the end of a run has what it is of judged, and nothing else.
func TestMainBreakOne(t *testing.T) {
	fx := newBreakFixture(t)
	fail := model.StatusFailure
	fx.cron("asan")
	fx.cron("soak")
	push := fx.push("c1", "anna", fail, "unit")
	asan := fx.nightly("asan", "c1", fail, "leak")
	fx.nightly("soak", "c1", fail, "long")
	kept := func() (names []string) {
		breaks, err := fx.MainBreaks(fx.repo.ID)
		require.NoError(t, err)
		for _, b := range breaks {
			names = append(names, b.Name)
		}
		return names
	}
	require.NoError(t, fx.PullMainJudgeOf(fx.repo, asan))
	assert.Equal(t, []string{"asan"}, kept())
	require.NoError(t, fx.PullMainJudgeOf(fx.repo, push))
	assert.Equal(t, []string{"main", "asan"}, kept())
	require.NoError(t, fx.PullMainJudgeOf(fx.repo, &model.Pipeline{Event: model.EventPush, Branch: "topic"}))
	fx.restart(asan, model.StatusSuccess)
	require.NoError(t, fx.PullMainJudgeOf(fx.repo, asan))
	assert.Equal(t, []string{"main"}, kept())
	one := fx.judged()
	fx.push("c2", "bert", model.StatusSuccess)
	require.NoError(t, fx.PullMainJudgeOf(fx.repo, push))
	assert.Equal(t, []string{"soak"}, kept())
	assert.Len(t, one, 2)
}

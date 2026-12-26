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

package datastore

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// failingRun stores a pipeline of the repo at created that failed the steps of
// the workflow test, a matrix by db, or ended as status with none.
func failingRun(t *testing.T, store *storage, p model.Pipeline, status model.StatusValue, steps ...string) {
	t.Helper()
	p.Status = status
	require.NoError(t, store.CreatePipeline(&p))
	_, err := store.engine.ID(p.ID).Cols("created").Update(&model.Pipeline{Created: p.Finished})
	require.NoError(t, err)
	w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "test", Environ: map[string]string{"db": "maria", "arch": "arm"}, State: status}
	add := func(name string, state model.StatusValue, failure string) {
		pid := len(w.Children) + 2
		w.Children = append(w.Children, &model.Step{
			UUID: fmt.Sprintf("%d-%d", p.ID, pid), PipelineID: p.ID, PID: pid, PPID: 1, Name: name, State: state, Failure: failure,
		})
	}
	add("clone", model.StatusSuccess, model.FailureFail)
	add("lint", model.StatusFailure, model.FailureIgnore)
	for _, name := range steps {
		add(name, model.StatusFailure, model.FailureFail)
	}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
}

// TestPullMainOwner: a pull request red only on what the default branch fails
// too waits for who pushed there last, while that is broken.
func TestPullMainOwner(t *testing.T) {
	store, repo := newPullStore(t)
	repo.Branch = "main"
	require.NoError(t, store.UpdateRepo(repo))
	same := func(*model.Pull) bool { return false }
	main := func(at int64, sender string, status model.StatusValue, steps ...string) {
		failingRun(t, store, model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: sender, Author: "hugo", Finished: at}, status, steps...)
	}
	pull := func(number, at int64, base string, steps ...string) {
		sha := fmt.Sprint("sha", number)
		_, err := savePull(store, repo, &model.Pull{Number: number, State: model.PullOpen, HeadSHA: sha, BaseRef: base}, 0)
		require.NoError(t, err)
		failingRun(t, store, model.Pipeline{RepoID: repo.ID, Event: model.EventPull, Branch: base, PullRequest: fmt.Sprint(number), Commit: sha, Finished: at}, model.StatusFailure, steps...)
	}
	judge := func() *model.MainBreak {
		b, err := store.PullMainJudge(repo)
		require.NoError(t, err)
		return b
	}
	owners := func() (owners []string) {
		for number := int64(1); number <= 6; number++ {
			_, _, err := store.PullApply(repo, number, 0, same, func(_ *model.Pull, around model.PullAround) bool {
				owners = append(owners, around.MainOwner)
				return false
			})
			require.NoError(t, err)
		}
		return owners
	}
	nobody := make([]string, 6)

	main(100, "anna", model.StatusSuccess)
	pull(1, 200, "main", "unit")
	pull(2, 200, "main", "unit", "own")
	pull(3, 90, "main", "unit") // before main was green last
	pull(4, 200, "next", "unit")
	pull(5, 200, "main") // failed no step: its config is wrong
	pull(6, 200, "main", "unit", "e2e")
	main(110, "bert", model.StatusFailure, "unit", "e2e")
	assert.False(t, judge().Confirmed, "may be a flake")
	assert.Equal(t, nobody, owners())

	main(120, "carl", model.StatusFailure, "other")
	assert.False(t, judge().Confirmed, "red twice, of no same step")

	main(125, "carl", model.StatusFailure, "unit")
	main(130, "dora", model.StatusFailure, "unit", "e2e")
	main(140, "eve", model.StatusKilled)
	main(150, "eve", model.StatusRunning)
	assert.Equal(t, nobody, owners(), "not judged since")
	unit := model.FailedStep{Workflow: "test", Environ: map[string]string{"db": "maria", "arch": "arm"}, Step: "unit"}
	e2e := unit
	e2e.Step = "e2e"
	b := judge()
	assert.Equal(t, []any{true, "dora", int64(100), []string{e2e.Key(), unit.Key()}}, []any{b.Confirmed, b.Owner, b.GreenAt, b.Failed})
	judge()
	assert.Equal(t, []string{"dora", "", "", "", "", "dora"}, owners(), "neither stopped nor running tells")

	main(155, "gina", model.StatusFailure, "unit")
	judge()
	assert.Equal(t, []string{"gina", "", "", "", "", ""}, owners())

	for i := range int64(model.MainBreakRuns) {
		main(156+i, "", model.StatusFailure, "unit")
	}
	assert.EqualValues(t, 100, judge().GreenAt, "before those read")
	assert.Equal(t, []string{"hugo", "", "", "", "", ""}, owners(), "nobody sent it")

	// the pull requests are into the branch that is the default one by now
	_, err := store.engine.Exec("UPDATE main_breaks SET branch = 'master', name = 'master'")
	require.NoError(t, err)
	assert.Equal(t, nobody, owners(), "told of another branch")
	judge()
	assert.Equal(t, []string{"hugo", "", "", "", "", ""}, owners())

	main(200, "fred", model.StatusSuccess)
	assert.Nil(t, judge())
	assert.Equal(t, nobody, owners())
	n, err := store.engine.Count(new(model.MainBreak))
	require.NoError(t, err)
	assert.Zero(t, n)
}

// TestPullFailedStepsOfRestart: a restart failed what the workflows it took over
// failed too, but for one that awaits its rerun.
func TestPullFailedStepsOfRestart(t *testing.T) {
	store, repo := newPullStore(t)
	pipeline := func(reused ...*model.ReusedWorkflow) *model.Pipeline {
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, Status: model.StatusFailure, PartialRestart: len(reused) > 0, ReusedWorkflows: reused}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	failing := func(p *model.Pipeline, pid int, name string) *model.Workflow {
		w := &model.Workflow{PipelineID: p.ID, PID: pid, Name: name, State: model.StatusFailure, Children: []*model.Step{{
			UUID: fmt.Sprintf("%d-%d", p.ID, pid), PipelineID: p.ID, PID: pid + 1, PPID: pid, Name: "run", State: model.StatusFailure, Failure: model.FailureFail,
		}}}
		require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
		return w
	}
	key := func(name string) string { return (&model.FailedStep{Workflow: name, Step: "run"}).Key() }
	first := pipeline()
	again := failing(first, 1, "again")
	taken := failing(first, 3, "taken")
	waiting := failing(first, 5, "waiting")
	restart := pipeline(&model.ReusedWorkflow{WorkflowID: taken.ID}, &model.ReusedWorkflow{WorkflowID: waiting.ID, AwaitsRerun: true})

	// all of its own passed
	failed, err := store.PullFailedSteps(restart.ID)
	require.NoError(t, err)
	assert.Equal(t, model.FailedSteps{restart.ID: {key("taken"): taken.ID}}, failed)

	own := failing(restart, 1, "own")
	failed, err = store.PullFailedSteps(first.ID, restart.ID)
	require.NoError(t, err)
	assert.Equal(t, model.FailedSteps{
		first.ID:   {key("again"): again.ID, key("taken"): taken.ID, key("waiting"): waiting.ID},
		restart.ID: {key("taken"): taken.ID, key("own"): own.ID},
	}, failed)
}

// TestPullHeadFailing: the head of a pull request fails while it runs by what will
// end it red: of its workflows and of those it took over that do not await their
// rerun, in the attempt they are at. Since when is kept through the restart of a part.
func TestPullHeadFailing(t *testing.T) {
	store, repo := newPullStore(t)
	attempt := []any{ // what the end of an attempt writes
		new(model.WorkflowAttempt), new(model.Task), new(model.LogEntry), new(model.LogEntryRetried), new(model.StepCause),
		new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.ForgeStatus), new(model.FileSet),
		new(model.FileEntry), new(model.StepOutput), new(model.LogObject), new(model.StepInput),
	}
	require.NoError(t, store.engine.Sync(attempt...))
	t.Cleanup(func() { _ = store.engine.DropTables(attempt...) })
	_, err := savePull(store, repo, &model.Pull{Number: 7, State: model.PullOpen, HeadSHA: "a", BaseRef: "main"}, 0)
	require.NoError(t, err)
	at := int64(100)
	// apply tells whether it fails, and since when the row has it to; the store alone
	// tells the same of the pipeline
	apply := func() (failing bool, since int64) {
		t.Helper()
		_, _, err := store.PullApply(repo, 7, 0, func(*model.Pull) bool { return false }, func(row *model.Pull, around model.PullAround) bool {
			failing = around.Failing
			was := row.HeadFailingAt
			switch {
			case failing && was == 0:
				row.HeadFailingAt = at
			case !failing:
				row.HeadFailingAt = 0
			}
			since = row.HeadFailingAt
			return since != was
		})
		require.NoError(t, err)
		row, err := store.PullFind(repo.ID, 7)
		require.NoError(t, err)
		assert.Equal(t, since, row.HeadFailingAt)
		all, err := store.PullsFailing(row.HeadPipelineID, 9999)
		require.NoError(t, err)
		assert.Equal(t, failing, all[row.HeadPipelineID])
		return failing, since
	}
	pipeline := func(reused ...*model.ReusedWorkflow) *model.Pipeline {
		p := &model.Pipeline{
			RepoID: repo.ID, Event: model.EventPull, PullRequest: "7", Commit: "a", Status: model.StatusRunning,
			PartialRestart: len(reused) > 0, ReusedWorkflows: reused,
		}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	runs := func(p *model.Pipeline, pid int, name string) *model.Workflow {
		w := &model.Workflow{PipelineID: p.ID, PID: pid, Name: name, State: model.StatusRunning}
		for i, step := range []string{"one", "two"} {
			w.Children = append(w.Children, &model.Step{
				UUID: fmt.Sprintf("%d-%d-%d", p.ID, pid, i), PipelineID: p.ID, PID: pid + i + 1, PPID: pid, Name: step,
				State: model.StatusRunning, Started: 5, Failure: model.FailureFail,
			})
		}
		require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
		return w
	}
	step := func(w *model.Workflow, i int, state model.StatusValue, failure string) {
		t.Helper()
		w.Children[i].State, w.Children[i].Failure = state, failure
		require.NoError(t, store.StepUpdate(w.Children[i]))
	}
	is := func(failing bool, since int64, why string) {
		t.Helper()
		gotFailing, gotSince := apply()
		assert.Equal(t, []any{failing, since}, []any{gotFailing, gotSince}, why)
	}

	first := pipeline()
	web, test := runs(first, 1, "web"), runs(first, 11, "test")
	is(false, 0, "it runs")
	step(web, 0, model.StatusFailure, model.FailureIgnore)
	is(false, 0, "ignored")
	step(web, 0, model.StatusFailure, model.FailureCancel)
	is(false, 0, "it cancels the pipeline")
	step(web, 0, model.StatusKilled, model.FailureFail)
	is(false, 0, "killed")
	step(web, 0, model.StatusTimeout, model.FailureFail)
	is(true, 100, "a step timed out")
	at = 200
	step(test, 0, model.StatusFailure, model.FailureFail)
	is(true, 100, "another failed")

	// each runs again: nothing failed of the attempt it is at
	web, err = store.WorkflowAttemptEnd(web.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	is(true, 100, "the other did")
	test, err = store.WorkflowAttemptEnd(test.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	is(false, 0, "all run again")

	// it lost its agent too often: no step failed
	web.State = model.StatusFailure
	require.NoError(t, store.WorkflowUpdate(web))
	is(true, 200, "the workflow failed")

	at = 300
	taken := func(w *model.Workflow, awaits bool) *model.ReusedWorkflow {
		return &model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, State: w.State, AwaitsRerun: awaits}
	}
	step(test, 0, model.StatusFailure, model.FailureFail)
	again := pipeline(taken(test, false))
	runs(again, 1, "web")
	is(true, 200, "a part runs again, what is left fails since it did")
	last := pipeline(taken(test, true))
	is(false, 0, "all run again")
	own := runs(last, 1, "web")
	step(own, 1, model.StatusError, model.FailureFail)
	is(true, 300, "it failed again")

	at = 400
	whole := pipeline()
	step(runs(whole, 1, "web"), 0, model.StatusFailure, model.FailureFail)
	is(true, 400, "another run, that failed before it was looked at")

	whole.Status = model.StatusFailure
	require.NoError(t, store.UpdatePipeline(whole))
	failing := false
	_, _, err = store.PullApply(repo, 7, 0, func(*model.Pull) bool { return false }, func(_ *model.Pull, around model.PullAround) bool {
		failing = around.Failing
		return false
	})
	require.NoError(t, err)
	assert.False(t, failing, "it ended")
}

// TestPullFailed: a workflow that failed without a step of it is told as a step without
// a name, of a restart that took it over too.
func TestPullFailed(t *testing.T) {
	store, repo := newPullStore(t)
	p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, Status: model.StatusFailure}
	require.NoError(t, store.CreatePipeline(p))
	workflow := func(pid int, name string, state, step model.StatusValue) *model.Workflow {
		w := &model.Workflow{PipelineID: p.ID, PID: pid, Name: name, State: state, Children: []*model.Step{{
			UUID: name, PipelineID: p.ID, PID: pid + 1, PPID: pid, Name: "unit", State: step, Failure: model.FailureFail,
		}}}
		require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))
		return w
	}
	test := workflow(1, "test", model.StatusFailure, model.StatusFailure)
	lost := workflow(3, "lost", model.StatusFailure, model.StatusKilled)
	workflow(5, "web", model.StatusSuccess, model.StatusSuccess)
	restart := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PartialRestart: true, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "lost", WorkflowID: lost.ID}, {Name: "test", WorkflowID: test.ID, AwaitsRerun: true},
	}}
	require.NoError(t, store.CreatePipeline(restart))

	unit, whole := model.FailedStep{Workflow: "test", Step: "unit"}, model.FailedStep{Workflow: "lost"}
	failed, err := store.PullFailed(p.ID, restart.ID)
	require.NoError(t, err)
	assert.Equal(t, model.FailedSteps{
		p.ID:       {unit.Key(): test.ID, whole.Key(): lost.ID},
		restart.ID: {whole.Key(): lost.ID},
	}, failed)
	steps, err := store.PullFailedSteps(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.FailedSteps{p.ID: {unit.Key(): test.ID}}, steps)
}

// TestPullMainGreenAt: the last green run is looked for in the last
// MainGreenRuns pipelines: with none there, the branch is broken since the oldest of them,
// at least.
func TestPullMainGreenAt(t *testing.T) {
	store, repo := newPullStore(t)
	repo.Branch = "main"
	number := int64(0)
	main := func(n int, status model.StatusValue) {
		t.Helper()
		runs := make([]*model.Pipeline, n)
		for i := range runs {
			number++
			runs[i] = &model.Pipeline{RepoID: repo.ID, Number: number, Event: model.EventPush, Branch: "main", Sender: "bert", Status: status}
		}
		insertAll(t, store, runs, 100)
	}
	// the last two fail the same step, whatever is before them
	broken := func() {
		t.Helper()
		for range 2 {
			main(1, model.StatusFailure)
			require.NoError(t, store.WorkflowsCreate([]*model.Workflow{{
				PipelineID: number, PID: 1, Name: "test", State: model.StatusFailure,
				Children: []*model.Step{{UUID: fmt.Sprint(number), PipelineID: number, PID: 2, PPID: 1, Name: "unit", State: model.StatusFailure}},
			}}))
		}
		_, err := store.engine.Exec("UPDATE pipelines SET created = number")
		require.NoError(t, err)
	}
	greenAt := func() int64 {
		t.Helper()
		b, err := store.PullMainJudge(repo)
		require.NoError(t, err)
		require.NotNil(t, b)
		return b.GreenAt
	}
	main(1, model.StatusFailure)
	main(1, model.StatusSuccess)
	main(model.MainGreenRuns-3, model.StatusFailure)
	broken()
	assert.EqualValues(t, 2, greenAt(), "the oldest looked at")
	main(1, model.StatusKilled)
	broken()
	assert.EqualValues(t, number-model.MainGreenRuns+1, greenAt(), "none is green")

	_, err := store.engine.Exec("DELETE FROM pipelines WHERE number <= 100")
	require.NoError(t, err)
	assert.Zero(t, greenAt(), "it has no more, and none is green")
}

// TestPullMainPlan: MariaDB reads the runs of a default branch in the order of
// their index, and their steps and workflows by the pipelines.
func TestPullMainPlan(t *testing.T) {
	if driver, _ := testDriverConfig(); driver != "mysql" {
		t.Skip("of MariaDB")
	}
	store, repo := newPullStore(t)
	repo.Branch = "main"
	const n = 6000
	var (
		runs      []*model.Pipeline
		workflows []*model.Workflow
		steps     []*model.Step
	)
	for i := range int64(n) {
		// every other one is of the branch: it may seem as cheap to read all by id
		branch := []string{"main", "other"}[i%2]
		p := &model.Pipeline{RepoID: repo.ID, Number: i + 1, Event: model.EventPush, Branch: branch, Sender: "bert", Status: model.StatusFailure, Commit: fmt.Sprint("c", i)}
		switch {
		case i == n-300:
			p.Status = model.StatusSuccess
		case i > n-300 && i <= n-200:
			p.Status = model.StatusKilled
		}
		if i%6 == 5 {
			p.Event, p.Cron, p.Branch = model.EventCron, "nightly", "main"
		}
		runs = append(runs, p)
		workflows = append(workflows, &model.Workflow{PipelineID: i + 1, PID: 1, Name: "test", State: model.StatusFailure})
		steps = append(steps, &model.Step{UUID: fmt.Sprint(i), PipelineID: i + 1, PID: 2, PPID: 1, Name: "unit", State: model.StatusFailure})
	}
	insertAll(t, store, runs, 100)
	insertAll(t, store, workflows, 100)
	insertAll(t, store, steps, 100)
	require.NoError(t, store.CronCreate(&model.Cron{RepoID: repo.ID, Name: "nightly", Schedule: "@daily", Branch: "main", Enabled: true}, model.ChangedBy{}))
	_, err := store.engine.Query("ANALYZE TABLE pipelines, workflows, steps")
	require.NoError(t, err)

	asked := &askedQueries{all: true}
	store.engine.AddHook(asked)
	breaks, err := store.judgeBreaks(repo)
	require.NoError(t, err)
	require.Len(t, breaks, 2)
	assert.EqualValues(t, 51, breaks[0].SuspectsTotal, "with those killed")
	keys := map[string][]string{
		"pipelines": {"IDX_pipelines_pipelines_repo_event_branch", "IDX_pipelines_pipelines_repo_cron"},
		"steps":     {"IDX_steps_pipeline_id", "UQE_steps_s"},
		"workflows": {"IDX_workflows_pipeline_id", "UQE_workflows_s"},
	}
	var read []string
	for _, query := range slices.Clone(asked.queries) {
		plan := explained(t, store.engine, query)
		require.Len(t, plan, 1, query.sql)
		table := plan[0]["table"]
		if table == "crons" {
			continue // a few rows
		}
		read = append(read, table)
		of := keys[table]
		if strings.Contains(query.sql, "reused_workflows") || strings.HasPrefix(query.sql, "SELECT `created`") {
			of = []string{"PRIMARY"} // which of them are restarts, or when the oldest was made, by their ids
		}
		assert.Contains(t, of, plan[0]["key"], "%s: %v", query.sql, plan[0])
		assert.NotEqual(t, "index", plan[0]["type"], "%s: %v", query.sql, plan[0])
		assert.NotContains(t, plan[0]["Extra"], "filesort", query.sql)
	}
	failed := []string{"pipelines", "steps", "workflows"}
	judged := append([]string{"pipelines"}, failed...)
	branch := slices.Concat(judged, judged, []string{"pipelines", "pipelines"})
	// no run of the cron is green: it is looked for, among how many, and when the oldest of them was
	cron := slices.Concat(judged, judged, failed, slices.Repeat([]string{"pipelines"}, 5))
	assert.Equal(t, slices.Concat(branch, cron), read, "the last runs and what they failed, more of them, then the suspects and their count, or the last green run and the owner")
}

// TestPullMainJudgeOf: only the runs of the pushes to the default branch by its
// very name tell whether it is broken.
func TestPullMainJudgeOf(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	for i, p := range []model.Pipeline{
		{RepoID: repo.ID, Event: model.EventPush, Branch: "Main"},
		{RepoID: repo.ID, Event: model.EventCron, Branch: "main"},
		{RepoID: other.ID, Event: model.EventPush, Branch: "main"},
	} {
		for range 2 {
			p.Sender, p.Finished = "bert", int64(i+1)
			failingRun(t, store, p, model.StatusFailure, "unit")
		}
	}
	for branch, broken := range map[string]bool{"": false, "main": false, "Main": true} {
		repo.Branch = branch
		b, err := store.PullMainJudge(repo)
		require.NoError(t, err)
		assert.Equal(t, broken, b != nil, branch)
	}
}

// TestPullHeadStale: one on whose head nothing ran, though it did on an older
// commit, is told of.
func TestPullHeadStale(t *testing.T) {
	store, repo := newPullStore(t)
	same := func(*model.Pull) bool { return false }
	stale := func(number int64) bool {
		_, _, err := store.PullApply(repo, number, 0, same, nil)
		require.NoError(t, err)
		row, err := store.PullFind(repo.ID, number)
		require.NoError(t, err)
		return row.HeadStale
	}
	for number := range int64(2) {
		_, err := savePull(store, repo, &model.Pull{Number: number + 1, State: model.PullOpen, HeadSHA: "b"}, 0)
		require.NoError(t, err)
	}
	require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: "1", Commit: "a", Status: model.StatusSuccess}))
	assert.True(t, stale(1))
	assert.False(t, stale(2), "nothing ever ran")
	require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: "1", Commit: "b", Status: model.StatusPending}))
	assert.False(t, stale(1))
}

// TestPullTurnStored: what a pull request waits for is stored whole, those due
// are told the longest first, those nobody will move counted.
func TestPullTurnStored(t *testing.T) {
	store, repo := newPullStore(t)
	for i, turn := range []model.PullTurn{
		{
			Group: model.PullGroupAwaitingReview, MoverRole: model.PullRoleReviewer, Movers: []string{"a", "b"}, WaitingSince: 5, FlipAt: 100,
			Also: []model.PullTag{model.PullTagBehind}, Tasks: []model.PullTask{{Login: "a", Kind: model.PullTaskReview, Since: 5}},
		},
		{Group: model.PullGroupDormant, FlipAt: 50, Orphan: model.PullOrphanBotAuthor},
		{Group: model.PullGroupDormant, FlipAt: 101},
		{Group: model.PullGroupNoCI, Orphan: model.PullOrphanBotAuthor},
		{Group: model.PullGroupNoCI, FlipAt: 1, Orphan: model.PullOrphanParked}, // merged
	} {
		row := &model.Pull{Number: int64(i + 1), State: model.PullOpen, PullTurn: turn}
		if i == 4 {
			row.State = model.PullMerged
		}
		_, err := savePull(store, repo, row, 0)
		require.NoError(t, err)
		found, err := store.PullFind(repo.ID, row.Number)
		require.NoError(t, err)
		assert.True(t, turn.Equal(&found.PullTurn), "%+v", found.PullTurn)
	}
	numbers := func(now int64, limit int) (numbers []int64) {
		due, err := store.PullsFlipping(now, limit)
		require.NoError(t, err)
		for _, row := range due {
			assert.Equal(t, repo.ID, row.RepoID)
			numbers = append(numbers, row.Number)
		}
		return numbers
	}
	assert.Equal(t, []int64{2, 1}, numbers(100, 9))
	assert.Equal(t, []int64{2}, numbers(100, 1))
	assert.Empty(t, numbers(49, 9))
	orphans, err := store.PullOrphans()
	require.NoError(t, err)
	assert.Equal(t, map[model.PullOrphan]int64{model.PullOrphanBotAuthor: 2}, orphans)

	repo.IsActive = false
	require.NoError(t, store.UpdateRepo(repo))
	assert.Empty(t, numbers(100, 9), "nobody reads them any more")
	orphans, err = store.PullOrphans()
	require.NoError(t, err)
	assert.Empty(t, orphans)
}

// TestPullMergeHeld: what was known of whether one merges is held through a push
// to its base, and through another.
func TestPullMergeHeld(t *testing.T) {
	store, repo := newPullStore(t)
	for i, merge := range []model.Pull{
		{Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateBehind},
		{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateBlocked},
		{},
	} {
		merge.Number, merge.State, merge.BaseRef = int64(i+1), model.PullOpen, "main"
		_, err := savePull(store, repo, &merge, 0)
		require.NoError(t, err)
	}
	for range 2 {
		_, err := store.PullsBasePushed(repo, "main", 77)
		require.NoError(t, err)
		for i, held := range []model.PullMergeState{model.PullMergeStateBehind, model.PullMergeStateConflicts, ""} {
			row, err := store.PullFind(repo.ID, int64(i+1))
			require.NoError(t, err)
			assert.Equal(t, held, row.MergeHeld)
			assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
		}
	}
}

// TestPullTurnAtOnce: of a push, a pipeline that ends, a push to the base and a
// review written at once, in whatever order, the row tells what it waits for of
// all of them.
func TestPullTurnAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	repo.Branch = "main"
	require.NoError(t, store.UpdateRepo(repo))
	writer := pulls.NewWriter(store, func(*model.Repo) (forge.Forge, error) { return nil, nil }, nil, func(int64) {})
	now := time.Now().Unix()
	for i := range int64(20) {
		number := i + 1
		apply := func(change func(*model.Pull) bool) {
			_, err := writer.Apply(repo, number, nil, change)
			assert.NoError(t, err)
		}
		apply(func(row *model.Pull) bool {
			row.State, row.Author, row.HeadSHA, row.BaseRef, row.LastPushAt = model.PullOpen, "anna", "a", "main", now-100
			row.Mergeable, row.MergeState = model.PullMergeableYes, model.PullMergeStateReady
			return true
		})
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, PullRequest: fmt.Sprint(number), Commit: "b", Status: model.StatusRunning, Started: now - 75}
		require.NoError(t, store.CreatePipeline(p))
		var wg sync.WaitGroup
		wg.Go(func() {
			apply(func(row *model.Pull) bool {
				row.HeadSHA, row.LastPushAt = "b", now-80
				return true
			})
		})
		wg.Go(func() {
			ended := *p
			ended.Status, ended.Finished = model.StatusSuccess, now-70
			assert.NoError(t, store.UpdatePipeline(&ended))
			apply(func(*model.Pull) bool { return false })
		})
		wg.Go(func() {
			_, err := store.PullsBasePushed(repo, "main", now-60)
			assert.NoError(t, err)
		})
		wg.Go(func() {
			apply(func(row *model.Pull) bool {
				row.ReviewOf, row.Reviewers = 1, []model.PullReviewer{{Login: "bert", Requested: true, RequestedAt: now - 85}}
				return true
			})
		})
		wg.Wait()
		row, err := store.PullFind(repo.ID, number)
		require.NoError(t, err)
		assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
		assert.Equal(t, model.PullMergeStateReady, row.MergeHeld)
		assert.Equal(t, p.ID, row.HeadPipelineID)
		assert.Equal(t, []any{model.PullGroupAwaitingReview, "bert", now - 85}, []any{row.Group, strings.Join(row.Movers, ","), row.WaitingSince}, "%+v", row)
	}
}

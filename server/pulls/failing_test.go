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

package pulls

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// failingRun is a pull request, 1, whose pipelines run and fail.
type failingRun struct {
	*fixture
	observer *HeadObserver
	// wrote counts the transactions of pull requests
	wrote   *failingStore
	started int
}

// newFailingRun has the default branch confirmed to fail main > broken, for bert to
// repair.
func newFailingRun(t *testing.T) *failingRun {
	fx, _ := newPagedFixture(t)
	fx.repo.Branch = "main"
	require.NoError(t, fx.store.UpdateRepo(fx.repo))
	fr := &failingRun{fixture: fx, observer: NewHeadObserver(fx.Reader), wrote: &failingStore{PullStore: fx.store}}
	fr.breakMain(t, "broken")
	fx.hooked(openPR(10, "h"))
	fx.writer.store = fr.wrote
	return fr
}

// breakMain has the default branch fail the steps of the workflow main twice.
func (fr *failingRun) breakMain(t *testing.T, steps ...string) {
	t.Helper()
	for range 2 {
		p := fr.start(t, model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: "bert", Commit: "m"}, "main/"+strings.Join(steps, "/"))
		for i := range steps {
			fr.fail(t, p, 0, i)
		}
		fr.end(t, p, model.StatusFailure)
	}
	fr.judgeEnded(t.Context())
}

// ofPull is a pipeline of the pull request on its head, that restarts a part of
// another when it takes over workflows of it.
func ofPull(taken ...*model.ReusedWorkflow) model.Pipeline {
	return model.Pipeline{
		Event: model.EventPull, PullRequest: "1", Ref: "refs/pull/1/head", Commit: "h", Branch: "main",
		PartialRestart: len(taken) > 0, ReusedWorkflows: taken,
	}
}

// start has a pipeline run, with a workflow of the steps of each name, given as
// workflow/step/step, all of them running.
func (fr *failingRun) start(t *testing.T, p model.Pipeline, workflows ...string) *model.Pipeline {
	t.Helper()
	p.RepoID, p.Status, p.Started = fr.repo.ID, model.StatusRunning, fr.at.Unix()
	require.NoError(t, fr.store.CreatePipeline(&p))
	for i, of := range workflows {
		names := strings.Split(of, "/")
		w := &model.Workflow{PipelineID: p.ID, PID: 100 * (i + 1), Name: names[0], State: model.StatusRunning}
		for n, name := range names[1:] {
			fr.started++
			w.Children = append(w.Children, &model.Step{
				UUID: fmt.Sprint("step-", p.ID, "-", fr.started), PipelineID: p.ID, PID: w.PID + n + 1, PPID: w.PID, Name: name,
				State: model.StatusRunning, Started: 5, Failure: model.FailureFail,
			})
		}
		p.Workflows = append(p.Workflows, w)
	}
	require.NoError(t, fr.store.WorkflowsCreate(p.Workflows))
	fr.observer.Observe(fr.repo, &p)
	return &p
}

// told has a change of the workflow told, with it alone, as that of a step is.
func (fr *failingRun) told(p *model.Pipeline, w *model.Workflow) {
	of := *p
	of.Workflows = []*model.Workflow{w}
	fr.observer.Observe(fr.repo, &of)
}

// fail has a step of a workflow fail.
func (fr *failingRun) fail(t *testing.T, p *model.Pipeline, workflow, step int) {
	t.Helper()
	w := p.Workflows[workflow]
	w.Children[step].State, w.Children[step].Finished = model.StatusFailure, fr.at.Unix()
	require.NoError(t, fr.store.StepUpdate(w.Children[step]))
	fr.told(p, w)
}

// lose has a workflow lose its agent and run again, told as of its pipeline.
func (fr *failingRun) lose(t *testing.T, p *model.Pipeline, workflow int) {
	t.Helper()
	was := p.Workflows[workflow]
	w, err := fr.store.WorkflowAttemptEnd(was.ID, max(was.Attempt, 1), model.AttemptAgentLost)
	require.NoError(t, err)
	p.Workflows[workflow] = w
	fr.told(p, w)
}

// ends has a workflow end failed, and the pipeline told whole.
func (fr *failingRun) ends(t *testing.T, p *model.Pipeline, workflow int) {
	t.Helper()
	w := p.Workflows[workflow]
	w.State, w.Finished = model.StatusFailure, fr.at.Unix()
	require.NoError(t, fr.store.WorkflowUpdate(w))
	fr.observer.Observe(fr.repo, p)
}

// end has the pipeline end, its workflows that run with it: of a failed one those
// failed that failed a step, the others passed.
func (fr *failingRun) end(t *testing.T, p *model.Pipeline, status model.StatusValue) {
	t.Helper()
	for _, w := range p.Workflows {
		if w.State == model.StatusRunning {
			w.State = status
			if status == model.StatusFailure && !slices.ContainsFunc(w.Children, func(s *model.Step) bool { return s.State.Failed() }) {
				w.State = model.StatusSuccess
			}
			require.NoError(t, fr.store.WorkflowUpdate(w))
		}
	}
	p.Status, p.Finished = status, fr.at.Unix()
	require.NoError(t, fr.store.UpdatePipeline(p))
	fr.observer.Observe(fr.repo, p)
}

func (fr *failingRun) later() int64 {
	fr.at = fr.at.Add(time.Minute)
	return fr.at.Unix()
}

// waits asserts whose move it is since when, and whether its CI still runs.
func (fr *failingRun) waits(t *testing.T, group model.PullGroup, since int64, runs bool, why ...any) {
	t.Helper()
	row := fr.pull(t, 1)
	assert.Equal(t, []any{group, since}, []any{row.Group, row.WaitingSince}, why...)
	var also []model.PullTag
	if runs {
		also = []model.PullTag{model.PullTagCIRunning}
	}
	assert.Equal(t, also, row.Also, why...)
}

// writes counts the transactions since it was last called.
func (fr *failingRun) writes() int {
	n := len(fr.wrote.tried)
	fr.wrote.tried = nil
	return n
}

// TestFailingAtOnce: a pull request is the author's to fix since the first failure of
// its pipeline, once; neither the next ones nor the end change that, nor tell it again.
func TestFailingAtOnce(t *testing.T) {
	for name, draft := range map[string]bool{"ready": false, "draft": true} {
		t.Run(name, func(t *testing.T) {
			fr := newFailingRun(t)
			red := model.PullGroupReadyRed
			if draft {
				red = model.PullGroupDraftRed
				told := openPR(20, "h")
				told.Draft = true
				fr.hooked(told)
			}
			p := fr.start(t, ofPull(), "web/one/two", "test/unit")
			fr.waits(t, model.PullGroupInProgress, p.Created, false)
			fr.writes()
			before := fr.pull(t, 1)

			since := fr.later()
			fr.fail(t, p, 0, 0)
			row := fr.pull(t, 1)
			fr.waits(t, red, since, true)
			assert.Equal(t, []string{"anna"}, row.Movers)
			assert.True(t, shown(before, row), "it is told")
			assert.Equal(t, 1, fr.writes())

			fr.later()
			fr.fail(t, p, 0, 1)
			fr.ends(t, p, 0)
			fr.told(p, p.Workflows[1])
			assert.Zero(t, fr.writes(), "once a pipeline")
			assert.Equal(t, row, fr.pull(t, 1))

			fr.later()
			fr.end(t, p, model.StatusFailure)
			fr.waits(t, red, since, false, "its end moves nothing")
			assert.False(t, shown(row, fr.pull(t, 1)), "nor tells it again")
			assert.Equal(t, row.FlipAt, fr.pull(t, 1).FlipAt)
			assert.Empty(t, fr.observer.live)
		})
	}
}

// TestFailingApproved: a failure is the author's to fix, whatever was approved.
func TestFailingApproved(t *testing.T) {
	fx, f := newReviewFixture(t)
	s := f.told(1, 1000)
	s.Events = []forge_types.PullEvent{{Kind: forge_types.PullEventReview, At: 600, Actor: user("bert"), State: model.PullReviewApproved}}
	fx.read(t)
	fr := &failingRun{fixture: fx, observer: NewHeadObserver(fx.Reader)}
	p := fr.start(t, ofPull(), "web/one")
	fx.after(t, 0)
	assert.Equal(t, model.PullGroupInProgress, fx.group(t))
	since := fr.later()
	fr.fail(t, p, 0, 0)
	assert.Equal(t, []any{model.PullGroupReadyRed, since}, []any{fx.group(t), fx.pull(t, 1).WaitingSince})
}

// TestFailingNot: what will not end the pipeline red calls nobody.
func TestFailingNot(t *testing.T) {
	for name, change := range map[string]func(*model.Step){
		"ignored":              func(s *model.Step) { s.State, s.Failure = model.StatusFailure, model.FailureIgnore },
		"cancels the pipeline": func(s *model.Step) { s.State, s.Failure = model.StatusFailure, model.FailureCancel },
		"killed":               func(s *model.Step) { s.State = model.StatusKilled },
		"canceled":             func(s *model.Step) { s.State = model.StatusCanceled },
		"skipped":              func(s *model.Step) { s.State = model.StatusSkipped },
	} {
		t.Run(name, func(t *testing.T) {
			fr := newFailingRun(t)
			p := fr.start(t, ofPull(), "web/one/two")
			step := p.Workflows[0].Children[0]
			change(step)
			require.NoError(t, fr.store.StepUpdate(step))
			fr.told(p, p.Workflows[0])
			fr.waits(t, model.PullGroupInProgress, p.Created, false)
		})
	}
}

// TestFailingAgentLost: a workflow that lost its agent and runs again did not fail,
// not for a moment; what failed of it before is gone with the attempt. It fails once
// it runs no more.
func TestFailingAgentLost(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one/two", "test/unit")
	row := fr.pull(t, 1)
	lose := func() {
		t.Helper()
		w, err := fr.store.WorkflowAttemptEnd(p.Workflows[0].ID, p.Workflows[0].Attempt, model.AttemptAgentLost)
		require.NoError(t, err)
		p.Workflows[0] = w
		// whoever writes the row next, before the change is told or after
		_, err = fr.writer.Apply(fr.repo, 1, nil, unchanged)
		require.NoError(t, err)
		assert.Equal(t, model.PullGroupInProgress, fr.group(t))
		fr.told(p, w)
	}
	lose()
	assert.Equal(t, row, fr.pull(t, 1), "nothing is written")

	since := fr.later()
	fr.fail(t, p, 0, 0)
	fr.waits(t, model.PullGroupReadyRed, since, true)
	// told by the loss alone, no other write
	w, err := fr.store.WorkflowAttemptEnd(p.Workflows[0].ID, p.Workflows[0].Attempt, model.AttemptAgentLost)
	require.NoError(t, err)
	p.Workflows[0] = w
	fr.told(p, w)
	fr.waits(t, model.PullGroupInProgress, p.Created, false, "it runs again")

	// lost for good: no step failed, the workflow did
	since = fr.later()
	for _, step := range w.Children {
		step.State = model.StatusCanceled
		require.NoError(t, fr.store.StepUpdate(step))
	}
	fr.ends(t, p, 0)
	fr.waits(t, model.PullGroupReadyRed, since, true)
}

// TestFailingAfterRestartOfServer: a server that knows of no pipeline yet takes what
// its row tells: it writes nothing anew, and sees that what failed runs again.
func TestFailingAfterRestartOfServer(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one/two", "test/unit")
	since := fr.later()
	fr.fail(t, p, 0, 0)
	row := fr.pull(t, 1)

	fr.later()
	fr.observer = NewHeadObserver(fr.Reader)
	require.NoError(t, fr.refold(t.Context(), fr.repo))
	fr.told(p, p.Workflows[1])
	fr.told(p, p.Workflows[0])
	assert.Equal(t, row, fr.pull(t, 1))
	fr.waits(t, model.PullGroupReadyRed, since, true)

	w, err := fr.store.WorkflowAttemptEnd(p.Workflows[0].ID, p.Workflows[0].Attempt, model.AttemptAgentLost)
	require.NoError(t, err)
	fr.told(p, w)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
}

// TestFailingAfterRestartOfServerLost: the workflow that failed is first told to a
// server that began since when it runs again.
func TestFailingAfterRestartOfServerLost(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one/two", "test/unit")
	fr.fail(t, p, 0, 0)
	fr.observer = NewHeadObserver(fr.Reader)
	fr.told(p, p.Workflows[1])
	assert.Equal(t, model.PullGroupReadyRed, fr.group(t))
	fr.lose(t, p, 0)
	fr.waits(t, model.PullGroupInProgress, p.Created, false)
}

// TestFailingRefold: the timer finds a failure nobody told of, and leaves alone a row
// that has it.
func TestFailingRefold(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one")
	step := p.Workflows[0].Children[0]
	step.State = model.StatusFailure
	require.NoError(t, fr.store.StepUpdate(step))
	since := fr.later()
	require.NoError(t, fr.refold(t.Context(), fr.repo))
	fr.waits(t, model.PullGroupReadyRed, since, true)
	fr.writes()
	fr.later()
	require.NoError(t, fr.refold(t.Context(), fr.repo))
	assert.Zero(t, fr.writes())
}

// TestFailingAsMain: while a pipeline failed only what the default branch fails too
// nobody is called; once it failed more its author is, and stays so.
func TestFailingAsMain(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "main/broken/other", "web/one")
	fr.later()
	fr.fail(t, p, 0, 0)
	fr.waits(t, model.PullGroupInProgress, p.Created, false)
	fr.writes()
	require.NoError(t, fr.refold(t.Context(), fr.repo))
	assert.Zero(t, fr.writes(), "the timer finds the same")
	since := fr.later()
	fr.end(t, p, model.StatusFailure)
	fr.waits(t, model.PullGroupMainRed, since, false)
	assert.Equal(t, []string{"bert"}, fr.pull(t, 1).Movers)

	fr.later()
	p = fr.start(t, ofPull(), "main/broken/other", "web/one")
	fr.fail(t, p, 0, 0)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
	since = fr.later()
	fr.fail(t, p, 0, 1)
	fr.waits(t, model.PullGroupReadyRed, since, true)

	// the branch fails that too by now: the move does not go back while it runs
	fr.later()
	fr.breakMain(t, "broken", "other")
	fr.waits(t, model.PullGroupReadyRed, since, true)
}

// TestFailingAsMainThenOwn: a workflow failed what the default branch does, lost its
// agent, and fails something else as it runs again: as much as before, but not that.
func TestFailingAsMainThenOwn(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "main/broken/other", "web/one")
	fr.fail(t, p, 0, 0)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
	fr.lose(t, p, 0)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
	since := fr.later()
	fr.fail(t, p, 0, 1)
	fr.waits(t, model.PullGroupReadyRed, since, true)
}

// TestFailingAsMainAndLost: a workflow that failed without a step, its agents lost, is
// nothing the default branch explains: it is the author's, while the pipeline runs and
// after, by the event, by the timer and when it was taken over.
func TestFailingAsMainAndLost(t *testing.T) {
	for name, tell := range map[string]func(*testing.T, *failingRun, *model.Pipeline){
		"by its event": func(_ *testing.T, fr *failingRun, p *model.Pipeline) { fr.observer.Observe(fr.repo, p) },
		"by the timer": func(t *testing.T, fr *failingRun, _ *model.Pipeline) {
			t.Helper()
			require.NoError(t, fr.refold(t.Context(), fr.repo))
		},
	} {
		t.Run(name, func(t *testing.T) {
			fr := newFailingRun(t)
			p := fr.start(t, ofPull(), "main/broken", "web/one", "test/unit")
			fr.fail(t, p, 0, 0)
			assert.Equal(t, model.PullGroupInProgress, fr.group(t))
			w := p.Workflows[1]
			w.State, w.Children[0].State = model.StatusFailure, model.StatusKilled
			require.NoError(t, fr.store.WorkflowUpdate(w))
			require.NoError(t, fr.store.StepUpdate(w.Children[0]))
			since := fr.later()
			tell(t, fr, p)
			fr.waits(t, model.PullGroupReadyRed, since, true)

			fr.later()
			fr.end(t, p, model.StatusFailure)
			fr.waits(t, model.PullGroupReadyRed, since, false)
		})
	}
}

// TestFailingAtOnceTold: of changes told at the same time none is taken back by the
// answer of one before it: the loss of the agent is seen after them.
func TestFailingAtOnceTold(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one/two", "test/unit")
	w := p.Workflows[0]
	w.Children[0].State = model.StatusFailure
	require.NoError(t, fr.store.StepUpdate(w.Children[0]))
	var tellers sync.WaitGroup
	for range 8 {
		tellers.Go(func() { fr.told(p, w) })
		tellers.Go(func() { fr.told(p, p.Workflows[1]) })
	}
	tellers.Wait()
	assert.Equal(t, model.PullGroupReadyRed, fr.group(t))
	assert.True(t, fr.observer.live[p.ID].failing)
	fr.lose(t, p, 0)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
}

// TestFailingMainRepaired: what nobody was called for is the author's once the
// default branch passes.
func TestFailingMainRepaired(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "main/broken", "web/one")
	fr.fail(t, p, 0, 0)
	assert.Equal(t, model.PullGroupInProgress, fr.group(t))
	green := fr.start(t, model.Pipeline{Event: model.EventPush, Branch: "main", Ref: "refs/heads/main", Sender: "bert", Commit: "g"}, "main/broken")
	fr.end(t, green, model.StatusSuccess)
	since := fr.later()
	fr.judgeEnded(t.Context())
	fr.waits(t, model.PullGroupReadyRed, since, true)
}

// TestFailingRestarted: the restart of all that failed is the move of the author; of a
// part of it, what is left fails since it did.
func TestFailingRestarted(t *testing.T) {
	fr := newFailingRun(t)
	first := fr.start(t, ofPull(), "web/one", "test/unit/clean")
	since := fr.later()
	fr.fail(t, first, 0, 0)
	fr.ends(t, first, 0)
	fr.fail(t, first, 1, 0) // and runs on
	taken := func(w *model.Workflow, awaits bool) *model.ReusedWorkflow {
		return &model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, State: w.State, AwaitsRerun: awaits}
	}

	fr.later()
	fr.start(t, ofPull(taken(first.Workflows[1], false)), "web/one")
	fr.waits(t, model.PullGroupReadyRed, since, true, "test still fails")

	fr.later()
	second := fr.start(t, ofPull(taken(first.Workflows[1], true)), "web/one")
	fr.waits(t, model.PullGroupInProgress, second.Created, false, "it is run again")

	since = fr.later()
	fr.fail(t, second, 0, 0)
	fr.waits(t, model.PullGroupReadyRed, since, true, "it failed again")

	// another run of all of it, then a push
	fr.later()
	third := fr.start(t, ofPull(), "web/one")
	fr.waits(t, model.PullGroupInProgress, third.Created, false)
	fr.fail(t, third, 0, 0)
	assert.Equal(t, model.PullGroupReadyRed, fr.group(t))
	fr.hooked(openPR(fr.at.Unix(), "h2"))
	assert.Equal(t, model.PullGroupNoCI, fr.group(t))
	assert.Zero(t, fr.pull(t, 1).HeadFailingAt)
}

// TestFailingTakenOver: what fails in the pipeline a workflow was taken over from is
// of the restart that took it over at once.
func TestFailingTakenOver(t *testing.T) {
	fr := newFailingRun(t)
	first := fr.start(t, ofPull(), "web/one", "test/unit/clean")
	w := first.Workflows[1]
	second := fr.start(t, ofPull(&model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, State: w.State}), "web/one")
	fr.waits(t, model.PullGroupInProgress, second.Created, false)
	since := fr.later()
	fr.fail(t, first, 1, 0)
	fr.waits(t, model.PullGroupReadyRed, since, true)

	fr.later()
	fr.ends(t, first, 1)
	second.ReusedWorkflows[0].State = model.StatusFailure
	fr.observer.Observe(fr.repo, second)
	fr.end(t, second, model.StatusFailure)
	fr.waits(t, model.PullGroupReadyRed, since, false)
}

// TestFailingTakenOverLost: a workflow that was taken over failed a step, lost its
// agent and runs again, which its own pipeline tells: the restart is not red any more.
func TestFailingTakenOverLost(t *testing.T) {
	fr := newFailingRun(t)
	first := fr.start(t, ofPull(), "web/one", "test/unit/clean")
	w := first.Workflows[1]
	second := fr.start(t, ofPull(&model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, State: w.State}), "web/one")
	since := fr.later()
	fr.fail(t, first, 1, 0)
	fr.waits(t, model.PullGroupReadyRed, since, true)
	fr.lose(t, first, 1)
	fr.waits(t, model.PullGroupInProgress, second.Created, false)
}

// TestFailingTakenOverTold: the restart alone tells how what it took over ended.
func TestFailingTakenOverTold(t *testing.T) {
	fr := newFailingRun(t)
	first := fr.start(t, ofPull(), "web/one", "test/unit")
	w := first.Workflows[1]
	taken := &model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, State: w.State}
	second := fr.start(t, ofPull(taken), "web/one")
	w.State, taken.State = model.StatusFailure, model.StatusFailure
	require.NoError(t, fr.store.WorkflowUpdate(w))
	since := fr.later()
	fr.observer.Observe(fr.repo, second)
	fr.waits(t, model.PullGroupReadyRed, since, true)
}

// TestFailingCanceled: one that is canceled has no verdict, whatever failed of it.
func TestFailingCanceled(t *testing.T) {
	fr := newFailingRun(t)
	p := fr.start(t, ofPull(), "web/one", "test/unit")
	fr.fail(t, p, 0, 0)
	at := fr.later()
	fr.end(t, p, model.StatusKilled)
	fr.waits(t, model.PullGroupNoCI, at, false)
	assert.Zero(t, fr.pull(t, 1).HeadFailingAt)
}

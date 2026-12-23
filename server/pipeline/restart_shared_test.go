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

//go:build test

package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// lockedEvents is a publisher several ends use at once.
type lockedEvents struct {
	mu sync.Mutex
	recordedEvents
}

func (e *lockedEvents) PublishPipelineEvent(ctx context.Context, repo *model.Repo, p *model.Pipeline) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.recordedEvents.PublishPipelineEvent(ctx, repo, p)
}

// sharedPipelines are an original pipeline whose flaky failed and whose slow
// runs, and its restart, which reruns flaky and took slow over.
type sharedPipelines struct {
	store               store.Store
	repo                *model.Repo
	original, restarted *model.Pipeline
	slow, rerun         *model.Workflow
}

// openStore opens the sqlite database of the file.
func openStore(path string) (store.Store, error) {
	return datastore.NewEngine(&store.Opts{Driver: "sqlite3", Config: path + "?_busy_timeout=5000", XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1}})
}

// migrated is the file of an empty database, migrated once for all tests: that
// takes longer than most of them.
var migrated = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "migrated")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "test.sqlite")
	s, err := openStore(path)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(s.Migrate(context.Background(), true), s.Close()); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// newMigratedStore is an empty store of the test's own.
func newMigratedStore(t *testing.T) store.Store {
	t.Helper()
	empty, err := migrated()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "test.sqlite")
	require.NoError(t, os.WriteFile(path, empty, 0o600))
	s, err := openStore(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newSharedPipelines(t *testing.T, reused ...*model.ReusedWorkflow) *sharedPipelines {
	t.Helper()
	s := newMigratedStore(t)

	p := &sharedPipelines{store: s, repo: &model.Repo{UserID: 1, FullName: "o/r", Owner: "o", Name: "r"}}
	require.NoError(t, s.CreateRepo(p.repo))
	p.create(t, reused...)
	return p
}

// create makes the two pipelines anew.
func (p *sharedPipelines) create(t *testing.T, reused ...*model.ReusedWorkflow) {
	t.Helper()
	s := p.store
	create := func(pl *model.Pipeline, workflows ...*model.Workflow) {
		pl.RepoID, pl.Status = p.repo.ID, model.StatusRunning
		require.NoError(t, s.CreatePipeline(pl))
		for i, w := range workflows {
			w.PipelineID, w.PID = pl.ID, i+1
		}
		require.NoError(t, s.WorkflowsCreate(workflows))
	}
	p.original = &model.Pipeline{}
	p.slow = &model.Workflow{Name: "slow", State: model.StatusRunning}
	create(p.original, &model.Workflow{Name: "flaky", State: model.StatusFailure, Finished: 5}, p.slow)
	p.restarted = &model.Pipeline{PartialRestart: true, ReusedWorkflows: append(reused, &model.ReusedWorkflow{
		Name: "slow", PipelineNumber: p.original.Number, WorkflowID: p.slow.ID, State: model.StatusRunning,
	})}
	p.rerun = &model.Workflow{Name: "flaky", State: model.StatusRunning}
	create(p.restarted, p.rerun)
}

// end ends a workflow of the pipeline as its agent's report does.
func (p *sharedPipelines) end(t *testing.T, e WorkflowEnd, of *model.Pipeline, w *model.Workflow, state model.StatusValue, at int64) {
	t.Helper()
	ended := *w
	ended.State, ended.Finished = state, at
	won, err := p.store.WorkflowFinish(&ended)
	assert.NoError(t, err)
	assert.True(t, won)
	current, err := p.store.GetPipeline(of.ID)
	assert.NoError(t, err)
	assert.NoError(t, e.Ended(t.Context(), zerolog.Nop(), p.repo, current, &ended))
}

func (p *sharedPipelines) get(t *testing.T, of *model.Pipeline) *model.Pipeline {
	t.Helper()
	got, err := p.store.GetPipeline(of.ID)
	require.NoError(t, err)
	return got
}

// A restart ends once its own workflows and the ones it took over ended,
// whichever is last, with the state of all.
func TestRestartEndsWithTakenOver(t *testing.T) {
	for _, tt := range []struct {
		name        string
		slowFirst   bool
		slow, rerun model.StatusValue
		want        model.StatusValue
	}{
		{"taken over last", false, model.StatusSuccess, model.StatusSuccess, model.StatusSuccess},
		{"taken over first", true, model.StatusSuccess, model.StatusSuccess, model.StatusSuccess},
		{"taken over fails last", false, model.StatusFailure, model.StatusSuccess, model.StatusFailure},
		{"taken over fails first", true, model.StatusFailure, model.StatusSuccess, model.StatusFailure},
		{"own fails", false, model.StatusSuccess, model.StatusFailure, model.StatusFailure},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newSharedPipelines(t)
			e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
			first := func(at int64) { p.end(t, e, p.restarted, p.rerun, tt.rerun, at) }
			last := func(at int64) { p.end(t, e, p.original, p.slow, tt.slow, at) }
			if tt.slowFirst {
				first, last = last, first
			}
			first(10)
			assert.Equal(t, model.StatusRunning, p.get(t, p.restarted).Status)
			// the sweep of pipelines left unended does not end it early
			require.NoError(t, e.EndPipeline(t.Context(), zerolog.Nop(), p.repo, p.get(t, p.restarted)))
			assert.Equal(t, model.StatusRunning, p.get(t, p.restarted).Status)
			last(20)
			got := p.get(t, p.restarted)
			assert.Equal(t, tt.want, got.Status)
			assert.Equal(t, int64(20), got.Finished, "the latest end of all")
			assert.Equal(t, tt.slow, got.ReusedWorkflows[0].State)
			assert.Equal(t, model.StatusFailure, p.get(t, p.original).Status)
		})
	}
}

// Of the two last ends at once, one ends the restart.
func TestRestartEndsWithTakenOverAtOnce(t *testing.T) {
	p := newSharedPipelines(t)
	for range 20 {
		p.create(t)
		e := WorkflowEnd{Store: p.store, Publisher: &lockedEvents{}}
		var wg sync.WaitGroup
		wg.Go(func() { p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10) })
		wg.Go(func() { p.end(t, e, p.original, p.slow, model.StatusSuccess, 20) })
		wg.Wait()
		require.Equal(t, model.StatusSuccess, p.get(t, p.restarted).Status)
	}
}

// One that awaits its rerun did not run after what it depends on passed,
// however it ended in its own pipeline: the restart does not pass without it.
func TestRestartWithAwaitingFails(t *testing.T) {
	for _, state := range []model.StatusValue{model.StatusSkipped, model.StatusSuccess} {
		p := newSharedPipelines(t, &model.ReusedWorkflow{Name: "after", State: state, AwaitsRerun: true})
		e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
		p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10)
		p.end(t, e, p.original, p.slow, model.StatusSuccess, 20)
		assert.Equal(t, model.StatusFailure, p.get(t, p.restarted).Status, state)
	}
}

// The sweep ends a restart whose workflow taken over is gone with its
// pipeline, as killed: nobody will end it.
func TestRestartEndsWhenTakenOverIsGone(t *testing.T) {
	p := newSharedPipelines(t)
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
	p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10)
	require.NoError(t, p.store.DeletePipeline(p.original))
	require.NoError(t, e.EndPipeline(t.Context(), zerolog.Nop(), p.repo, p.get(t, p.restarted)))
	got := p.get(t, p.restarted)
	assert.Equal(t, model.StatusKilled, got.Status)
	assert.Equal(t, model.StatusKilled, got.ReusedWorkflows[0].State)
}

// What a restart is made out of, by how the restart before stands.
func TestFindRestartSource(t *testing.T) {
	find := func(p *sharedPipelines, of *model.Pipeline) *restartSource {
		t.Helper()
		source, err := findRestartSource(p.store, p.repo, p.get(t, of))
		require.NoError(t, err)
		return source
	}
	flaky := func(p *sharedPipelines) *model.Workflow {
		t.Helper()
		workflows, err := p.store.WorkflowList(p.original)
		require.NoError(t, err)
		return workflows[0]
	}
	supersede := func(p *sharedPipelines, w *model.Workflow, by int64) {
		t.Helper()
		won, err := p.store.WorkflowsSupersede(map[int64]int64{w.ID: w.SupersededBy}, by)
		require.NoError(t, err)
		require.True(t, won)
	}

	for _, tt := range []struct {
		name     string
		status   model.StatusValue
		canceled bool
		restart  bool // of the restart, else of the pipeline
	}{
		{"not started", model.StatusPending, false, true},
		{"running", model.StatusRunning, false, true},
		{"failed", model.StatusFailure, false, true},
		{"failed with an error", model.StatusError, false, true},
		{"a workflow of it was killed", model.StatusKilled, false, true},
		{"canceled", model.StatusKilled, true, false},
		{"canceled before it started", model.StatusCanceled, true, false},
		{"passed", model.StatusSuccess, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newSharedPipelines(t)
			assert.Equal(t, p.original.ID, find(p, p.original).pipeline.ID, "not restarted")
			supersede(p, flaky(p), p.restarted.Number)
			restarted := p.get(t, p.restarted)
			restarted.Status = tt.status
			if tt.canceled {
				restarted.CancelInfo = &model.CancelInfo{}
			}
			require.NoError(t, p.store.UpdatePipeline(restarted))

			source := find(p, p.original)
			items := []*builder.Item{item("flaky", nil)}
			if tt.restart {
				assert.Equal(t, p.restarted.ID, source.pipeline.ID)
				assert.Equal(t, map[int64]int64{p.rerun.ID: 0}, rerunRows(source.workflows, source.laterRuns, items))
				return
			}
			assert.Equal(t, p.original.ID, source.pipeline.ID)
			assert.Equal(t, map[int64]int64{flaky(p).ID: p.restarted.Number, p.rerun.ID: 0}, rerunRows(source.workflows, source.laterRuns, items),
				"a new restart supersedes the run in the restart too")
		})
	}

	t.Run("the newest", func(t *testing.T) {
		p := newSharedPipelines(t)
		supersede(p, flaky(p), p.restarted.Number)
		next := &model.Pipeline{Status: model.StatusRunning, RepoID: p.repo.ID}
		require.NoError(t, p.store.CreatePipeline(next))
		supersede(p, p.rerun, next.Number)
		assert.Equal(t, next.ID, find(p, p.original).pipeline.ID)
		assert.Equal(t, next.ID, find(p, p.restarted).pipeline.ID)

		// canceled: the one before it
		next.Status, next.CancelInfo = model.StatusKilled, &model.CancelInfo{}
		require.NoError(t, p.store.UpdatePipeline(next))
		assert.Equal(t, p.restarted.ID, find(p, p.original).pipeline.ID)
	})

	t.Run("deleted", func(t *testing.T) {
		p := newSharedPipelines(t)
		supersede(p, flaky(p), 999)
		assert.Equal(t, p.original.ID, find(p, p.original).pipeline.ID)
	})
}

// A restart is claimed with the pipeline it is made out of, whichever of the
// two is asked for, and both are let go.
func TestClaimRestartSource(t *testing.T) {
	p := newSharedPipelines(t)
	workflows, err := p.store.WorkflowList(p.original)
	require.NoError(t, err)
	won, err := p.store.WorkflowsSupersede(map[int64]int64{workflows[0].ID: 0}, p.restarted.Number)
	require.NoError(t, err)
	require.True(t, won)
	original, restarted := p.get(t, p.original), p.get(t, p.restarted)

	for _, of := range []*model.Pipeline{original, restarted} {
		source, release, err := claimRestartSource(p.store, p.repo, of)
		require.NoError(t, err)
		assert.Equal(t, restarted.ID, source.pipeline.ID)
		for _, other := range []*model.Pipeline{original, restarted} {
			_, _, err = claimRestartSource(p.store, p.repo, other)
			require.ErrorIs(t, err, &ErrConflict{})
		}
		release()
	}
	_, release, err := claimRestartSource(p.store, p.repo, original)
	require.NoError(t, err, "a refused one holds nothing")
	release()
}

// The failed workflows tell a restart asked again from one of a workflow that
// failed since.
func TestFailedWorkflows(t *testing.T) {
	p := newSharedPipelines(t)
	failed := func(of *model.Pipeline) []int64 {
		t.Helper()
		ids, err := FailedWorkflows(p.store, p.get(t, of))
		require.NoError(t, err)
		return ids
	}
	before := failed(p.original)
	require.Len(t, before, 1)
	assert.Empty(t, failed(p.restarted))
	won, err := p.store.WorkflowsSupersede(map[int64]int64{before[0]: 0}, p.restarted.Number)
	require.NoError(t, err)
	require.True(t, won)
	assert.Equal(t, before, failed(p.original), "restarted")
	p.end(t, WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}, p.original, p.slow, model.StatusFailure, 20)
	assert.Equal(t, append(before, p.slow.ID), failed(p.original))
	assert.Equal(t, []int64{p.slow.ID}, failed(p.restarted), "taken over")
}

// A restart being set up, what it took over written and its workflows not yet,
// does not end with the workflow it took over.
func TestRestartWithoutWorkflowsYet(t *testing.T) {
	p := newSharedPipelines(t)
	early := &model.Pipeline{RepoID: p.repo.ID, Status: model.StatusPending, PartialRestart: true, ReusedWorkflows: p.restarted.ReusedWorkflows}
	require.NoError(t, p.store.CreatePipeline(early))
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
	p.end(t, e, p.original, p.slow, model.StatusSuccess, 20)
	assert.Equal(t, model.StatusPending, p.get(t, early).Status)
}

// What it took over is told as it ends, while its own workflows run, and once
// it was canceled.
func TestRestartTellsTakenOver(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		p := newSharedPipelines(t)
		if canceled {
			c := p.get(t, p.restarted)
			c.Status, c.CancelInfo = model.StatusKilled, &model.CancelInfo{}
			_, err := p.store.PipelineCancel(c)
			require.NoError(t, err)
		}
		status := p.get(t, p.restarted).Status
		events := &recordedEvents{}
		p.end(t, WorkflowEnd{Store: p.store, Publisher: events}, p.original, p.slow, model.StatusFailure, 20)
		got := p.get(t, p.restarted)
		assert.Equal(t, status, got.Status)
		assert.Equal(t, model.StatusFailure, got.ReusedWorkflows[0].State)
		require.Len(t, events.pipelines, 2)
		assert.Equal(t, p.restarted.ID, events.pipelines[1].ID)
	}
}

// A workflow taken over pending that the cancel of its pipeline skips ends the
// restart, not passed.
func TestCancelEndsTaker(t *testing.T) {
	p := newSharedPipelines(t)
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
	p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10)
	pending := *p.slow
	pending.State = model.StatusPending
	require.NoError(t, p.store.WorkflowUpdate(&pending))
	original := p.get(t, p.original)
	original.CancelInfo = &model.CancelInfo{}
	original.Status = model.StatusKilled
	_, err := p.store.PipelineCancel(original)
	require.NoError(t, err)
	_, _, err = UpdateWorkflowToStatusSkipped(p.store, pending)
	require.NoError(t, err)
	e.endTakers(t.Context(), zerolog.Nop(), p.repo, original)
	got := p.get(t, p.restarted)
	assert.True(t, got.Status.IsDone())
	assert.NotEqual(t, model.StatusSuccess, got.Status)
	assert.Equal(t, model.StatusCanceled, got.ReusedWorkflows[0].State)
}

// The cancel of previous pipelines spares the ones a restart is made from.
func TestRestartedFrom(t *testing.T) {
	active := []*model.Pipeline{{Number: 12}, {Number: 13, PartialRestart: true, Parent: 12}, {Number: 9}}
	assert.Equal(t, map[int64]struct{}{12: {}, 13: {}}, restartedFrom(&model.Pipeline{Number: 14, PartialRestart: true, Parent: 13}, active))
	assert.Empty(t, restartedFrom(&model.Pipeline{Number: 14, Parent: 13}, active), "a full restart")
}

// Of two restarts of a pipeline at once, the second is refused.
func TestRestartInProgress(t *testing.T) {
	p := inProgress{ids: make(map[int64]struct{})}
	assert.True(t, p.start(1))
	assert.False(t, p.start(1))
	assert.True(t, p.start(2))
	p.done(1)
	assert.True(t, p.start(1))
}

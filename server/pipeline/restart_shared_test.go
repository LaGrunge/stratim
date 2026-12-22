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
	"path/filepath"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func newSharedPipelines(t *testing.T, reused ...*model.ReusedWorkflow) *sharedPipelines {
	t.Helper()
	s, err := datastore.NewEngine(&store.Opts{Driver: "sqlite3", Config: filepath.Join(t.TempDir(), "test.sqlite") + "?_busy_timeout=5000", XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.Migrate(t.Context(), true))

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
			first := func() { p.end(t, e, p.restarted, p.rerun, tt.rerun, 10) }
			last := func() { p.end(t, e, p.original, p.slow, tt.slow, 20) }
			if tt.slowFirst {
				first, last = last, first
			}
			first()
			assert.Equal(t, model.StatusRunning, p.get(t, p.restarted).Status)
			// the sweep of pipelines left unended does not end it early
			require.NoError(t, e.EndPipeline(t.Context(), zerolog.Nop(), p.repo, p.get(t, p.restarted)))
			assert.Equal(t, model.StatusRunning, p.get(t, p.restarted).Status)
			last()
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

// One that awaits its rerun was skipped in its own pipeline: the restart does
// not pass without it.
func TestRestartWithAwaitingFails(t *testing.T) {
	p := newSharedPipelines(t, &model.ReusedWorkflow{Name: "after", State: model.StatusSkipped, AwaitsRerun: true})
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
	p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10)
	p.end(t, e, p.original, p.slow, model.StatusSuccess, 20)
	assert.Equal(t, model.StatusFailure, p.get(t, p.restarted).Status)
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

// A workflow restarted elsewhere blocks another restart while that pipeline
// runs, not once it ended.
func TestRestartedBy(t *testing.T) {
	p := newSharedPipelines(t)
	workflows := []ranWorkflow{{ID: 1}, {ID: 2, SupersededBy: p.restarted.Number}}
	by, err := restartedBy(p.store, p.repo, workflows)
	require.NoError(t, err)
	assert.Equal(t, p.restarted.Number, by)

	ended := p.get(t, p.restarted)
	ended.Status = model.StatusFailure
	_, err = p.store.PipelineFinish(ended)
	require.NoError(t, err)
	by, err = restartedBy(p.store, p.repo, append(workflows, ranWorkflow{ID: 3, SupersededBy: 999}))
	require.NoError(t, err)
	assert.Zero(t, by, "ended, and one deleted")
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

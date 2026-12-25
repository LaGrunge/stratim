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
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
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

	p := &sharedPipelines{store: s, repo: &model.Repo{UserID: 1, IsActive: true, FullName: "o/r", Owner: "o", Name: "r"}}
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
	flaky := &model.Workflow{Name: "flaky", State: model.StatusFailure, Finished: 5}
	create(p.original, flaky, p.slow)
	p.restarted = &model.Pipeline{PartialRestart: true, Parent: p.original.Number, ReusedWorkflows: append(reused, &model.ReusedWorkflow{
		Name: "slow", PipelineNumber: p.original.Number, WorkflowID: p.slow.ID, State: model.StatusRunning,
	})}
	p.rerun = &model.Workflow{Name: "flaky", State: model.StatusRunning}
	create(p.restarted, p.rerun)
	restartedBy(t, s, p.restarted.Number, flaky)
}

// restartedBy has the workflows, restarted by none, restarted by the pipeline with the
// number.
func restartedBy(t *testing.T, s store.Store, number int64, workflows ...*model.Workflow) {
	t.Helper()
	by := make(map[int64]int64, len(workflows))
	for _, w := range workflows {
		by[w.ID] = number
	}
	require.NoError(t, s.WorkflowsSupersedeUndo(by, 0))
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
	// next is a restart of flaky, made out of the restart before
	next := func(p *sharedPipelines, parent *model.Pipeline, was *model.Workflow, state model.StatusValue) (*model.Pipeline, *model.Workflow) {
		t.Helper()
		pl := &model.Pipeline{Status: state, RepoID: p.repo.ID, PartialRestart: true, Parent: parent.Number}
		require.NoError(t, p.store.CreatePipeline(pl))
		run := &model.Workflow{Name: "flaky", State: state, PipelineID: pl.ID, PID: 1}
		require.NoError(t, p.store.WorkflowsCreate([]*model.Workflow{run}))
		restartedBy(t, p.store, pl.Number, was)
		return pl, run
	}

	for _, tt := range []struct {
		name     string
		status   model.StatusValue
		canceled *model.CancelInfo
		restart  bool // of the restart, else of the pipeline
	}{
		{"not started", model.StatusPending, nil, true},
		{"running", model.StatusRunning, nil, true},
		{"failed", model.StatusFailure, nil, true},
		{"failed with an error", model.StatusError, nil, true},
		{"a workflow of it was killed", model.StatusKilled, nil, true},
		{"canceled", model.StatusKilled, &model.CancelInfo{CanceledByUser: "ann"}, false},
		{"a newer push came", model.StatusKilled, &model.CancelInfo{SupersededBy: 9}, false},
		{"a step of it canceled it", model.StatusKilled, &model.CancelInfo{CanceledByStep: "lint"}, true},
		{"canceled before it started", model.StatusCanceled, &model.CancelInfo{}, false},
		{"passed", model.StatusSuccess, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newSharedPipelines(t)
			restarted := p.get(t, p.restarted)
			restarted.Status, restarted.CancelInfo = tt.status, tt.canceled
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
		newest, _ := next(p, p.restarted, p.rerun, model.StatusRunning)
		assert.Equal(t, newest.ID, find(p, p.original).pipeline.ID)
		assert.Equal(t, newest.ID, find(p, p.restarted).pipeline.ID)

		// canceled: the one before it
		newest.Status, newest.CancelInfo = model.StatusKilled, &model.CancelInfo{}
		require.NoError(t, p.store.UpdatePipeline(newest))
		assert.Equal(t, p.restarted.ID, find(p, p.original).pipeline.ID)
	})

	t.Run("never set up", func(t *testing.T) {
		p := newSharedPipelines(t)
		broken := &model.Pipeline{
			Status: model.StatusError, RepoID: p.repo.ID, PartialRestart: true, Parent: p.restarted.Number,
			Errors: []*pipeline_errors.PipelineError{{Message: "the config does not parse"}},
		}
		require.NoError(t, p.store.CreatePipeline(broken))
		assert.Equal(t, p.restarted.ID, find(p, p.original).pipeline.ID)
	})

	t.Run("those between deleted", func(t *testing.T) {
		p := newSharedPipelines(t)
		third, run := next(p, p.restarted, p.rerun, model.StatusFailure)
		newest, _ := next(p, third, run, model.StatusRunning)
		require.NoError(t, p.store.DeletePipeline(third))
		assert.Equal(t, newest.ID, find(p, p.original).pipeline.ID, "the one before the deleted tells of it")

		// with nothing left that tells, it is not taken, nor run beside it
		require.NoError(t, p.store.DeletePipeline(p.get(t, p.restarted)))
		source := find(p, p.original)
		assert.Equal(t, p.original.ID, source.pipeline.ID)
		require.NotNil(t, source.unplaced)
		assert.Equal(t, newest.ID, source.unplaced.ID)
		claimed, release, err := claimRestartSource(p.store, p.repo, p.get(t, p.original))
		require.NoError(t, err)
		release()
		err = claimed.refusal(p.original)
		require.ErrorIs(t, err, &ErrConflict{})
		require.ErrorContains(t, err, "may be a restart of this one")
		newest.Status = model.StatusFailure
		require.NoError(t, p.store.UpdatePipeline(newest))
		assert.Nil(t, find(p, p.original).unplaced, "it ended")
	})

	// two pipelines of one commit and event, both restarted, the restart of the
	// second deleted and its own restart left
	for name, differ := range map[string]func(a, b *model.Pipeline){
		"another deployment": func(a, b *model.Pipeline) {
			a.Event, a.DeployTo = model.EventDeploy, "staging"
			b.Event, b.DeployTo = model.EventDeploy, "production"
		},
		"another manual run": func(a, b *model.Pipeline) {
			a.Event, a.AdditionalVariables = model.EventManual, map[string]string{"SUITE": "short"}
			b.Event, b.AdditionalVariables = model.EventManual, map[string]string{"SUITE": "long"}
		},
	} {
		for _, restarted := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, restarted %t", name, restarted), func(t *testing.T) {
				p := newSharedPipelines(t)
				first, other := p.get(t, p.original), &model.Pipeline{Status: model.StatusFailure, RepoID: p.repo.ID}
				differ(first, other)
				require.NoError(t, p.store.UpdatePipeline(first))
				of := p.get(t, p.restarted)
				of.Event, of.DeployTo, of.AdditionalVariables = first.Event, first.DeployTo, first.AdditionalVariables
				require.NoError(t, p.store.UpdatePipeline(of))
				if !restarted {
					require.NoError(t, p.store.WorkflowsSupersedeUndo(map[int64]int64{flaky(p).ID: 0}, of.Number))
					require.NoError(t, p.store.DeletePipeline(of))
				}
				require.NoError(t, p.store.CreatePipeline(other))
				run := &model.Workflow{Name: "flaky", State: model.StatusFailure, PipelineID: other.ID, PID: 1}
				require.NoError(t, p.store.WorkflowsCreate([]*model.Workflow{run}))
				gone, run := next(p, other, run, model.StatusFailure)
				left, _ := next(p, gone, run, model.StatusRunning)
				for _, pl := range []*model.Pipeline{gone, left} {
					pl.Event, pl.DeployTo, pl.AdditionalVariables = other.Event, other.DeployTo, other.AdditionalVariables
					require.NoError(t, p.store.UpdatePipeline(pl))
				}
				require.NoError(t, p.store.DeletePipeline(gone))

				source := find(p, first)
				if restarted {
					assert.Equal(t, of.ID, source.pipeline.ID)
				} else {
					assert.Equal(t, first.ID, source.pipeline.ID)
				}
				assert.Nil(t, source.unplaced)
			})
		}
	}

	t.Run("not of another run of the commit", func(t *testing.T) {
		p := newSharedPipelines(t)
		whole := &model.Pipeline{Status: model.StatusFailure, RepoID: p.repo.ID, Parent: p.original.Number}
		require.NoError(t, p.store.CreatePipeline(whole))
		run := &model.Workflow{Name: "flaky", State: model.StatusFailure, PipelineID: whole.ID, PID: 1}
		require.NoError(t, p.store.WorkflowsCreate([]*model.Workflow{run}))
		other, _ := next(p, whole, run, model.StatusRunning)
		assert.Equal(t, p.restarted.ID, find(p, p.original).pipeline.ID)
		assert.Equal(t, other.ID, find(p, whole).pipeline.ID)
	})
}

// The source of a pipeline of many workflows restarted three times is found at
// once.
func TestFindRestartSourceOfMany(t *testing.T) {
	const workflows = 400
	s := newMigratedStore(t)
	repo := &model.Repo{UserID: 1, IsActive: true, FullName: "o/r", Owner: "o", Name: "r"}
	require.NoError(t, s.CreateRepo(repo))
	var first, last *model.Pipeline
	var failed []*model.Workflow
	for range 4 {
		p := &model.Pipeline{RepoID: repo.ID, Status: model.StatusKilled}
		if last != nil {
			p.PartialRestart, p.Parent = true, last.Number
			p.CancelInfo = &model.CancelInfo{}
		}
		require.NoError(t, s.CreatePipeline(p))
		rows := make([]*model.Workflow, workflows)
		for i := range rows {
			rows[i] = &model.Workflow{PipelineID: p.ID, PID: i + 1, Name: "w", Environ: map[string]string{"N": strconv.Itoa(i)}, State: model.StatusKilled}
		}
		require.NoError(t, s.WorkflowsCreate(rows))
		restartedBy(t, s, p.Number, failed...)
		first, last, failed = cmp.Or(first, p), p, rows
	}
	best := time.Hour
	for range 5 {
		start := time.Now()
		source, err := findRestartSource(s, repo, first)
		best = min(best, time.Since(start))
		require.NoError(t, err)
		require.Len(t, source.laterRuns, workflows)
		require.Len(t, source.laterRuns[source.workflows[0].key()], 3)
	}
	t.Logf("found in %s", best)
	assert.Less(t, best, time.Second)
}

// A restart is claimed with the pipeline it is made out of, whichever of the
// two is asked for, and both are let go.
func TestClaimRestartSource(t *testing.T) {
	p := newSharedPipelines(t)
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

// A restart asked again is told from one of something else that failed.
func TestRestartRequestOf(t *testing.T) {
	p := newSharedPipelines(t)
	end := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
	of := func(of *model.Pipeline) *RestartRequest {
		t.Helper()
		r, err := RestartRequestOf(p.store, p.repo, p.get(t, of))
		require.NoError(t, err)
		return r
	}
	keys := make(map[string]bool)
	isNew := func(r *RestartRequest) {
		t.Helper()
		assert.Nil(t, r.Made)
		assert.False(t, keys[r.Key])
		keys[r.Key] = true
	}

	require.Equal(t, p.restarted.ID, of(p.original).Made.ID, "flaky runs there")
	assert.Nil(t, of(p.restarted).Made)
	p.end(t, end, p.original, p.slow, model.StatusFailure, 20)
	isNew(of(p.original))
	assert.Equal(t, of(p.original), of(p.original), "asked again")
	p.end(t, end, p.restarted, p.rerun, model.StatusFailure, 30)
	isNew(of(p.original)) // flaky failed again

	canceled := p.get(t, p.restarted)
	canceled.Status, canceled.CancelInfo = model.StatusKilled, &model.CancelInfo{}
	require.NoError(t, p.store.UpdatePipeline(canceled))
	isNew(of(p.original)) // nothing runs flaky any more
}

// A restart that ended red only by a workflow that awaits its rerun is not the
// answer to another one: that one is allowed, and runs it.
func TestRestartRequestOfAwaiting(t *testing.T) {
	for _, state := range []model.StatusValue{model.StatusSkipped, model.StatusSuccess} {
		p := newSharedPipelines(t, &model.ReusedWorkflow{Name: "after", State: state, AwaitsRerun: true})
		end := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}}
		of := func() *RestartRequest {
			r, err := RestartRequestOf(p.store, p.repo, p.get(t, p.original))
			require.NoError(t, err)
			return r
		}
		runs := of()
		require.NotNil(t, runs.Made)
		assert.Equal(t, p.restarted.ID, runs.Made.ID, "it runs on")
		p.end(t, end, p.restarted, p.rerun, model.StatusSuccess, 10)
		p.end(t, end, p.original, p.slow, model.StatusSuccess, 20)
		require.Equal(t, model.StatusFailure, p.get(t, p.restarted).Status)

		source, err := findRestartSource(p.store, p.repo, p.get(t, p.original))
		require.NoError(t, err)
		assert.True(t, source.canRestart(source.counted()))
		ended := of()
		assert.Nil(t, ended.Made, state)
		assert.NotEqual(t, runs.Key, ended.Key)
	}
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

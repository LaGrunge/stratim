// Copyright 2022 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
	"xorm.io/xorm/contexts"
	"xorm.io/xorm/schemas"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestPipelines(t *testing.T) {
	repo := &model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/test",
		Owner:    "bradrydzewski",
		Name:     "test",
	}

	store, closer := newTestStore(t, new(model.Repo), new(model.Step), new(model.Pipeline))
	defer closer()

	assert.NoError(t, store.CreateRepo(repo))

	// Fail when the repo is not existing
	pipeline := model.Pipeline{
		RepoID: 100,
		Status: model.StatusSuccess,
	}
	err := store.CreatePipeline(&pipeline)
	assert.Error(t, err)

	count, err := store.GetPipelineCount()
	assert.NoError(t, err)
	assert.Zero(t, count)

	// add pipeline
	pipeline = model.Pipeline{
		RepoID: repo.ID,
		Status: model.StatusSuccess,
		Commit: "85f8c029b902ed9400bc600bac301a0aadb144ac",
		Event:  model.EventPush,
		Branch: "some-branch",
	}
	err = store.CreatePipeline(&pipeline)
	assert.NoError(t, err)
	assert.NotZero(t, pipeline.ID)
	assert.EqualValues(t, 1, pipeline.Number)
	assert.Equal(t, "85f8c029b902ed9400bc600bac301a0aadb144ac", pipeline.Commit)

	count, err = store.GetPipelineCount()
	assert.NoError(t, err)
	assert.NotZero(t, count)

	GetPipeline, err := store.GetPipeline(pipeline.ID)
	assert.NoError(t, err)
	assert.Equal(t, pipeline.ID, GetPipeline.ID)
	assert.Equal(t, pipeline.RepoID, GetPipeline.RepoID)
	assert.Equal(t, pipeline.Status, GetPipeline.Status)

	// update pipeline
	pipeline.Status = model.StatusRunning
	require.NoError(t, store.UpdatePipeline(&pipeline))
	GetPipeline, err1 := store.GetPipeline(pipeline.ID)
	require.NoError(t, err1)
	assert.Equal(t, pipeline.ID, GetPipeline.ID)
	assert.Equal(t, pipeline.RepoID, GetPipeline.RepoID)
	assert.Equal(t, pipeline.Status, GetPipeline.Status)
	assert.Equal(t, pipeline.Number, GetPipeline.Number)

	pipeline2 := &model.Pipeline{
		RepoID: repo.ID,
		Status: model.StatusPending,
		Event:  model.EventPush,
		Branch: "main",
	}
	require.NoError(t, store.CreatePipeline(pipeline2, []*model.Step{}...))
	GetPipeline, err3 := store.GetPipelineNumber(&model.Repo{ID: 1}, pipeline2.Number)
	require.NoError(t, err3)
	assert.Equal(t, pipeline2.ID, GetPipeline.ID)
	assert.Equal(t, pipeline2.RepoID, GetPipeline.RepoID)
	assert.Equal(t, pipeline2.Number, GetPipeline.Number)

	GetPipeline, err4 := store.GetPipelineLastByBranch(&model.Repo{ID: repo.ID}, pipeline2.Branch)
	require.NoError(t, err4)
	assert.Equal(t, pipeline2.ID, GetPipeline.ID)
	assert.Equal(t, pipeline2.RepoID, GetPipeline.RepoID)
	assert.Equal(t, pipeline2.Number, GetPipeline.Number)
	assert.Equal(t, pipeline2.Status, GetPipeline.Status)

	pipeline3 := &model.Pipeline{
		RepoID:   repo.ID,
		Status:   model.StatusRunning,
		Branch:   "main",
		Event:    model.EventPull,
		Commit:   "85f8c029b902ed9400bc600bac301a0aadb144aa",
		ForgeURL: "example.com/id3",
	}
	require.NoError(t, store.CreatePipeline(pipeline3))

	GetPipeline, err5 := store.GetPipelineLastBefore(&model.Repo{ID: 1}, pipeline3.Branch, pipeline3.Number)
	require.NoError(t, err5)
	assert.EqualValues(t, pipeline2, GetPipeline)
}

func TestPipelineNumbersByID(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()
	repo := &model.Repo{UserID: 1, FullName: "acme/engine", Owner: "acme", Name: "engine"}
	assert.NoError(t, store.CreateRepo(repo))
	first, second := &model.Pipeline{RepoID: repo.ID}, &model.Pipeline{RepoID: repo.ID}
	assert.NoError(t, store.CreatePipeline(first))
	assert.NoError(t, store.CreatePipeline(second))

	numbers, err := store.PipelineNumbers(first.ID, second.ID, second.ID+100)
	assert.NoError(t, err)
	assert.Equal(t, map[int64]int64{first.ID: first.Number, second.ID: second.Number}, numbers)
	numbers, err = store.PipelineNumbers()
	assert.NoError(t, err)
	assert.Empty(t, numbers)
}

func TestPipelineListFilter(t *testing.T) {
	repo := &model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/test",
		Owner:    "bradrydzewski",
		Name:     "test",
	}

	store, closer := newTestStore(t, new(model.Repo), new(model.Step), new(model.Pipeline))
	defer closer()

	assert.NoError(t, store.CreateRepo(repo))

	pipeline1 := &model.Pipeline{
		RepoID: repo.ID,
		Status: model.StatusFailure,
		Event:  model.EventCron,
		Ref:    "refs/heads/some-branch",
		Branch: "some-branch",
	}
	pipeline2 := &model.Pipeline{
		RepoID: repo.ID,
		Status: model.StatusSuccess,
		Event:  model.EventPull,
		Ref:    "refs/pull/32",
		Branch: "main",
	}
	err := store.CreatePipeline(pipeline1, []*model.Step{}...)
	assert.NoError(t, err)
	time.Sleep(1 * time.Second)
	before := time.Now().Unix()
	err = store.CreatePipeline(pipeline2, []*model.Step{}...)
	assert.NoError(t, err)

	pipelines, err := store.GetPipelineList(&model.Repo{ID: 1}, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 50}}, nil)
	assert.NoError(t, err)
	assert.Len(t, pipelines, 2)
	assert.Equal(t, pipeline2.ID, pipelines[0].ID)
	assert.Equal(t, pipeline2.RepoID, pipelines[0].RepoID)
	assert.Equal(t, pipeline2.Status, pipelines[0].Status)

	pipelines, err = store.GetPipelineList(&model.Repo{ID: 1}, nil, &model.PipelineFilter{
		Branch: "main",
	})
	assert.NoError(t, err)
	assert.Len(t, pipelines, 1)
	assert.Equal(t, pipeline2.ID, pipelines[0].ID)

	pipelines, err = store.GetPipelineList(&model.Repo{ID: 1}, nil, &model.PipelineFilter{
		Events: []model.WebhookEvent{model.EventCron},
	})
	assert.NoError(t, err)
	assert.Len(t, pipelines, 1)
	assert.Equal(t, pipeline1.ID, pipelines[0].ID)

	pipelines, err = store.GetPipelineList(&model.Repo{ID: 1}, nil, &model.PipelineFilter{
		Events:      []model.WebhookEvent{model.EventCron, model.EventPull},
		RefContains: "32",
	})
	assert.NoError(t, err)
	assert.Len(t, pipelines, 1)
	assert.Equal(t, pipeline2.ID, pipelines[0].ID)

	pipelines, err3 := store.GetPipelineList(&model.Repo{ID: 1}, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 50}}, &model.PipelineFilter{Before: before})
	assert.NoError(t, err3)
	assert.Len(t, pipelines, 1)
	assert.Equal(t, pipeline1.ID, pipelines[0].ID)
	assert.Equal(t, pipeline1.RepoID, pipelines[0].RepoID)

	pipelines, err = store.GetPipelineList(&model.Repo{ID: 1}, nil, &model.PipelineFilter{
		Status: model.StatusSuccess,
	})
	assert.NoError(t, err)
	assert.Len(t, pipelines, 1)
	assert.Equal(t, pipeline2.ID, pipelines[0].ID)
	assert.Equal(t, model.StatusSuccess, pipelines[0].Status)
}

// A timeout is a failure: status=failure lists the timed out pipelines too,
// status=timeout only those.
func TestPipelineListFilterTimeout(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Step), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "o/r", Owner: "o", Name: "r"}
	require.NoError(t, store.CreateRepo(repo))
	failed := &model.Pipeline{RepoID: repo.ID, Status: model.StatusFailure}
	timedOut := &model.Pipeline{RepoID: repo.ID, Status: model.StatusTimeout}
	succeeded := &model.Pipeline{RepoID: repo.ID, Status: model.StatusSuccess}
	for _, p := range []*model.Pipeline{failed, timedOut, succeeded} {
		require.NoError(t, store.CreatePipeline(p))
	}

	pipelines, err := store.GetPipelineList(repo, nil, &model.PipelineFilter{Status: model.StatusFailure})
	require.NoError(t, err)
	ids := make([]int64, 0, len(pipelines))
	for _, p := range pipelines {
		ids = append(ids, p.ID)
	}
	assert.ElementsMatch(t, []int64{failed.ID, timedOut.ID}, ids)

	pipelines, err = store.GetPipelineList(repo, nil, &model.PipelineFilter{Status: model.StatusTimeout})
	require.NoError(t, err)
	require.Len(t, pipelines, 1)
	assert.Equal(t, timedOut.ID, pipelines[0].ID)

	require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Status: model.StatusSuccess, PartialRestart: true}))
	pipelines, err = store.GetPipelineList(repo, nil, &model.PipelineFilter{Status: model.StatusSuccess, Whole: true})
	require.NoError(t, err)
	require.Len(t, pipelines, 1, "not the restart of failed workflows")
	assert.Equal(t, succeeded.ID, pipelines[0].ID)
}

func TestPipelineIncrement(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Repo))
	defer closer()

	assert.NoError(t, store.CreateRepo(&model.Repo{ID: 1, Owner: "1", Name: "1", FullName: "1/1", ForgeRemoteID: "1"}))
	assert.NoError(t, store.CreateRepo(&model.Repo{ID: 2, Owner: "2", Name: "2", FullName: "2/2", ForgeRemoteID: "2"}))

	pipelineA := &model.Pipeline{RepoID: 1}
	require.NoError(t, store.CreatePipeline(pipelineA))
	assert.EqualValues(t, 1, pipelineA.Number)

	pipelineB := &model.Pipeline{RepoID: 1}
	assert.NoError(t, store.CreatePipeline(pipelineB))
	assert.EqualValues(t, 2, pipelineB.Number)

	pipelineC := &model.Pipeline{RepoID: 2}
	assert.NoError(t, store.CreatePipeline(pipelineC))
	assert.EqualValues(t, 1, pipelineC.Number)
}

// Duplicates must surface as ErrInsertDuplicateDetected so the retry sees them as retryable (#6067).
func TestCreatePipelineDuplicateIsRetryable(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Step), new(model.Pipeline))
	defer closer()

	require.NoError(t, store.CreateRepo(&model.Repo{ID: 1, Owner: "1", Name: "1", FullName: "1/1", ForgeRemoteID: "1"}))

	// Duplicate step: UNIQUE(pipeline_id, pid).
	err := store.CreatePipeline(
		&model.Pipeline{RepoID: 1},
		&model.Step{PID: 1, Name: "clone"},
		&model.Step{PID: 1, Name: "dup"},
	)
	assert.ErrorIs(t, err, types.ErrInsertDuplicateDetected)

	// Every attempt rolled back.
	count, err := store.GetPipelineCount()
	assert.NoError(t, err)
	assert.Zero(t, count)

	// Same for the pipeline insert. Forced through the PK: the number is MAX+1, it can't collide on demand.
	existing := &model.Pipeline{RepoID: 1}
	require.NoError(t, store.CreatePipeline(existing))
	assert.ErrorIs(t, store.CreatePipeline(&model.Pipeline{ID: existing.ID, RepoID: 1}), types.ErrInsertDuplicateDetected)
}

func TestDeletePipeline(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Repo), new(model.Workflow),
		new(model.Step), new(model.LogEntry), new(model.PipelineConfig), new(model.Config), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	defer closer()

	err := wrapInsert(store.engine.Insert(
		&model.Pipeline{
			ID:     2,
			Number: 2,
			RepoID: 7,
		},
		&model.Pipeline{
			ID:     5,
			Number: 3,
			RepoID: 7,
		},
		&model.Pipeline{
			ID:     8,
			Number: 4,
			RepoID: 7,
		},
		&model.Config{
			ID:     23,
			Hash:   "1234",
			Name:   "test",
			RepoID: 7,
		},
		&model.Config{
			ID:     25,
			Hash:   "6789",
			Name:   "test",
			RepoID: 7,
		},
		&model.PipelineConfig{
			PipelineID: 2,
			ConfigID:   23,
		},
		&model.PipelineConfig{
			PipelineID: 5,
			ConfigID:   23,
		},
		&model.PipelineConfig{
			PipelineID: 8,
			ConfigID:   25,
		},
	))
	assert.NoError(t, err)

	// delete non existing pipeline
	assert.ErrorIs(t, store.DeletePipeline(&model.Pipeline{ID: 1}), types.ErrRecordNotExist)

	// delete pipeline with shares config
	assert.NoError(t, store.DeletePipeline(&model.Pipeline{ID: 2}))
	count, err := store.engine.Count(new(model.Config))
	assert.NoError(t, err)
	assert.EqualValues(t, 2, count)

	// delete pipeline with unique config
	assert.NoError(t, store.DeletePipeline(&model.Pipeline{ID: 8}))
	count, err = store.engine.Count(new(model.Config))
	assert.NoError(t, err)
	assert.EqualValues(t, 1, count)
}

// TestGetRepoLatestPipelinesUsesNumber checks a repo's latest pipeline is
// picked by number rather than by id, in the case where the two sequences
// disagree: the newest pipeline of each repo is given the lowest id. TiDB can
// produce that state, as it allocates auto-increment values from per-node
// caches instead of in insertion order.
func TestGetRepoLatestPipelinesUsesNumber(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()

	assert.NoError(t, wrapInsert(store.engine.Insert([]*model.Pipeline{
		{ID: 900, RepoID: 1, Number: 1, Status: model.StatusFailure},
		{ID: 100, RepoID: 1, Number: 2, Status: model.StatusRunning},
		{ID: 800, RepoID: 2, Number: 1, Status: model.StatusFailure},
		{ID: 200, RepoID: 2, Number: 2, Status: model.StatusKilled},
	})))

	pipelines, err := store.GetRepoLatestPipelines([]int64{1, 2})
	assert.NoError(t, err)
	assert.Len(t, pipelines, 2)

	latest := make(map[int64]*model.Pipeline, len(pipelines))
	for _, pipeline := range pipelines {
		latest[pipeline.RepoID] = pipeline
	}

	assert.EqualValues(t, 2, latest[1].Number)
	assert.EqualValues(t, model.StatusRunning, latest[1].Status)
	assert.EqualValues(t, 2, latest[2].Number)
	assert.EqualValues(t, model.StatusKilled, latest[2].Status)
}

// TestGetPipelineLastBeforeUsesNumber checks the preceding pipeline is found
// by number, in the case where the two sequences disagree: the pipelines are
// created in number order while their ids run the other way. TiDB can produce
// that state, as it allocates auto-increment values from per-node caches
// instead of in insertion order.
func TestGetPipelineLastBeforeUsesNumber(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{ID: 1, Owner: "bradrydzewski", Name: "test", FullName: "bradrydzewski/test"}

	assert.NoError(t, wrapInsert(store.engine.Insert([]*model.Pipeline{
		{ID: 900, RepoID: repo.ID, Number: 1, Branch: "main", Status: model.StatusSuccess},
		{ID: 800, RepoID: repo.ID, Number: 2, Branch: "main", Status: model.StatusFailure},
		{ID: 700, RepoID: repo.ID, Number: 3, Branch: "main", Status: model.StatusRunning},
	})))

	previous, err := store.GetPipelineLastBefore(repo, "main", 3)
	assert.NoError(t, err)
	assert.EqualValues(t, 2, previous.Number)
	assert.EqualValues(t, model.StatusFailure, previous.Status)
}

func TestDeployTargets(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()
	for i, p := range []*model.Pipeline{
		{Event: model.EventDeploy, DeployTo: "staging"},
		{Event: model.EventDeploy, DeployTo: "production"},
		{Event: model.EventDeploy},
		{Event: model.EventPush, DeployTo: "not one"},
		{Event: model.EventDeploy, DeployTo: "another repo", RepoID: 2},
		{Event: model.EventDeploy, DeployTo: "old"},
		{Event: model.EventDeploy, DeployTo: "staging"},
	} {
		p.RepoID, p.Number = max(p.RepoID, 1), int64(i+1)
		require.NoError(t, wrapInsert(store.engine.Insert(p)))
	}
	for _, tt := range []struct {
		repo  int64
		limit int
		want  []string
	}{
		{1, 5, []string{"staging", "old", "production"}},
		{1, 2, []string{"staging", "old"}},
		{2, 5, []string{"another repo"}},
		{3, 5, nil},
	} {
		targets, err := store.DeployTargets(tt.repo, tt.limit)
		require.NoError(t, err)
		assert.Equal(t, tt.want, targets)
	}
}

// TestPipelineCheckoutBaseline: the last pipeline before of the same pull
// request, cron, or branch and event, that checked out other repositories.
func TestPipelineCheckoutBaseline(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	co := func(sha string) []*model.CheckoutRepo {
		return []*model.CheckoutRepo{{Name: "SERVER", Repo: "MariaDB/server", Branch: "main", SHA: sha}}
	}
	assert.NoError(t, wrapInsert(store.engine.Insert([]*model.Pipeline{
		{ID: 1, RepoID: 1, Number: 1, Event: model.EventPush, Branch: "main", Checkout: co("a")},
		{ID: 2, RepoID: 1, Number: 2, Event: model.EventPush, Branch: "main"},
		{ID: 3, RepoID: 1, Number: 3, Event: model.EventPull, Branch: "main", PullRequest: "7", Checkout: co("pr")},
		{ID: 4, RepoID: 1, Number: 4, Event: model.EventCron, Branch: "main", Cron: "nightly", Checkout: co("cron")},
		{ID: 5, RepoID: 1, Number: 5, Event: model.EventManual, Branch: "main", Checkout: co("manual")},
		{ID: 6, RepoID: 2, Number: 6, Event: model.EventPush, Branch: "main", Checkout: co("other repo")},
	})))

	for name, tc := range map[string]struct {
		p    *model.Pipeline
		want int64
	}{
		"a push: the push before with a checkout": {&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventPush, Branch: "main"}, 1},
		"a pull request: its own":                 {&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventPull, Branch: "main", PullRequest: "7"}, 3},
		"a cron: its own":                         {&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventCron, Branch: "main", Cron: "nightly"}, 4},
		"a manual run":                            {&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventManual, Branch: "main"}, 5},
		"before the number only":                  {&model.Pipeline{RepoID: 1, Number: 5, Event: model.EventManual, Branch: "main"}, 0},
		"another pull request":                    {&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventPull, Branch: "main", PullRequest: "8"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			prev, err := store.PipelineCheckoutBaseline(tc.p)
			if tc.want == 0 {
				assert.ErrorIs(t, err, types.ErrRecordNotExist)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, prev.Number)
			assert.Len(t, prev.Checkout, 1)
		})
	}

	// only the column is written
	p := &model.Pipeline{ID: 2, Checkout: co("b"), Status: model.StatusKilled}
	require.NoError(t, store.PipelineCheckoutUpdate(p))
	got, err := store.GetPipeline(2)
	require.NoError(t, err)
	assert.Equal(t, co("b"), got.Checkout)
	assert.Empty(t, got.Status)
	prev, err := store.PipelineCheckoutBaseline(&model.Pipeline{RepoID: 1, Number: 9, Event: model.EventPush, Branch: "main"})
	require.NoError(t, err)
	assert.EqualValues(t, 2, prev.Number)

	// a copy of the row read before the checkout was stored does not clear
	// it: the column has its own writer
	stale := &model.Pipeline{ID: 2, RepoID: 1, Number: 2, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess}
	require.NoError(t, store.UpdatePipeline(stale))
	got, err = store.GetPipeline(2)
	require.NoError(t, err)
	assert.Equal(t, co("b"), got.Checkout)
	assert.Equal(t, model.StatusSuccess, got.Status)

	// the forms of none, as stored, are skipped
	for i, none := range []string{"", "null", "[]"} {
		if none == "" && store.engine.Dialect().URI().DBType == schemas.POSTGRES {
			continue // the type json there does not hold it
		}
		id := int64(20 + i)
		require.NoError(t, wrapInsert(store.engine.Insert(&model.Pipeline{ID: id, RepoID: 1, Number: id, Event: model.EventPush, Branch: "main"})))
		_, err := store.engine.Exec("UPDATE pipelines SET checkout = ? WHERE id = ?", none, id)
		require.NoError(t, err)
	}
	prev, err = store.PipelineCheckoutBaseline(&model.Pipeline{RepoID: 1, Number: 30, Event: model.EventPush, Branch: "main"})
	require.NoError(t, err)
	assert.EqualValues(t, 2, prev.Number, "past the rows without one")

	_, err = store.PipelineCheckoutBaseline(&model.Pipeline{RepoID: 1, Number: 2 + checkoutBaselineWindow + 1, Event: model.EventPush, Branch: "main"})
	assert.ErrorIs(t, err, types.ErrRecordNotExist, "not further back than the window")
}

// pipelineLockHook releases a competing transaction after the first failed
// attempt, so retries can succeed without timing-dependent sleeps.
type pipelineLockHook struct {
	releaseOn string
	release   func() error
	released  bool
	attempts  int
	commitErr error
}

func (h *pipelineLockHook) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	if c.SQL == "BEGIN TRANSACTION" {
		h.attempts++
	}
	return c.Ctx, nil
}

func (h *pipelineLockHook) AfterProcess(c *contexts.ContextHook) error {
	if c.SQL != h.releaseOn || h.released {
		return nil
	}
	h.commitErr = c.Err
	h.released = true
	return h.release()
}

func TestCreatePipelineRetriesSQLiteLocks(t *testing.T) {
	for _, phase := range []string{"read", "commit"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			// Rollback journaling lets a reader block COMMIT after INSERT succeeds.
			dsn := "file:" + filepath.Join(t.TempDir(), "pipeline.db") + "?_busy_timeout=0&_journal_mode=DELETE"
			engine, err := xorm.NewEngine("sqlite3", dsn)
			require.NoError(t, err)
			defer engine.Close()
			require.NoError(t, engine.Sync(new(model.Repo), new(model.Pipeline), new(model.PipelineNumber)))

			s := storage{engine: engine}
			repo := &model.Repo{Name: "test", Owner: "test", FullName: "test/test"}
			require.NoError(t, s.CreateRepo(repo))

			lockDSN := dsn
			releaseOn := "COMMIT"
			if phase == "read" {
				// An exclusive transaction blocks CreatePipeline's initial reads.
				lockDSN += "&_txlock=exclusive"
				releaseOn = "ROLLBACK"
			}
			other, err := sql.Open("sqlite3", lockDSN)
			require.NoError(t, err)
			defer other.Close()
			holder, err := other.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer holder.Rollback() //nolint:errcheck
			if phase == "commit" {
				// Keep a shared read lock while CreatePipeline writes and commits.
				var count int
				require.NoError(t, holder.QueryRowContext(ctx, "SELECT COUNT(*) FROM repos").Scan(&count))
			}

			hook := &pipelineLockHook{releaseOn: releaseOn, release: holder.Rollback}
			engine.AddHook(hook)
			pipeline := &model.Pipeline{RepoID: repo.ID, Status: model.StatusPending}
			err = s.CreatePipeline(pipeline)

			require.True(t, hook.released, "the first failed attempt must release the competing lock")
			if phase == "commit" {
				require.ErrorContains(t, hook.commitErr, "database is locked", "the lock must occur at COMMIT")
			}
			require.NoError(t, err, "pipeline creation must retry after a transient %s lock", phase)
			require.Greater(t, hook.attempts, 1, "retry must start a fresh transaction")

			count, err := s.GetPipelineCount()
			require.NoError(t, err)
			require.EqualValues(t, 1, count, "retry must create exactly one pipeline")
			stored, err := s.GetPipeline(pipeline.ID)
			require.NoError(t, err)
			require.Equal(t, repo.ID, stored.RepoID)
			require.EqualValues(t, 1, stored.Number)
		})
	}
}

// TestPipelineReusedWorkflowsLarge stores the reused workflows of a large
// matrix, beyond what a TEXT column of MariaDB/MySQL holds (64 KiB).
func TestPipelineReusedWorkflowsLarge(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "owner/large", Owner: "owner", Name: "large", ForgeRemoteID: "large"}
	require.NoError(t, store.CreateRepo(repo))

	var reused []*model.ReusedWorkflow
	for i := range 600 {
		reused = append(reused, &model.ReusedWorkflow{
			Name:           "matrix",
			Environ:        map[string]string{"VARIANT": fmt.Sprintf("%04d-%s", i, strings.Repeat("x", 100))},
			AxisID:         i + 1,
			PipelineNumber: 1,
			WorkflowID:     int64(i + 1),
			State:          model.StatusSuccess,
		})
	}
	pipeline := &model.Pipeline{RepoID: repo.ID, Status: model.StatusPending, PartialRestart: true, ReusedWorkflows: reused}
	require.NoError(t, store.CreatePipeline(pipeline))

	data, err := json.Marshal(reused)
	require.NoError(t, err)
	require.Greater(t, len(data), 64*1024, "the test must exceed a TEXT column")

	stored, err := store.GetPipeline(pipeline.ID)
	require.NoError(t, err)
	assert.Equal(t, reused, stored.ReusedWorkflows)

	// a status-only update leaves the other columns alone
	stored.Status = model.StatusError
	stored.Finished = 42
	stored.ReusedWorkflows = nil
	stored.Message = "not written"
	require.NoError(t, store.UpdatePipelineStatus(stored))
	again, err := store.GetPipeline(pipeline.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, again.Status)
	assert.EqualValues(t, 42, again.Finished)
	assert.Equal(t, reused, again.ReusedWorkflows)
	assert.Empty(t, again.Message)
}

// A config of a thousand steps without `when` warns of each: the pipeline
// keeps the first of them and a warning that tells the rest, as the column
// holds them on MariaDB too.
func TestPipelineKeepsManyErrors(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()
	require.NoError(t, store.CreateRepo(&model.Repo{UserID: 1, FullName: "o/r", Owner: "o", Name: "r", ForgeRemoteID: "1"}))
	repo, err := store.GetRepoName("o/r")
	require.NoError(t, err)

	var warnings []*pipeline_errors.PipelineError
	for i := range 1000 {
		warnings = append(warnings, &pipeline_errors.PipelineError{
			Type: pipeline_errors.PipelineErrorTypeBadHabit, IsWarning: true,
			Message: "Consider adding a `when` block with an `event` filter to this step or the entire workflow",
			Data:    &pipeline_errors.BadHabitErrorData{File: "w.yaml", Field: fmt.Sprintf("steps.s%04d", i)},
		})
	}
	// created with them
	p := &model.Pipeline{RepoID: repo.ID, Status: model.StatusError, Errors: warnings}
	require.NoError(t, store.CreatePipeline(p))
	got, err := store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Len(t, got.Errors, pipeline_errors.MaxKept)

	// updated with them
	got.Errors = warnings
	require.NoError(t, store.UpdatePipeline(got))
	got, err = store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Len(t, got.Errors, pipeline_errors.MaxKept)
	assert.Contains(t, got.Errors[len(got.Errors)-1].Message, "more errors and warnings are not kept")

	// and with its status
	got.Errors = warnings
	got.Status = model.StatusFailure
	require.NoError(t, store.UpdatePipelineStatus(got))
	got, err = store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Len(t, got.Errors, pipeline_errors.MaxKept)
}

func TestPipelinesActive(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Repo), new(model.Step))
	defer closer()
	states := []model.StatusValue{model.StatusBlocked, model.StatusSuccess, model.StatusRunning, model.StatusPending, model.StatusDeclined}
	for repo := range int64(3) {
		for i, status := range states {
			_, err := store.engine.Insert(&model.Pipeline{RepoID: repo + 1, Number: int64(i + 1), Status: status})
			require.NoError(t, err)
		}
	}
	found, err := store.PipelinesActive(3, 1)
	require.NoError(t, err)
	var told [][2]int64
	for _, p := range found {
		told = append(told, [2]int64{p.RepoID, p.Number})
	}
	assert.Equal(t, [][2]int64{{1, 4}, {1, 3}, {1, 1}, {3, 4}, {3, 3}, {3, 1}}, told)
	found, err = store.PipelinesActive()
	require.NoError(t, err)
	assert.Empty(t, found)
}

func TestPipelinesHeldOfRepos(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.Pull))
	defer closer()
	held, err := store.ReposHeld()
	require.NoError(t, err)
	assert.Empty(t, held)

	const repos = 450 // more than are asked of at once
	numbers := make(map[int64][]int64)
	for i := range int64(repos) {
		name := fmt.Sprint("repo", i)
		repo := &model.Repo{Owner: "o", Name: name, FullName: "o/" + name, ForgeRemoteID: model.ForgeRemoteID(name)}
		require.NoError(t, store.CreateRepo(repo))
		status := model.StatusBlocked
		if i%2 == 1 {
			status = model.StatusRunning
		}
		for range 2 {
			require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Status: status}))
		}
		_, err := store.engine.Insert(&model.Pull{RepoID: repo.ID, Number: 7, State: model.PullOpen, HeadSHA: name, ForgeUpdatedAt: i + 1})
		require.NoError(t, err)
		numbers[repo.ID] = []int64{2, 7, 9}
	}
	held, err = store.ReposHeld()
	require.NoError(t, err)
	assert.Len(t, held, repos/2)
	assert.IsIncreasing(t, held)

	heads, err := store.PullHeads(numbers)
	require.NoError(t, err)
	assert.Len(t, heads, repos)
	for _, id := range held {
		repo, err := store.GetRepo(id)
		require.NoError(t, err)
		require.NotNil(t, heads[model.InRepo{RepoID: id, Number: 7}])
		assert.Equal(t, repo.Name, heads[model.InRepo{RepoID: id, Number: 7}].HeadSHA)
	}
	created, err := store.PipelinesCreated(numbers)
	require.NoError(t, err)
	assert.Len(t, created, repos)
	assert.NotZero(t, created[model.InRepo{RepoID: held[0], Number: 2}])

	heads, err = store.PullHeads(nil)
	require.NoError(t, err)
	assert.Empty(t, heads)
}

// TestPipelinesUnfinished: those of the repos asked for that are not over, by what they are
// and by what an agent still runs of them.
func TestPipelinesUnfinished(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Step), new(model.Workflow))
	defer closer()
	none, err := store.PipelinesUnfinished()
	require.NoError(t, err)
	assert.Empty(t, none)
	ids := make(map[int64][]int64)
	for repoID := int64(1); repoID <= 3; repoID++ {
		require.NoError(t, store.CreateRepo(&model.Repo{Owner: "o", Name: fmt.Sprint(repoID), FullName: fmt.Sprint("o/", repoID), ForgeRemoteID: model.ForgeRemoteID(fmt.Sprint(repoID))}))
		for _, of := range []struct {
			status, workflow model.StatusValue
			left             bool
		}{
			{model.StatusCreated, "", true},
			{model.StatusPending, model.StatusPending, true},
			{model.StatusRunning, model.StatusSuccess, true},
			{model.StatusBlocked, "", true},
			{model.StatusKilled, model.StatusRunning, true},
			{model.StatusKilled, model.StatusKilled, false},
			{model.StatusSuccess, model.StatusSuccess, false},
			{model.StatusDeclined, "", false},
		} {
			pl := &model.Pipeline{RepoID: repoID, Status: of.status}
			require.NoError(t, store.CreatePipeline(pl))
			if of.workflow != "" {
				require.NoError(t, store.WorkflowsCreate([]*model.Workflow{{PipelineID: pl.ID, PID: 1, State: of.workflow}}))
			}
			if of.left {
				ids[repoID] = append([]int64{pl.ID}, ids[repoID]...)
			}
		}
	}
	left, err := store.PipelinesUnfinished(1, 3)
	require.NoError(t, err)
	var told []int64
	for _, pl := range left {
		told = append(told, pl.ID)
	}
	assert.Equal(t, append(ids[1], ids[3]...), told)
	assert.Equal(t, []any{int64(1), int64(5), model.StatusKilled}, []any{left[0].RepoID, left[0].Number, left[0].Status})
}

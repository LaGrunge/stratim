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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestPushesBefore(t *testing.T) {
	store, repo := newPullStore(t)
	repo.Branch = "main"
	other := newPullRepo(t, store, "b", true)
	create := func(p *model.Pipeline) *model.Pipeline {
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	red := create(&model.Pipeline{
		RepoID: repo.ID, Event: model.EventPush, Branch: "main", Commit: "abc", Parent: 7, Status: model.StatusFailure, Message: "a", ChangedFiles: []string{"a.go"},
		PathScope: &model.PathScope{FilesUnknown: true},
	})
	for _, p := range []model.Pipeline{
		{RepoID: repo.ID, Event: model.EventPush, Branch: "Main"},
		{RepoID: repo.ID, Event: model.EventPush, Branch: "next"},
		{RepoID: repo.ID, Event: model.EventCron, Branch: "main"},
		{RepoID: repo.ID, Event: model.EventManual, Branch: "main"},
		{RepoID: other.ID, Event: model.EventPush, Branch: "main"},
	} {
		create(&p)
	}
	unscoped := create(&model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess, SelectedWorkflow: "web"})
	self := create(&model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", PathScope: &model.PathScope{}})
	create(&model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main"})

	before, err := store.PushesBefore(repo, self, 10)
	require.NoError(t, err)
	require.Len(t, before, 2)
	for _, p := range before {
		assert.NotZero(t, p.Created)
		p.Created = 0
	}
	assert.Equal(t, &model.Pipeline{ID: unscoped.ID, Number: unscoped.Number, Status: model.StatusSuccess, SelectedWorkflow: "web"}, before[0])
	assert.Equal(t, &model.Pipeline{ID: red.ID, Number: red.Number, Parent: 7, Commit: "abc", Status: model.StatusFailure, PathScope: &model.PathScope{FilesUnknown: true}}, before[1])
	before, err = store.PushesBefore(repo, self, 1)
	require.NoError(t, err)
	assert.Len(t, before, 1)

	changes, err := store.PushesChanges(repo.ID, unscoped.Number, red.Number, 99)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	assert.Equal(t, []string{"a.go"}, changes[0].ChangedFiles)
	assert.Equal(t, "a", changes[0].Message)
	assert.Empty(t, changes[1].ChangedFiles)
	changes, err = store.PushesChanges(repo.ID)
	require.NoError(t, err)
	assert.Empty(t, changes)

	// the scope has its own writer
	scoped := *self
	scoped.PathScope = &model.PathScope{Since: []int64{red.Number}}
	require.NoError(t, store.PipelinePathScopeUpdate(&scoped))
	self.Status = model.StatusRunning
	require.NoError(t, store.UpdatePipeline(self))
	got, err := store.GetPipeline(self.ID)
	require.NoError(t, err)
	assert.Equal(t, scoped.PathScope, got.PathScope)
	assert.Equal(t, model.StatusRunning, got.Status)
}

func TestUnrunPushes(t *testing.T) {
	store, repo := newPullStore(t)
	repo.Branch = "main"
	push := func(repoID int64, branch, commit string) *model.UnrunPush {
		p := &model.UnrunPush{RepoID: repoID, Branch: branch, Commit: commit, Before: "x", FilesUnknown: true, ChangedFiles: []string{"a.go"}, Message: "m"}
		require.NoError(t, store.UnrunPushCreate(p))
		return p
	}
	other := push(repo.ID+1, "main", "other")
	first := push(repo.ID, "main", "a")
	push(repo.ID, "Main", "b")
	second := push(repo.ID, "main", "c")

	pushes, err := store.UnrunPushes(repo)
	require.NoError(t, err)
	require.Len(t, pushes, 2)
	assert.NotZero(t, pushes[0].Created)
	pushes[0].Created = 0
	assert.Equal(t, &model.UnrunPush{ID: first.ID, RepoID: repo.ID, Branch: "main", Commit: "a", Before: "x", FilesUnknown: true}, pushes[0])
	assert.Equal(t, second.ID, pushes[1].ID)

	whole, err := store.UnrunPushesByID(second.ID, first.ID, 999)
	require.NoError(t, err)
	require.Len(t, whole, 2)
	assert.Equal(t, first.ID, whole[0].ID)
	assert.Equal(t, []string{"a.go"}, whole[0].ChangedFiles)
	assert.Equal(t, "m", whole[0].Message)
	whole, err = store.UnrunPushesByID()
	require.NoError(t, err)
	assert.Empty(t, whole)

	// the newest are kept, of each repo
	for range model.MaxUnrunPushes - 2 {
		push(repo.ID, "main", "d")
	}
	pushes, err = store.UnrunPushes(repo)
	require.NoError(t, err)
	assert.Len(t, pushes, model.MaxUnrunPushes-1, "and one of Main")
	assert.Equal(t, second.ID, pushes[0].ID)
	whole, err = store.UnrunPushesByID(other.ID)
	require.NoError(t, err)
	assert.Len(t, whole, 1)
}

// TestPushesPlan: MariaDB reads the pushes to a default branch in the order of
// their index, and their files by their numbers.
func TestPushesPlan(t *testing.T) {
	if driver, _ := testDriverConfig(); driver != "mysql" {
		t.Skip("of MariaDB")
	}
	store, repo := newPullStore(t)
	repo.Branch = "main"
	const n = 6000
	runs := make([]*model.Pipeline, 0, n)
	for i := range int64(n) {
		runs = append(runs, &model.Pipeline{RepoID: repo.ID, Number: i + 1, Event: model.EventPush, Branch: []string{"main", "other"}[i%2], Status: model.StatusFailure})
	}
	insertAll(t, store, runs, 100)
	_, err := store.engine.Query("ANALYZE TABLE pipelines")
	require.NoError(t, err)

	asked := &askedQueries{all: true}
	store.engine.AddHook(asked)
	before, err := store.PushesBefore(repo, &model.Pipeline{ID: n - 10, Number: n - 10}, model.MaxOpenPushes+1)
	require.NoError(t, err)
	require.Len(t, before, model.MaxOpenPushes+1)
	numbers := make([]int64, 0, len(before))
	for _, p := range before {
		numbers = append(numbers, p.Number)
	}
	_, err = store.PushesChanges(repo.ID, numbers...)
	require.NoError(t, err)
	queries := slices.Clone(asked.queries)
	require.Len(t, queries, 2)
	for i, key := range []string{"IDX_pipelines_pipelines_repo_event_branch", "UQE_pipelines_s"} {
		plan := explained(t, store.engine, queries[i])
		require.Len(t, plan, 1)
		assert.Equal(t, key, plan[0]["key"], "%v", plan[0])
		assert.NotContains(t, plan[0]["Extra"], "filesort")
	}
}

// TestPushesPlanPostgres: Postgres reads them by the number, not all pushes of
// the branch.
func TestPushesPlanPostgres(t *testing.T) {
	if driver, _ := testDriverConfig(); driver != "postgres" {
		t.Skip("of Postgres")
	}
	store, repo := newPullStore(t)
	repo.Branch = "main"
	const n = 6000
	runs := make([]*model.Pipeline, 0, n)
	for i := range int64(n) {
		runs = append(runs, &model.Pipeline{RepoID: repo.ID, Number: i + 1, Event: model.EventPush, Branch: []string{"main", "other"}[i%2], Status: model.StatusFailure})
	}
	insertAll(t, store, runs, 100)
	_, err := store.engine.Exec("ANALYZE pipelines")
	require.NoError(t, err)

	asked := &askedQueries{all: true}
	store.engine.AddHook(asked)
	before, err := store.PushesBefore(repo, &model.Pipeline{ID: n - 10, Number: n - 10}, model.MaxOpenPushes+1)
	require.NoError(t, err)
	require.Len(t, before, model.MaxOpenPushes+1)
	require.Len(t, asked.queries, 1)
	rows, err := store.engine.QueryString(append([]any{"EXPLAIN " + asked.queries[0].sql}, asked.queries[0].args...)...)
	require.NoError(t, err)
	plan := fmt.Sprint(rows)
	assert.Contains(t, plan, "UQE_pipelines_s")
	assert.NotContains(t, plan, "Sort")
}

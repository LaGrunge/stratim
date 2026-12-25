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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore/migration"
)

func TestCreateRepo(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()

	repo := model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/test",
		Owner:    "bradrydzewski",
		Name:     "test",
	}
	err := store.CreateRepo(&repo)
	assert.NoError(t, err)
	assert.NotZero(t, repo.ID)

	err2 := store.UpdateRepo(&repo)
	getRepo, err3 := store.GetRepo(repo.ID)

	assert.NoError(t, err2)
	assert.NoError(t, err3)
	assert.Equal(t, repo.ID, getRepo.ID)

	// test that repo has name/owner/fullname
	assert.Error(t, store.CreateRepo(&model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/",
		Owner:    "bradrydzewski",
		Name:     "",
	}))
	assert.Error(t, store.CreateRepo(&model.Repo{
		UserID:   1,
		FullName: "/test",
		Owner:    "",
		Name:     "test",
	}))
	assert.Error(t, store.CreateRepo(&model.Repo{
		UserID:   1,
		FullName: "",
		Owner:    "bradrydzewski",
		Name:     "test",
	}))

	// test unique name
	repo2 := model.Repo{
		UserID:   2,
		FullName: "bradrydzewski/test",
		Owner:    "bradrydzewski",
		Name:     "test",
	}
	err2 = store.CreateRepo(&repo2)
	assert.Error(t, err2)
}

func TestGetRepo(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()
	repo := model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/test",
		Owner:    "bradrydzewski",
		Name:     "test",
	}
	assert.NoError(t, store.CreateRepo(&repo))
	getrepo, err := store.GetRepo(repo.ID)
	assert.NoError(t, err)
	assert.Equal(t, repo.ID, getrepo.ID)
	assert.Equal(t, repo.UserID, getrepo.UserID)
	assert.Equal(t, repo.Owner, getrepo.Owner)
	assert.Equal(t, repo.Name, getrepo.Name)

	other, err := store.GetRepoName("BradRydzewski/test")
	require.NoError(t, err, "in any case")
	assert.Equal(t, repo.ID, other.ID)
}

// TestGetRepoNamePlan: on MySQL and MariaDB the lookup by full name uses the
// index on full_name instead of reading every repo.
func TestGetRepoNamePlan(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()
	if store.engine.Dialect().URI().DBType != schemas.MYSQL {
		t.Skip("the plan is checked on MySQL and MariaDB")
	}
	for i := range 50 {
		name := fmt.Sprintf("r%02d", i)
		require.NoError(t, store.CreateRepo(&model.Repo{UserID: 1, FullName: "o/" + name, Owner: "o", Name: name, ForgeRemoteID: model.ForgeRemoteID(name)}))
	}
	rows, err := store.engine.QueryString("EXPLAIN SELECT * FROM repos WHERE full_name = ?", "o/r07")
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	assert.NotEqual(t, "ALL", rows[0]["type"], "a full scan: %v", rows)
	assert.NotEmpty(t, rows[0]["key"], "no index: %v", rows)
	assert.True(t, store.fullNameIgnoresCase())
	found, err := store.GetRepoName("O/R07")
	require.NoError(t, err, "found in any case")
	assert.Equal(t, "o/r07", found.FullName)
}

// A column of full names that compares by case is compared by LOWER: a repo
// is still found in any case.
func TestGetRepoNameByCase(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()
	if store.engine.Dialect().URI().DBType != schemas.MYSQL {
		t.Skip("the collation is of MySQL and MariaDB")
	}
	_, err := store.engine.Exec("ALTER TABLE repos MODIFY full_name VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin")
	require.NoError(t, err)
	require.NoError(t, store.CreateRepo(&model.Repo{UserID: 1, FullName: "o/Mixed", Owner: "o", Name: "Mixed", ForgeRemoteID: "mixed"}))
	assert.False(t, store.fullNameIgnoresCase())
	found, err := store.GetRepoName("O/mIXED")
	require.NoError(t, err, "found in any case")
	assert.Equal(t, "o/Mixed", found.FullName)
}

func TestGetRepoName(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()
	repo := model.Repo{
		UserID:   1,
		FullName: "bradrydzewski/TEST",
		Owner:    "bradrydzewski",
		Name:     "TEST",
	}

	assert.NoError(t, store.CreateRepo(&repo))
	getrepo, err := store.GetRepoName(repo.FullName)
	assert.NoError(t, err)
	assert.Equal(t, repo.ID, getrepo.ID)
	assert.Equal(t, repo.UserID, getrepo.UserID)
	assert.Equal(t, repo.Owner, getrepo.Owner)
	assert.Equal(t, repo.Name, getrepo.Name)
}

func TestRepoFindMany(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()
	ids := make(map[string]int64)
	for _, name := range []string{"o/One", "o/two", "o/three"} {
		repo := &model.Repo{UserID: 1, FullName: name, Owner: "o", Name: name[2:], ForgeRemoteID: model.ForgeRemoteID(name)}
		require.NoError(t, store.CreateRepo(repo))
		ids[name] = repo.ID
	}
	find := func(ids []int64, names ...string) []string {
		repos, err := store.RepoFindMany(ids, names)
		require.NoError(t, err)
		found := make([]string, 0, len(repos))
		for _, repo := range repos {
			found = append(found, repo.FullName)
		}
		return found
	}
	assert.ElementsMatch(t, []string{"o/One", "o/two"}, find(nil, "O/oNE", "o/two", "o/gone"))
	assert.ElementsMatch(t, []string{"o/One", "o/three"}, find([]int64{ids["o/three"], 404}, "o/one"))
	assert.ElementsMatch(t, []string{"o/two"}, find([]int64{ids["o/two"]}))
	assert.Empty(t, find(nil))
}

func TestRepoList(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.User), new(model.Perm), new(model.Org))
	defer closer()

	user := &model.User{
		Login:       "joe",
		Email:       "foo@bar.com",
		AccessToken: "e42080dddf012c718e476da161d21ad5",
	}
	assert.NoError(t, store.CreateUser(user))

	repo1 := &model.Repo{
		Owner:         "bradrydzewski",
		Name:          "test",
		FullName:      "bradrydzewski/test",
		ForgeRemoteID: "1",
	}
	repo2 := &model.Repo{
		Owner:         "test",
		Name:          "test",
		FullName:      "test/test",
		ForgeRemoteID: "2",
	}
	repo3 := &model.Repo{
		Owner:         "octocat",
		Name:          "hello-world",
		FullName:      "octocat/hello-world",
		ForgeRemoteID: "3",
	}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))
	assert.NoError(t, store.CreateRepo(repo3))

	for _, perm := range []*model.Perm{
		{UserID: user.ID, RepoID: repo1.ID},
		{UserID: user.ID, RepoID: repo2.ID},
	} {
		assert.NoError(t, store.PermUpsert(perm))
	}

	tests := []struct {
		name     string
		filter   *model.RepoFilter
		expected []string
	}{
		{
			name:     "no filter",
			filter:   nil,
			expected: []string{"test", "test"},
		},
		{
			name: "filter by name 'test'",
			filter: &model.RepoFilter{
				Name: "test",
			},
			expected: []string{"test", "test"},
		},
		{
			name: "filter by name 'hello-world'",
			filter: &model.RepoFilter{
				Name: "hello-world",
			},
			expected: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repos, err := store.RepoList(user, false, false, tt.filter)
			assert.NoError(t, err)
			assert.Len(t, repos, len(tt.expected))

			names := []string{}
			for _, repo := range repos {
				names = append(names, repo.Name)
			}
			assert.ElementsMatch(t, tt.expected, names)
		})
	}
}

func TestOwnedRepoList(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.User), new(model.Perm), new(model.Org))
	defer closer()

	user := &model.User{
		Login:       "joe",
		Email:       "foo@bar.com",
		AccessToken: "e42080dddf012c718e476da161d21ad5",
	}
	assert.NoError(t, store.CreateUser(user))

	repo1 := &model.Repo{
		Owner:         "bradrydzewski",
		Name:          "test",
		FullName:      "bradrydzewski/test",
		ForgeRemoteID: "1",
	}
	repo2 := &model.Repo{
		Owner:         "test",
		Name:          "test",
		FullName:      "test/test",
		ForgeRemoteID: "2",
	}
	repo3 := &model.Repo{
		Owner:         "octocat",
		Name:          "hello-world",
		FullName:      "octocat/hello-world",
		ForgeRemoteID: "3",
	}
	repo4 := &model.Repo{
		Owner:         "demo",
		Name:          "demo",
		FullName:      "demo/demo",
		ForgeRemoteID: "4",
	}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))
	assert.NoError(t, store.CreateRepo(repo3))
	assert.NoError(t, store.CreateRepo(repo4))

	for _, perm := range []*model.Perm{
		{UserID: user.ID, RepoID: repo1.ID, Push: true, Admin: false},
		{UserID: user.ID, RepoID: repo2.ID, Push: false, Admin: true},
		{UserID: user.ID, RepoID: repo3.ID},
		{UserID: user.ID, RepoID: repo4.ID},
	} {
		assert.NoError(t, store.PermUpsert(perm))
	}

	repos, err := store.RepoList(user, true, false, nil)
	assert.NoError(t, err)
	assert.Len(t, repos, 2)
	assert.Equal(t, repo1.ID, repos[0].ID)
	assert.Equal(t, repo2.ID, repos[1].ID)
}

func TestRepoCount(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo))
	defer closer()

	repo1 := &model.Repo{
		ForgeRemoteID: "A",
		Owner:         "bradrydzewski",
		Name:          "test",
		FullName:      "bradrydzewski/test",
		IsActive:      true,
	}
	repo2 := &model.Repo{
		ForgeRemoteID: "B",
		Owner:         "test",
		Name:          "test",
		FullName:      "test/test",
		IsActive:      true,
	}
	repo3 := &model.Repo{
		ForgeRemoteID: "C",
		Owner:         "test",
		Name:          "test-ui",
		FullName:      "test/test-ui",
		IsActive:      false,
	}
	assert.NoError(t, store.CreateRepo(repo1))
	assert.NoError(t, store.CreateRepo(repo2))
	assert.NoError(t, store.CreateRepo(repo3))

	count, err := store.GetRepoCount()
	assert.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

func TestRepoCrud(t *testing.T) {
	store, closer := newTestStore(t,
		new(model.Repo),
		new(model.User),
		new(model.Perm),
		new(model.Pipeline),
		new(model.PipelineConfig),
		new(model.LogEntry),
		new(model.Step),
		new(model.Secret),
		new(model.Registry),
		new(model.Config),
		new(model.Redirection), new(model.UnrunPush),
		new(model.Workflow),
		new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput),
		new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullLimit), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync),
		new(model.StatsPipeline), new(model.StatsDay), new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure),
		new(model.FlakeDay), new(model.FlakeRepoDay), new(model.FlakeCode), new(model.FlakeLeft))
	defer closer()

	repo := model.Repo{
		ForgeID:       1,
		ForgeRemoteID: "bradrydzewskitest",
		UserID:        1,
		FullName:      "bradrydzewski/test",
		Owner:         "bradrydzewski",
		Name:          "test",
	}
	assert.NoError(t, store.CreateRepo(&repo))
	pipeline := model.Pipeline{
		RepoID: repo.ID,
	}
	step := model.Step{
		Name: "a step",
	}
	assert.NoError(t, store.CreatePipeline(&pipeline, &step))

	// create unrelated
	repoUnrelated := model.Repo{
		ForgeRemoteID: "xx",
		ForgeID:       1,
		UserID:        2,
		FullName:      "x/x",
		Owner:         "x",
		Name:          "x",
	}
	assert.NoError(t, store.CreateRepo(&repoUnrelated))
	pipelineUnrelated := model.Pipeline{
		RepoID: repoUnrelated.ID,
	}
	stepUnrelated := model.Step{
		UUID: "44c0de71-a6be-41c9-b860-e3716d1dfcef",
		Name: "a unrelated step",
	}
	assert.NoError(t, store.CreatePipeline(&pipelineUnrelated, &stepUnrelated))

	_, err := store.GetRepo(repo.ID)
	assert.NoError(t, err)
	assert.NoError(t, store.DeleteRepo(&repo))
	_, err = store.GetRepo(repo.ID)
	assert.Error(t, err)

	stepCount, err := store.engine.Count(new(model.Step))
	assert.NoError(t, err)
	assert.EqualValues(t, 1, stepCount)
	pipelineCount, err := store.engine.Count(new(model.Pipeline))
	assert.NoError(t, err)
	assert.EqualValues(t, 1, pipelineCount)
}

func TestRepoDelete(t *testing.T) {
	store, closer := newTestStore(t,
		new(model.Repo),
		new(model.User),
		new(model.Perm),
		new(model.Pipeline),
		new(model.PipelineConfig),
		new(model.LogEntry),
		new(model.Step),
		new(model.Secret),
		new(model.Registry),
		new(model.Config),
		new(model.Redirection), new(model.UnrunPush),
		new(model.Workflow),
		new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput),
		new(model.Pull), new(model.PullSync), new(model.PullAsk), new(model.PullLimit), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync),
		new(model.StatsPipeline), new(model.StatsDay), new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure),
		new(model.FlakeDay), new(model.FlakeRepoDay), new(model.FlakeCode), new(model.FlakeLeft))
	defer closer()

	repo := model.Repo{
		ForgeID:       1,
		ForgeRemoteID: "bradrydzewskitest",
		UserID:        1,
		FullName:      "bradrydzewski/test",
		Owner:         "bradrydzewski",
		Name:          "test",
	}
	assert.NoError(t, store.CreateRepo(&repo))

	// create 60 new pipelines to test more than one page is deleted
	for range 60 {
		pipeline := model.Pipeline{
			RepoID: repo.ID,
		}
		step := model.Step{
			Name: "a step",
		}
		assert.NoError(t, store.CreatePipeline(&pipeline, &step))
		require.NoError(t, wrapInsert(store.engine.Insert(&model.WorkflowAttempt{WorkflowID: pipeline.ID, Attempt: 1, PipelineID: pipeline.ID})))
		for attempt := range 2 {
			require.NoError(t, wrapInsert(store.engine.Insert(&model.StepOutput{PipelineID: pipeline.ID, StepID: pipeline.ID, Attempt: attempt + 1, Name: "a"})))
		}
		require.NoError(t, wrapInsert(store.engine.Insert(&model.LogObject{PipelineID: pipeline.ID, StepID: pipeline.ID, Attempt: 1, Key: fmt.Sprint("logs/", pipeline.ID), State: model.LogObjectSealed})))
	}
	require.NoError(t, store.UnrunPushCreate(&model.UnrunPush{RepoID: repo.ID, Branch: "main", Commit: "a"}))
	assert.NoError(t, store.DeleteRepo(&repo))

	for _, bean := range []any{new(model.WorkflowAttempt), new(model.StepOutput), new(model.UnrunPush)} {
		n, err := store.engine.Count(bean)
		require.NoError(t, err)
		assert.Zero(t, n, "%T", bean)
	}
	// those are still to be deleted from the store of blobs
	sealed, err := store.engine.Where("state <> ?", model.LogObjectDead).Count(new(model.LogObject))
	require.NoError(t, err)
	assert.Zero(t, sealed)
	dead, err := store.engine.Count(new(model.LogObject))
	require.NoError(t, err)
	assert.Positive(t, dead)
	stepCount, err := store.engine.Count(new(model.Step))
	assert.NoError(t, err)
	assert.EqualValues(t, 0, stepCount)
	pipelineCount, err := store.engine.Count(new(model.Pipeline))
	assert.NoError(t, err)
	assert.EqualValues(t, 0, pipelineCount)
}

// TestRepoDeleteLeavesNothing: of each table that tells the repo of its rows none of the
// repo is left. A row is made in each, by the schema.
func TestRepoDeleteLeavesNothing(t *testing.T) {
	// what is no part of the repo, or goes by its own age
	kept := map[string]string{
		"tasks":              "the queue ends what runs",
		"bot_token_calls":    "the journal of the tokens",
		"webhook_deliveries": "they go by their age",
		"blobs":              "swept once nothing is of them",
		"file_sets":          "swept once nothing is of them",
		"log_objects":        "still to be deleted from the store of blobs",
	}
	store, closer := newTestStore(t, migration.Beans()...)
	t.Cleanup(closer)
	repo := &model.Repo{ForgeID: 1, ForgeRemoteID: "1", UserID: 1, FullName: "o/r", Owner: "o", Name: "r"}
	require.NoError(t, store.CreateRepo(repo))
	step := &model.Step{Name: "a step"}
	pipeline := &model.Pipeline{RepoID: repo.ID}
	require.NoError(t, store.CreatePipeline(pipeline, step))

	left := func(table string) int64 {
		n, err := store.engine.Table(table).Where("repo_id = ?", repo.ID).Count()
		require.NoError(t, err, table)
		return n
	}
	var tables []string
	for _, bean := range migration.Beans() {
		table, err := store.engine.TableInfo(bean)
		require.NoError(t, err)
		if table.GetColumn("repo_id") == nil {
			continue
		}
		tables = append(tables, table.Name)
		if left(table.Name) > 0 {
			continue
		}
		row := make(map[string]any)
		for _, column := range table.Columns() {
			switch {
			case column.Name == "repo_id":
				row[column.Name] = repo.ID
			case column.Name == "pipeline_id":
				row[column.Name] = pipeline.ID
			case column.Name == "series_id":
				row[column.Name] = 1 // the only one
			case column.Name == "step_id":
				row[column.Name] = step.ID
			case column.IsAutoIncrement || column.Nullable && !column.IsPrimaryKey:
			case column.SQLType.IsText():
				row[column.Name] = "x"
			case column.SQLType.IsBool():
				row[column.Name] = false
			case column.SQLType.IsBlob():
				row[column.Name] = []byte("x")
			default:
				row[column.Name] = 1
			}
		}
		_, err = store.engine.Table(table.Name).Insert(row)
		require.NoError(t, err, table.Name)
		require.Positive(t, left(table.Name), table.Name)
	}
	require.Contains(t, tables, "crons")

	require.NoError(t, store.DeleteRepo(repo))
	for _, table := range tables {
		if why, ok := kept[table]; ok {
			assert.Positive(t, left(table), "%s: %s", table, why)
			continue
		}
		assert.Zero(t, left(table), table)
	}
}

func TestRepoRedirection(t *testing.T) {
	store, closer := newTestStore(t,
		new(model.Repo), new(model.Org),
		new(model.Redirection), new(model.UnrunPush))
	defer closer()

	repo := model.Repo{
		UserID:        1,
		ForgeID:       1,
		ForgeRemoteID: "1",
		FullName:      "bradrydzewski/test",
		Owner:         "bradrydzewski",
		Name:          "test",
	}
	assert.NoError(t, store.CreateRepo(&repo))

	repoUpdated := model.Repo{
		ID:            repo.ID,
		ForgeRemoteID: "1",
		FullName:      "bradrydzewski/test-renamed",
		Owner:         "bradrydzewski",
		Name:          "test-renamed",
	}

	assert.NoError(t, store.RepoMove(repo.ID, model.RepoPlace{Owner: repoUpdated.Owner, Name: repoUpdated.Name, FullName: repoUpdated.FullName}, model.ByServer))
	assert.NoError(t, store.UpdateRepo(&repoUpdated))

	// test redirection from old repo name
	repoFromStore, err := store.GetRepoNameFallback(0, "1", "bradrydzewski/test")
	assert.NoError(t, err)
	assert.Equal(t, repoFromStore.FullName, repoUpdated.FullName)

	// test getting repo without forge ID (use name fallback)
	repo = model.Repo{
		UserID:        1,
		ForgeRemoteID: "bradrydzewski/test-no-forge-id",
		FullName:      "bradrydzewski/test-no-forge-id",
		Owner:         "bradrydzewski",
		Name:          "test-no-forge-id",
	}
	assert.NoError(t, store.CreateRepo(&repo))

	repoFromStore, err = store.GetRepoNameFallback(0, "", "bradrydzewski/test-no-forge-id")
	assert.NoError(t, err)
	assert.Equal(t, repoFromStore.FullName, repo.FullName)
}

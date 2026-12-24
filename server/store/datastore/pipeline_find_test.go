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
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestPipelineFind(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	other := &model.Repo{UserID: 1, FullName: "octocat/other", Owner: "octocat", Name: "other", ForgeRemoteID: "2"}
	require.NoError(t, store.CreateRepo(repo))
	require.NoError(t, store.CreateRepo(other))

	create := func(r *model.Repo, p *model.Pipeline) *model.Pipeline {
		p.RepoID = r.ID
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	push1 := create(repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Commit: "aaaa1111", Ref: "refs/heads/main", Status: model.StatusSuccess})
	pr7 := create(repo, &model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "bbbb2222", Ref: "refs/pull/7/head", Refspec: "dev:main", Status: model.StatusFailure})
	push2 := create(repo, &model.Pipeline{Event: model.EventPush, Branch: "dev", Commit: "aaaa3333", Ref: "refs/heads/dev", Status: model.StatusRunning})
	pr7again := create(repo, &model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "bbbb4444", Ref: "refs/pull/7/head", Status: model.StatusSuccess})
	pr8 := create(repo, &model.Pipeline{Event: model.EventPullMetadata, Branch: "main", Commit: "cccc5555", Ref: "refs/pull/8/head", Refspec: "feat/x:main", Status: model.StatusTimeout})
	create(other, &model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "aaaa1111", Ref: "refs/pull/7/head", Status: model.StatusFailure})
	// a pull request from a fork's main, and one of GitLab, whose branch is
	// its source
	fork := create(repo, &model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "dddd6666", Ref: "refs/pull/9/head", Refspec: "main:main", FromFork: true, Status: model.StatusFailure})
	gitlab := create(repo, &model.Pipeline{Event: model.EventPull, Branch: "feat/g", Commit: "eeee7777", Ref: "refs/merge-requests/3/head", Refspec: "feat/g:main", Status: model.StatusSuccess})

	assert.Equal(t, "7", pr7.PullRequest, "filled in on create")
	assert.Empty(t, push1.PullRequest)
	assert.Equal(t, "dev", pr7.SourceBranch, "filled in on create")
	assert.Empty(t, pr7again.SourceBranch, "of no refspec")
	assert.Empty(t, push1.SourceBranch)

	ids := func(q model.PipelineQuery) []int64 {
		if q.Limit == 0 {
			q.Limit = 50
		}
		got, err := store.PipelineFind(repo.ID, &q)
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}

	assert.Equal(t, []int64{gitlab.ID, fork.ID, pr8.ID, pr7again.ID, push2.ID, pr7.ID, push1.ID}, ids(model.PipelineQuery{}), "newest first, of the repo")
	assert.Equal(t, []int64{gitlab.ID, fork.ID}, ids(model.PipelineQuery{Limit: 2}), "limit")
	assert.Equal(t, []int64{push2.ID, pr7.ID}, ids(model.PipelineQuery{Before: pr7again.ID, Limit: 2}), "page after the cursor")
	assert.Equal(t, []int64{push1.ID}, ids(model.PipelineQuery{Before: pr7.ID}), "the last page")
	assert.Empty(t, ids(model.PipelineQuery{Before: push1.ID}))
	assert.Equal(t, []int64{push2.ID}, ids(model.PipelineQuery{Branch: "dev"}), "branch")
	assert.Equal(t, []int64{pr7again.ID, pr7.ID}, ids(model.PipelineQuery{PullRequest: "7"}), "pull request")
	assert.Equal(t, []int64{pr8.ID}, ids(model.PipelineQuery{PullRequest: "8"}))
	assert.Equal(t, []int64{push2.ID, push1.ID}, ids(model.PipelineQuery{Commit: "aaaa"}), "the start of a commit")
	assert.Equal(t, []int64{push1.ID}, ids(model.PipelineQuery{Commit: "aaaa1111"}), "a whole commit")
	assert.Equal(t, []int64{fork.ID, pr8.ID, pr7.ID}, ids(model.PipelineQuery{Statuses: []model.StatusValue{model.StatusFailure, model.StatusTimeout}}), "statuses")
	assert.Equal(t, []int64{pr7again.ID}, ids(model.PipelineQuery{Branch: "main", PullRequest: "7", Statuses: []model.StatusValue{model.StatusSuccess}}), "filters together")
	assert.Equal(t, []int64{push2.ID, pr7.ID}, ids(model.PipelineQuery{HeadBranch: "dev"}), "the work on a branch: pushes to it, pull requests from it")
	assert.Equal(t, []int64{pr8.ID}, ids(model.PipelineQuery{HeadBranch: "feat/x"}))
	assert.Equal(t, []int64{push1.ID}, ids(model.PipelineQuery{HeadBranch: "main"}), "not the pull requests into it, nor from a fork's main")
	assert.Equal(t, []int64{gitlab.ID}, ids(model.PipelineQuery{HeadBranch: "feat/g"}), "once, whichever branch the forge keeps")
	assert.Equal(t, []int64{push2.ID}, ids(model.PipelineQuery{HeadBranch: "dev", Limit: 1}), "the newest of both, limited")
	assert.Equal(t, []int64{pr7.ID}, ids(model.PipelineQuery{HeadBranch: "dev", Before: push2.ID}), "after the cursor")
	assert.Equal(t, []int64{pr7.ID}, ids(model.PipelineQuery{HeadBranch: "dev", Statuses: []model.StatusValue{model.StatusFailure}}), "with the other filters")

	restart := create(repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Commit: "aaaa1111", PartialRestart: true, ChangedFiles: []string{"a"}})
	bare, err := store.PipelineFind(repo.ID, &model.PipelineQuery{Commits: []string{"aaaa1111"}, Events: []model.WebhookEvent{model.EventPush}, Limit: 5, Bare: true})
	require.NoError(t, err)
	assert.Equal(t, []*model.Pipeline{{ID: restart.ID, Number: restart.Number, PartialRestart: true}, {ID: push1.ID, Number: push1.Number}}, bare)
}

// TestPipelineFindByEventAuthorNumber: the events, the author and the
// number select too, with the other filters and the cursor.
func TestPipelineFindByEventAuthorNumber(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	other := &model.Repo{UserID: 1, FullName: "octocat/other", Owner: "octocat", Name: "other", ForgeRemoteID: "2"}
	require.NoError(t, store.CreateRepo(repo))
	require.NoError(t, store.CreateRepo(other))
	create := func(r *model.Repo, p *model.Pipeline) *model.Pipeline {
		p.RepoID = r.ID
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	push := create(repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Author: "alice", Status: model.StatusSuccess})
	cron := create(repo, &model.Pipeline{Event: model.EventCron, Branch: "main", Author: "cron", Status: model.StatusFailure})
	pr := create(repo, &model.Pipeline{Event: model.EventPull, Branch: "main", Ref: "refs/pull/3/head", Author: "bob", Status: model.StatusSuccess})
	manual := create(repo, &model.Pipeline{Event: model.EventManual, Branch: "dev", Author: "alice", Status: model.StatusSuccess})
	create(other, &model.Pipeline{Event: model.EventPush, Branch: "main", Author: "alice", Status: model.StatusSuccess})

	ids := func(q model.PipelineQuery) []int64 {
		q.Limit = 50
		got, err := store.PipelineFind(repo.ID, &q)
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}
	assert.Equal(t, []int64{cron.ID}, ids(model.PipelineQuery{Events: []model.WebhookEvent{model.EventCron}}), "an event")
	assert.Equal(t, []int64{manual.ID, push.ID}, ids(model.PipelineQuery{Events: []model.WebhookEvent{model.EventPush, model.EventManual}}), "events")
	assert.Equal(t, []int64{manual.ID, push.ID}, ids(model.PipelineQuery{Author: "alice"}), "an author, of the repo only")
	assert.Equal(t, []int64{push.ID}, ids(model.PipelineQuery{Author: "alice", Branch: "main"}), "with another filter")
	assert.Equal(t, []int64{push.ID}, ids(model.PipelineQuery{Author: "alice", Before: manual.ID}), "after the cursor")
	assert.Equal(t, []int64{pr.ID}, ids(model.PipelineQuery{Number: pr.Number}), "a number")
	assert.Empty(t, ids(model.PipelineQuery{Number: pr.Number, Events: []model.WebhookEvent{model.EventPush}}), "a number the other filters leave out")
	assert.Empty(t, ids(model.PipelineQuery{Number: 99}), "a number of none")
}

// TestPipelineFindByPullRequestsCommitsCron: lists of pull requests and of
// whole shas, and the name of a cron, select too.
func TestPipelineFindByPullRequestsCommitsCron(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	require.NoError(t, store.CreateRepo(repo))
	create := func(p *model.Pipeline) *model.Pipeline {
		p.RepoID = repo.ID
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	pr3a := create(&model.Pipeline{Event: model.EventPull, PullRequest: "3", Commit: "aaaa1111"})
	pr3b := create(&model.Pipeline{Event: model.EventPull, PullRequest: "3", Commit: "bbbb2222"})
	pr4 := create(&model.Pipeline{Event: model.EventPull, PullRequest: "4", Commit: "cccc3333"})
	create(&model.Pipeline{Event: model.EventPull, PullRequest: "5", Commit: "aaaa1111"})
	nightly := create(&model.Pipeline{Event: model.EventCron, Cron: "nightly", Commit: "dddd4444"})
	create(&model.Pipeline{Event: model.EventCron, Cron: "weekly", Commit: "dddd4444"})

	ids := func(q model.PipelineQuery) []int64 {
		q.Limit = 50
		got, err := store.PipelineFind(repo.ID, &q)
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}
	assert.Equal(t, []int64{pr4.ID, pr3b.ID, pr3a.ID}, ids(model.PipelineQuery{PullRequests: []string{"3", "4"}}), "pull requests")
	assert.Equal(t, []int64{pr4.ID, pr3b.ID}, ids(model.PipelineQuery{PullRequests: []string{"3", "4"}, Commits: []string{"bbbb2222", "cccc3333"}}), "and commits")
	assert.Empty(t, ids(model.PipelineQuery{Commits: []string{"bbbb"}}), "whole shas, not their start")
	assert.Equal(t, []int64{nightly.ID}, ids(model.PipelineQuery{Cron: "nightly"}), "a cron")
	again := create(&model.Pipeline{Event: model.EventPull, PullRequest: "4", Commit: "cccc3333", FirstNumber: pr4.Number, Parent: pr4.Number})
	assert.Equal(t, []int64{again.ID, pr4.ID}, ids(model.PipelineQuery{First: pr4.Number}), "one and its restarts")
	assert.Equal(t, []int64{pr4.ID}, ids(model.PipelineQuery{First: pr4.Number, Commits: []string{"cccc3333"}, Before: again.ID}))
}

// TestPipelineFindAuthorCase pins the author filter: an exact match of the
// login, as cased as the collation of the database tells. SQLite (the
// default of the tests) and Postgres tell Alice from alice; MariaDB and
// MySQL, case-insensitive by their default collation, do not.
func TestPipelineFindAuthorCase(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	require.NoError(t, store.CreateRepo(repo))
	p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Author: "alice", Status: model.StatusSuccess}
	require.NoError(t, store.CreatePipeline(p))

	find := func(author string) []*model.Pipeline {
		got, err := store.PipelineFind(repo.ID, &model.PipelineQuery{Author: author, Limit: 10})
		require.NoError(t, err)
		return got
	}
	assert.Len(t, find("alice"), 1, "the login as stored")
	assert.Empty(t, find("ali"), "no prefix match")
	driver, _ := testDriverConfig()
	if driver == "mysql" {
		assert.Len(t, find("Alice"), 1, "MariaDB and MySQL ignore case")
	} else {
		assert.Empty(t, find("Alice"), "%s tells the case", driver)
	}
}

// TestPipelineIndexes: model sync makes the indexes of the filters of
// PipelineFind, (repo_id, field) each.
func TestPipelineIndexes(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()

	tables, err := store.engine.DBMetas()
	require.NoError(t, err)
	var cols map[string][]string
	for _, table := range tables {
		if table.Name == "pipelines" {
			cols = make(map[string][]string)
			for _, index := range table.Indexes {
				cols[index.Name] = index.Cols
			}
		}
	}
	require.NotNil(t, cols, "the pipelines table")
	for name, want := range map[string][]string{
		"pipelines_repo_author": {"repo_id", "author"},
		"pipelines_repo_event":  {"repo_id", "event"},
		"pipelines_repo_status": {"repo_id", "status"},
		// for a part of the name of a branch
		"pipelines_repo_event_branch": {"repo_id", "event", "branch"},
	} {
		assert.ElementsMatch(t, want, cols[name], name)
	}
}

// TestWorkflowTrees: the trees of several pipelines in one call, each step
// under its own workflow though the pipelines' workflows share their pids.
func TestWorkflowTrees(t *testing.T) {
	store, closer := newTestStore(t, new(model.Workflow), new(model.Step))
	defer closer()

	step := func(pipelineID int64, pid, ppid int, name string) *model.Step {
		return &model.Step{UUID: fmt.Sprintf("%d-%d", pipelineID, pid), PipelineID: pipelineID, PID: pid, PPID: ppid, Name: name}
	}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{
		{PipelineID: 1, PID: 1, Name: "build", Children: []*model.Step{step(1, 3, 1, "b1"), step(1, 2, 1, "a1")}},
		{PipelineID: 1, PID: 4, Name: "docs", Children: []*model.Step{step(1, 5, 4, "d1")}},
		{PipelineID: 2, PID: 1, Name: "build", Children: []*model.Step{step(2, 2, 1, "a2")}},
	}))
	// a step of no workflow
	_, err := store.engine.Insert(step(2, 9, 7, "orphan"))
	require.NoError(t, err)

	trees, err := store.WorkflowTrees(1, 2, 3)
	require.NoError(t, err)
	names := func(pipelineID int64) map[string][]string {
		out := make(map[string][]string)
		for _, w := range trees[pipelineID] {
			out[w.Name] = []string{}
			for _, s := range w.Children {
				out[w.Name] = append(out[w.Name], s.Name)
			}
		}
		return out
	}
	assert.Equal(t, map[string][]string{"build": {"a1", "b1"}, "docs": {"d1"}}, names(1), "steps by pid")
	assert.Equal(t, map[string][]string{"build": {"a2"}}, names(2), "the orphan left out")
	assert.NotContains(t, trees, int64(3), "a pipeline without workflows")
	assert.Equal(t, []string{"build", "docs"}, []string{trees[1][0].Name, trees[1][1].Name}, "workflows by pid")

	empty, err := store.WorkflowTrees()
	require.NoError(t, err)
	assert.Empty(t, empty)
}

// TestPipelineFindByIDsAfterOldest: ids and a lower bound select, and the
// pipelines may come oldest first.
func TestPipelineFindByIDsAfterOldest(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	require.NoError(t, store.CreateRepo(repo))
	var ps []*model.Pipeline
	for i := range 4 {
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Commit: fmt.Sprintf("c%d", i), Status: model.StatusSuccess}
		require.NoError(t, store.CreatePipeline(p))
		ps = append(ps, p)
	}
	ids := func(q model.PipelineQuery) []int64 {
		q.Limit = 50
		got, err := store.PipelineFind(repo.ID, &q)
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}
	assert.Equal(t, []int64{ps[3].ID, ps[1].ID}, ids(model.PipelineQuery{IDs: []int64{ps[1].ID, ps[3].ID, 999}}), "by ids")
	assert.Equal(t, []int64{ps[3].ID, ps[2].ID}, ids(model.PipelineQuery{After: ps[1].ID}), "after an id")
	assert.Equal(t, []int64{ps[2].ID, ps[3].ID}, ids(model.PipelineQuery{After: ps[1].ID, Oldest: true}), "oldest first")
}

// TestPipelineGroups: the pipelines a query selects, counted by pull
// request and commit with the newest of each.
func TestPipelineGroups(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	require.NoError(t, store.CreateRepo(repo))
	create := func(pr, commit string) *model.Pipeline {
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPull, Branch: "main", Commit: commit, Ref: "refs/pull/" + pr + "/head", Status: model.StatusSuccess}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	create("7", "aaa")
	a2 := create("7", "aaa")
	b := create("7", "bbb")
	c := create("8", "ccc")
	create("9", "aaa")

	groups, err := store.PipelineGroups(repo.ID, &model.PipelineQuery{
		PullRequests: []string{"7", "8"}, Events: []model.WebhookEvent{model.EventPull},
	})
	require.NoError(t, err)
	got := make(map[string]model.PipelineGroup)
	for _, g := range groups {
		got[g.PullRequest+"/"+g.Commit] = *g
	}
	assert.Equal(t, map[string]model.PipelineGroup{
		"7/aaa": {PullRequest: "7", Commit: "aaa", Newest: a2.ID, Count: 2},
		"7/bbb": {PullRequest: "7", Commit: "bbb", Newest: b.ID, Count: 1},
		"8/ccc": {PullRequest: "8", Commit: "ccc", Newest: c.ID, Count: 1},
	}, got)
}

// TestPipelineFindBranchContains: a part of a name finds the pushes to the
// branches with it and the pull requests from them, not those into them.
func TestPipelineFindBranchContains(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	create := func(repoID int64, p model.Pipeline) int64 {
		p.RepoID = repoID
		p.Number, p.Status = 0, model.StatusSuccess
		require.NoError(t, store.CreatePipeline(&p))
		return p.ID
	}
	repo := &model.Repo{UserID: 1, FullName: "octocat/hello", Owner: "octocat", Name: "hello", ForgeRemoteID: "1"}
	other := &model.Repo{UserID: 1, FullName: "octocat/other", Owner: "octocat", Name: "other", ForgeRemoteID: "2"}
	require.NoError(t, store.CreateRepo(repo))
	require.NoError(t, store.CreateRepo(other))
	push := create(repo.ID, model.Pipeline{Event: model.EventPush, Branch: "fix/Join-Order"})
	main := create(repo.ID, model.Pipeline{Event: model.EventPush, Branch: "main"})
	pr := create(repo.ID, model.Pipeline{Event: model.EventPull, Branch: "main", Ref: "refs/pull/7/head", Refspec: "fix/Join-Order:main"})
	fork := create(repo.ID, model.Pipeline{Event: model.EventPull, Branch: "main", Ref: "refs/pull/8/head", Refspec: "join_2:main", FromFork: true})
	gitlab := create(repo.ID, model.Pipeline{Event: model.EventPullClosed, Branch: "join-g", Ref: "refs/merge-requests/3/head", Refspec: "join-g:main"})
	odd := create(repo.ID, model.Pipeline{Event: model.EventManual, Branch: "100%!done"})
	create(other.ID, model.Pipeline{Event: model.EventPush, Branch: "join"})

	ids := func(q model.PipelineQuery) []int64 {
		if q.Limit == 0 {
			q.Limit = 50
		}
		got, err := store.PipelineFind(repo.ID, &q)
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}
	assert.Equal(t, []int64{gitlab, fork, pr, push}, ids(model.PipelineQuery{BranchContains: "JOIN"}), "whatever the case, each once")
	assert.Equal(t, []int64{main}, ids(model.PipelineQuery{BranchContains: "mai"}), "not the pull requests into it")
	assert.Equal(t, []int64{gitlab, fork}, ids(model.PipelineQuery{BranchContains: "join", Limit: 2}))
	assert.Equal(t, []int64{pr, push}, ids(model.PipelineQuery{BranchContains: "join", Before: fork, Limit: 2}), "the next page")
	assert.Equal(t, []int64{pr}, ids(model.PipelineQuery{BranchContains: "order", Events: []model.WebhookEvent{model.EventPull}}))
	assert.Equal(t, []int64{push}, ids(model.PipelineQuery{BranchContains: "order", Events: []model.WebhookEvent{model.EventPush}}))
	assert.Equal(t, []int64{pr}, ids(model.PipelineQuery{BranchContains: "order", Branch: "main"}), "with the exact branch")
	assert.Equal(t, []int64{fork}, ids(model.PipelineQuery{BranchContains: "n_2"}), "no wildcard")
	assert.Equal(t, []int64{odd}, ids(model.PipelineQuery{BranchContains: "%!"}))
	assert.Empty(t, ids(model.PipelineQuery{BranchContains: "nosuch"}))
}

// TestPipelineFindBranchContainsLetters: the case of the letters of other
// languages, and accents, which are told apart.
func TestPipelineFindBranchContainsLetters(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()

	create := func(number int64, event model.WebhookEvent, branch, refspec string) int64 {
		p := &model.Pipeline{RepoID: 1, Number: number, Event: event, Branch: branch, Refspec: refspec, Status: model.StatusSuccess}
		_, err := store.engine.Insert(withSource(p))
		require.NoError(t, err)
		return p.ID
	}
	upper := create(1, model.EventPush, "fix/Ветка", "")
	accent := create(2, model.EventPush, "caf\u00e9", "")
	plain := create(3, model.EventPush, "cafe", "")
	pr := create(4, model.EventPull, "main", "fix/Ветка:main")

	find := func(text string) []int64 {
		got, err := store.PipelineFind(1, &model.PipelineQuery{BranchContains: text, Limit: 50})
		require.NoError(t, err)
		out := make([]int64, 0, len(got))
		for _, p := range got {
			out = append(out, p.ID)
		}
		return out
	}
	assert.Equal(t, []int64{pr, upper}, find("Ветка"), "as it is written")
	assert.Equal(t, []int64{pr, upper}, find("FIX/"))
	assert.Equal(t, []int64{pr, upper}, find("етка"))
	var lower string
	_, err := store.engine.SQL("SELECT LOWER('В')").Get(&lower)
	require.NoError(t, err)
	if lower == "в" {
		// SQLite, and Postgres of the locale C, know the case of ASCII only
		assert.Equal(t, []int64{pr, upper}, find("ветка"))
		assert.Equal(t, []int64{pr, upper}, find("FIX/Ветка"))
	}
	assert.Equal(t, []int64{accent}, find("caf\u00e9"), "not the name without the accent")
	assert.Equal(t, []int64{plain}, find("cafe"), "nor the other way round")
	assert.Equal(t, []int64{plain, accent}, find("caf"))
}

// withSource fills in the source branch, as a create does.
func withSource(p *model.Pipeline) *model.Pipeline {
	p.SourceBranch = model.SourceBranchOf(p.Event, p.Refspec)
	return p
}

// askedQueries keeps the queries that do not read whole pipelines.
type askedQueries struct {
	all     bool // those too
	queries []askedQuery
}

type askedQuery struct {
	sql  string
	args []any
}

func (a *askedQueries) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	return c.Ctx, nil
}

func (a *askedQueries) AfterProcess(c *contexts.ContextHook) error {
	if a.all || strings.HasPrefix(c.SQL, "SELECT") && !strings.Contains(c.SQL, "changed_files") {
		a.queries = append(a.queries, askedQuery{sql: strings.TrimSpace(c.SQL), args: c.Args})
	}
	return nil
}

// readRows are the reads of the queries that are of more than an index, or
// than a row by its id, or the last ones by their numbers, as MariaDB or
// SQLite explains them.
func (a *askedQueries) readRows(t *testing.T, engine *xorm.Engine) []string {
	t.Helper()
	var found []string
	driver, _ := testDriverConfig()
	for _, query := range slices.Clone(a.queries) {
		for _, row := range explained(t, engine, query) {
			last := strings.Contains(query.sql, "AS lasts")
			narrow := row["table"] != "pipelines" || strings.Contains(row["Extra"], "Using index") && !strings.Contains(row["Extra"], "Using index condition") ||
				row["type"] == "const" || row["type"] == "range" && row["key"] == "PRIMARY" && strings.Contains(query.sql, "id IN (") || last && row["type"] == "range" && row["key"] == "UQE_pipelines_s"
			if driver == "sqlite3" {
				detail := row["detail"]
				narrow = !strings.Contains(detail, "pipelines") || strings.Contains(detail, "COVERING INDEX") ||
					strings.Contains(detail, "rowid=?)") || last && strings.Contains(detail, "INDEX UQE_pipelines_s (repo_id=? AND number>? AND number<?)")
			}
			if !narrow {
				found = append(found, fmt.Sprintf("%v of %.300s", row, query.sql))
			}
		}
	}
	return found
}

// explained is the plan of a query, of MariaDB or SQLite.
func explained(t *testing.T, engine *xorm.Engine, query askedQuery) []map[string]string {
	t.Helper()
	explain := "EXPLAIN "
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		explain = "EXPLAIN QUERY PLAN "
	}
	rows, err := engine.QueryString(append([]any{explain + query.sql}, query.args...)...)
	require.NoError(t, err)
	return rows
}

// TestPipelineFindBranchContainsMany: of many names, with filters that leave
// out most or all of them, every page is what a look at each pipeline tells,
// and the pipelines not on it are not read, but an index of them.
func TestPipelineFindBranchContainsMany(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline))
	defer closer()

	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same data each run
	all := make([]*model.Pipeline, 0, 2500)
	for i := range 2500 {
		p := &model.Pipeline{
			RepoID: 1, Number: int64(i + 1), Branch: "main", Event: model.EventPush, Status: model.StatusSuccess,
			Author: fmt.Sprintf("dev%d", rnd.IntN(200)),
		}
		name := fmt.Sprintf("%s/%d", []string{"Feat", "fix"}[rnd.IntN(2)], max(0, i-rnd.IntN(400)))
		switch rnd.IntN(5) {
		case 0:
			p.Event, p.SourceBranch = model.EventPull, name
		case 1: // to main
		default:
			p.Branch = name
		}
		if rnd.IntN(10) == 0 {
			// of the default branch, which few of the texts below are in
			p.Event, p.Branch, p.SourceBranch, p.Cron = model.EventCron, "main", "", "nightly"
		}
		if rnd.IntN(40) == 0 {
			p.Status = model.StatusKilled
		}
		all = append(all, p)
	}
	for part := range slices.Chunk(all, 100) {
		_, err := store.engine.Insert(part)
		require.NoError(t, err)
	}
	all = all[:0]
	require.NoError(t, store.engine.Desc("id").Find(&all))
	asked := new(askedQueries)
	store.engine.AddHook(asked)

	for _, q := range []model.PipelineQuery{
		{BranchContains: "f"},
		{BranchContains: "feat"},
		{BranchContains: "/1"},
		{BranchContains: "main"},
		{BranchContains: "feat", Statuses: []model.StatusValue{model.StatusKilled}},
		{BranchContains: "f", Statuses: []model.StatusValue{model.StatusKilled, model.StatusBlocked}},
		{BranchContains: "f", Statuses: []model.StatusValue{model.StatusBlocked}},
		{BranchContains: "f", Author: "dev7"},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPush}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventCron}},
		{BranchContains: "f", Cron: "nightly"},
		{BranchContains: "f", Statuses: []model.StatusValue{model.StatusSuccess}, Author: "dev1"},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPush, model.EventCron}, Branch: "main"},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPush, model.EventCron}},
		{BranchContains: "ma", Events: []model.WebhookEvent{model.EventCron}, Statuses: []model.StatusValue{model.StatusKilled}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPull}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPullClosed}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPull, model.EventPush}, Statuses: []model.StatusValue{model.StatusSuccess, model.StatusKilled}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPullClosed}, Statuses: []model.StatusValue{model.StatusSuccess}},
		{BranchContains: "no-such", Statuses: []model.StatusValue{model.StatusSuccess}},
		{BranchContains: "f", Events: []model.WebhookEvent{model.EventPullClosed, model.EventPullClosed, model.EventPullClosed}},
	} {
		var want, got []int64
		for _, p := range all {
			name := p.Branch
			if p.Event == model.EventPull {
				name = p.SourceBranch
			}
			if strings.Contains(strings.ToLower(name), q.BranchContains) &&
				(len(q.Statuses) == 0 || slices.Contains(q.Statuses, p.Status)) &&
				(len(q.Events) == 0 || slices.Contains(q.Events, p.Event)) && (q.Author == "" || q.Author == p.Author) &&
				(q.Cron == "" || q.Cron == p.Cron) && (q.Branch == "" || q.Branch == p.Branch) {
				want = append(want, p.ID)
			}
		}
		for q.Limit = 41; ; {
			page, err := store.PipelineFind(1, &q)
			require.NoError(t, err)
			for _, p := range page {
				got = append(got, p.ID)
				q.Before = p.ID
			}
			if len(page) < q.Limit {
				break
			}
		}
		assert.Equal(t, want, got, "%+v", q)
	}
	for _, way := range []string{"AS lasts", "INTERSECT", "MAX(id)"} {
		assert.True(t, slices.ContainsFunc(asked.queries, func(q askedQuery) bool { return strings.Contains(q.sql, way) }), way)
	}
	for _, query := range asked.queries {
		assert.Contains(t, query.sql, "LIMIT", "no more ids than of a page are taken out of the database")
	}
	if driver, _ := testDriverConfig(); driver != "postgres" {
		// Postgres has no ids in its indexes
		assert.Empty(t, asked.readRows(t, store.engine), "an index is read alone")
	}
}

// TestPipelineFindBranchContainsRepos: a page of several repos is before a
// pipeline of one of them, or a deleted one; each repo finds its part in its
// last pipelines before it, and reads no whole index.
func TestPipelineFindBranchContainsRepos(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()
	const repos, each = 3, 1200
	pipelines := make([]*model.Pipeline, 0, repos*each)
	for i := range repos * each {
		pipelines = append(pipelines, &model.Pipeline{
			RepoID: int64(1 + i%repos), Number: int64(1 + i/repos), Event: model.EventPush, Branch: fmt.Sprintf("fix/%d", i%7), Status: model.StatusSuccess,
		})
	}
	for part := range slices.Chunk(pipelines, 100) {
		_, err := store.engine.Insert(part)
		require.NoError(t, err)
	}
	var ids []int64
	require.NoError(t, store.engine.Table(new(model.Pipeline)).Cols("id").Desc("id").Find(&ids))
	asked := new(askedQueries)
	store.engine.AddHook(asked)

	const limit = 20
	for page, before := 0, int64(0); page < 6; page++ {
		var got []int64
		for repo := range repos {
			found, err := store.PipelineFind(int64(1+repo), &model.PipelineQuery{BranchContains: "fix", Before: before, Limit: limit})
			require.NoError(t, err)
			for _, p := range found {
				got = append(got, p.ID)
			}
		}
		slices.Sort(got)
		slices.Reverse(got)
		assert.Equal(t, ids[page*limit:(page+1)*limit], got[:limit], "page %d", page)
		before = got[limit-1]
		if page%2 == 1 {
			_, err := store.engine.ID(before).Delete(new(model.Pipeline))
			require.NoError(t, err)
		}
	}
	for _, query := range asked.queries {
		assert.NotContains(t, query.sql, "MAX(id)")
		assert.NotContains(t, query.sql, "INTERSECT")
	}
	if driver, _ := testDriverConfig(); driver != "postgres" {
		assert.Empty(t, asked.readRows(t, store.engine))
	}
}

// beforeRows calls once before the pipelines of a page are read by their
// ids.
type beforeRows struct {
	once func()
}

func (b *beforeRows) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	if b.once != nil && strings.Contains(c.SQL, "changed_files") && strings.Contains(c.SQL, " IN (") {
		once := b.once
		b.once = nil
		once()
	}
	return c.Ctx, nil
}

func (b *beforeRows) AfterProcess(*contexts.ContextHook) error { return nil }

// TestPipelineFindBranchContainsDeleted: a page is full, and so not taken for
// the last one, when pipelines of it are deleted while it is read.
func TestPipelineFindBranchContainsDeleted(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()
	var ids []int64
	for i := range 10 {
		p := &model.Pipeline{RepoID: 1, Number: int64(i + 1), Event: model.EventPush, Branch: "fix/a", Status: model.StatusSuccess}
		_, err := store.engine.Insert(p)
		require.NoError(t, err)
		ids = append([]int64{p.ID}, ids...)
	}
	hook := new(beforeRows)
	store.engine.AddHook(hook)
	// the last of the page and one inside
	hook.once = func() {
		_, err := store.engine.In("id", ids[1], ids[3]).Delete(new(model.Pipeline))
		assert.NoError(t, err)
	}

	page, err := store.PipelineFind(1, &model.PipelineQuery{BranchContains: "fix", Limit: 4})
	require.NoError(t, err)
	require.Nil(t, hook.once, "deleted")
	got := make([]int64, 0, len(page))
	for _, p := range page {
		got = append(got, p.ID)
	}
	assert.Equal(t, []int64{ids[0], ids[2], ids[4], ids[5]}, got)
}

// TestPipelineFindEventsIndex: the list of an event is an ordered read of the
// index of (repo_id, event), whichever index with it was made first.
func TestPipelineFindEventsIndex(t *testing.T) {
	if driver, _ := testDriverConfig(); driver != "mysql" {
		t.Skip("of MariaDB")
	}
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()
	var pipelines []*model.Pipeline
	for i := range 4000 {
		event := model.EventPush
		if i%2 == 0 {
			event = model.EventPull
		}
		pipelines = append(pipelines, &model.Pipeline{RepoID: int64(1 + i/2000), Number: int64(i + 1), Event: event, Branch: fmt.Sprintf("b%d", i%50), Status: model.StatusSuccess})
	}
	for part := range slices.Chunk(pipelines, 500) {
		_, err := store.engine.Insert(part)
		require.NoError(t, err)
	}
	const byEvent, byBranch = "IDX_pipelines_pipelines_repo_event", "IDX_pipelines_pipelines_repo_event_branch"
	columns := map[string]string{byEvent: "repo_id, event", byBranch: "repo_id, event, branch"}
	for _, order := range [][]string{{byEvent, byBranch}, {byBranch, byEvent}} {
		for _, index := range order {
			_, err := store.engine.Exec("DROP INDEX " + index + " ON pipelines")
			require.NoError(t, err)
		}
		for _, index := range order {
			_, err := store.engine.Exec("CREATE INDEX " + index + " ON pipelines (" + columns[index] + ")")
			require.NoError(t, err)
		}
		_, err := store.engine.Query("ANALYZE TABLE pipelines")
		require.NoError(t, err)

		asked := &askedQueries{all: true}
		store.engine.AddHook(asked)
		_, err = store.PipelineFind(1, &model.PipelineQuery{Events: []model.WebhookEvent{model.EventPush}, Limit: 41})
		require.NoError(t, err)
		require.NotEmpty(t, asked.queries)
		plan := explained(t, store.engine, asked.queries[0])
		require.Len(t, plan, 1)
		assert.Equal(t, byEvent, plan[0]["key"], "made in the order %v: %v", order, plan[0])
		assert.NotContains(t, plan[0]["Extra"], "filesort")
	}
}

// TestPipelineFindBranchContainsLocaleC: Postgres of the locale C knows the
// case of ASCII only; other letters are found as they are written.
func TestPipelineFindBranchContainsLocaleC(t *testing.T) {
	if driver, _ := testDriverConfig(); driver != "postgres" {
		t.Skip("of Postgres")
	}
	store, closer := newTestStore(t, new(model.Pipeline))
	defer closer()
	_, err := store.engine.Exec(`ALTER TABLE pipelines ALTER COLUMN branch TYPE VARCHAR(255) COLLATE "C"`)
	require.NoError(t, err)
	_, err = store.engine.Insert(&model.Pipeline{RepoID: 1, Number: 1, Event: model.EventPush, Branch: "fix/Ветка", Status: model.StatusSuccess})
	require.NoError(t, err)
	page, err := store.PipelineFind(1, &model.PipelineQuery{BranchContains: "Ветка", Limit: 10})
	require.NoError(t, err)
	assert.Len(t, page, 1)
}

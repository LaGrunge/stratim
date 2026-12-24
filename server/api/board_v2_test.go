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

package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The gates of the read path of the Actions page (U4): once the board keeps
// a repo, a request for its pull requests or heads asks no forge, and reads
// the store only for the user's repos and permissions.
const (
	// The most statements a request for the pull requests or the heads of
	// kept repos runs: the user's repos, their newest pipelines and the
	// user's permissions.
	maxBoardQueries = 3
)

// noForge is a forge that tells nothing.
func noForge(*model.Repo) (forge.Forge, error) { return nil, nil }

// boardTables are the tables a request served by the board does not read.
var boardTables = []string{"pipelines", "workflows", "steps", "step_causes", "crons", "pulls", "pull_syncs"}

// unlistedRepos is a store that lists no repos: a board of it reads none on its
// own as it starts, only those asked for.
type unlistedRepos struct{ store.Store }

func (unlistedRepos) RepoListAll(bool, *model.ListOptionsWithAll) ([]*model.Repo, error) {
	return nil, nil
}

// withBoard serves the env's pull requests and heads from a board. It counts
// the statements from before the board starts: a counter is not added to a
// store that is read meanwhile.
func (env *eventsV2Env) withBoard(t *testing.T) *datastore.QueryCounter {
	t.Helper()
	queries := datastore.CountQueries(t, env.store)
	board := view.NewBoard(env.hub, unlistedRepos{env.store})
	ctx, stop := context.WithCancelCause(t.Context())
	t.Cleanup(func() { stop(nil) })
	board.Start(ctx)
	env.views.Board = board
	return queries
}

// readsKept tells the statements that read what the board keeps.
func readsKept(statements []string) []string {
	var found []string
	for _, sql := range statements {
		for _, table := range boardTables {
			if strings.Contains(sql, "`"+table+"`") || strings.Contains(sql, " "+table+" ") || strings.Contains(sql, "\""+table+"\"") {
				found = append(found, sql)
				break
			}
		}
	}
	return found
}

// observeHead tells the change of a pipeline as the scheduler does (cmd/server):
// the CI of its pull request is written before its event.
func (env *eventsV2Env) observeHead(repo *model.Repo, p *model.Pipeline) {
	pulls.NewHeadObserver(pulls.New(env.store, noForge, pulls.NewWriter(env.store, noForge, env.hub, nil))).Observe(repo, p)
	env.hub.Observe(repo, p)
}

func TestBoardV2PullsGate(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	forgeReads := 0
	list := env.forgePulls
	env.forgePulls = func(repo *model.Repo) ([]*model.PullRequest, error) {
		forgeReads++
		return list(repo)
	}
	queries := env.withBoard(t)
	path := "/api/v2/pulls?repo=me/mine"
	first := env.pulls(t, path)
	require.Len(t, first.Items, 3)

	queries.Take()
	forgeReads = 0
	for range 3 {
		list := fetchJSON[view.PullList](t, env, path)
		assert.Equal(t, first.Items, list.Items, "the same rows, kept")
		statements := queries.Take()
		assert.LessOrEqual(t, len(statements), maxBoardQueries, "statements of a request: %v", statements)
		assert.Empty(t, readsKept(statements), "nothing kept is read again")
	}
	assert.Zero(t, forgeReads, "no forge is asked in a request")

	// a pipeline on the head of 11 comes: its event makes the rows stale,
	// the next list tells it, after the event
	pending := pullPipeline("11", "c9", model.StatusPending)
	pending.Created, pending.Started, pending.Finished = time.Now().Unix(), 0, 0
	p := env.makePipeline(t, env.mine, pending, wf{"build", model.StatusPending})
	env.observeHead(env.mine, p)
	head := env.hub.Head()
	require.Eventually(t, func() bool {
		list := fetchJSON[view.PullList](t, env, path)
		if list.EventID < head {
			return false
		}
		for _, v := range list.Items {
			if v.Number == 11 {
				return v.Bucket == view.BucketRunning && v.Head != nil && v.Head.ID == p.ID
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "the list after the event has its change")
	assert.Zero(t, forgeReads, "an event asks no forge")
}

func TestBoardV2HeadsGate(t *testing.T) {
	env := newEventsV2Env(t)
	push := func(status model.StatusValue, at int64) *model.Pipeline {
		return env.makePipeline(t, env.mine, model.Pipeline{
			Event: model.EventPush, Branch: "main", Commit: "h" + string(status), Status: status,
			Started: at, Finished: at + 60, Message: "push",
		}, wf{"build", status})
	}
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	push(model.StatusSuccess, 1000)
	push(model.StatusFailure, 2000)
	queries := env.withBoard(t)
	path := "/api/v2/heads?repo=me/mine"
	first := fetchJSON[view.HeadList](t, env, path)
	require.Len(t, first.Items, 1)
	assert.Equal(t, view.HeadRed, first.Items[0].State)

	queries.Take()
	for range 3 {
		list := fetchJSON[view.HeadList](t, env, path)
		assert.Equal(t, first.Items, list.Items, "the same rows, kept")
		statements := queries.Take()
		assert.LessOrEqual(t, len(statements), maxBoardQueries, "statements of a request: %v", statements)
		assert.Empty(t, readsKept(statements), "nothing kept is read again")
	}

	// a new push comes and is green: pipeline.created and pipeline.finished
	green := push(model.StatusPending, time.Now().Unix())
	env.observeHead(env.mine, green)
	green.Status = model.StatusSuccess
	require.NoError(t, env.store.UpdatePipeline(green))
	env.observeHead(env.mine, green)
	head := env.hub.Head()
	require.Eventually(t, func() bool {
		list := fetchJSON[view.HeadList](t, env, path)
		return list.EventID >= head && list.Items[0].State == view.HeadGreen
	}, 5*time.Second, 5*time.Millisecond, "the heads after the event have its change")

	// the default branch changes, without an event: the heads follow it at
	// once
	env.makePipeline(t, env.mine, model.Pipeline{
		Event: model.EventPush, Branch: "dev", Commit: "dev1", Status: model.StatusFailure,
		Started: 3000, Finished: 3060, Message: "push",
	}, wf{"build", model.StatusFailure})
	env.mine.Branch = "dev"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	list := fetchJSON[view.HeadList](t, env, path)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "dev", list.Items[0].Branch)
	assert.Equal(t, view.HeadRed, list.Items[0].State)
}

// TestReposV2PermissionsAtOnce: the permissions of the user's private repos
// are read in one statement, however many repos there are.
func TestReposV2PermissionsAtOnce(t *testing.T) {
	env := newEventsV2Env(t)
	for i := range 12 {
		name := "private-" + string(rune('a'+i))
		r := &model.Repo{
			UserID: env.user.ID, ForgeRemoteID: model.ForgeRemoteID("r-" + name), Owner: env.user.Login, Name: name,
			FullName: env.user.Login + "/" + name, IsActive: true, ForgeVisibility: model.VisibilityPrivate,
		}
		require.NoError(t, env.store.CreateRepo(r))
		env.perm(t, r, true)
	}
	queries := datastore.CountQueries(t, env.store)
	list := fetchJSON[view.RepoList](t, env, "/api/v2/repos")
	assert.Len(t, list.Items, 13, "the twelve and mine")
	var perms []string
	for _, sql := range queries.Take() {
		if strings.Contains(sql, "FROM `perms`") || strings.Contains(sql, `FROM "perms"`) {
			perms = append(perms, sql)
		}
	}
	assert.Len(t, perms, 1, "one read of the permissions: %v", perms)
}

// TestPullsV2Numbers: a list asked for by number tells of those only, with the
// counts of all; one of them that is not open is left out.
func TestPullsV2Numbers(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	env.withBoard(t)
	path := "/api/v2/pulls?repo=me/mine"
	all := env.pulls(t, path)
	require.Len(t, all.Items, 3)
	some := fetchJSON[view.PullList](t, env, fmt.Sprintf("%s&number=%d,404&number=%d", path, all.Items[2].Number, all.Items[0].Number))
	assert.Equal(t, []view.PullView{all.Items[0], all.Items[2]}, some.Items)
	assert.Equal(t, all.Counts, some.Counts)
	for _, bad := range []string{"x", "0", "-1", strings.Repeat("7,", view.MaxPullNumbers+1)} {
		resp := env.fetch(t, path+"&number="+bad)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, bad)
	}
}

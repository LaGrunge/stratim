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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// sha is the commit the tests wait for.
var sha = strings.Repeat("c0ffee12", 5)

// commitRunning stores a pipeline of the commit that runs the step "test"
// of the workflow "build", made with its commit as a forge's hook makes it,
// and gives it to the hub.
func (env *eventsV2Env) commitRunning(t *testing.T, repo *model.Repo, number int64, commit string, event model.WebhookEvent) *model.Pipeline {
	t.Helper()
	started := time.Now().Add(-time.Minute).Unix()
	p := &model.Pipeline{RepoID: repo.ID, Number: number, Branch: "main", Event: event, Commit: commit, Status: model.StatusRunning, Started: started}
	require.NoError(t, env.store.CreatePipeline(p))
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{
		PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusRunning, Started: started,
		Children: []*model.Step{{
			UUID: fmt.Sprintf("%d-1", p.ID), PipelineID: p.ID, PID: 2, PPID: 1, Name: "test",
			State: model.StatusRunning, Started: started, Failure: model.FailureFail,
		}},
	}}))
	env.observe(t, repo, p.ID)
	return p
}

// commitResult is the result of a wait for a commit, which must end with
// 200. It closes the body.
func commitResult(t *testing.T, resp *http.Response) view.CommitWaitResult {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
	var r view.CommitWaitResult
	require.NoError(t, json.Unmarshal(body, &r), "%s", body)
	return r
}

// noPipelineAfter shortens how long a commit may have no pipeline.
func noPipelineAfter(t *testing.T, d time.Duration) {
	t.Helper()
	before := view.NoPipelineAfter
	view.NoPipelineAfter = d
	t.Cleanup(func() { view.NoPipelineAfter = before })
}

func TestWaitCommitV2BadRequests(t *testing.T) {
	env := newEventsV2Env(t)
	theirs := env.commitRunning(t, env.theirs, 1, sha, model.EventPush)
	for _, tt := range []struct {
		query  string
		status int
		param  string
	}{
		{query: "commit=" + sha, status: http.StatusBadRequest, param: "repo"},
		{query: "repo=me/mine", status: http.StatusBadRequest, param: "commit"},
		{query: "repo=me/mine&commit=c0ffee1", status: http.StatusBadRequest, param: "commit"},
		{query: "repo=me/mine&commit=" + sha[:39], status: http.StatusBadRequest, param: "commit"},
		{query: "repo=me/mine&commit=" + strings.Repeat("z", 40), status: http.StatusBadRequest, param: "commit"},
		{query: "repo=me/mine&commit=" + sha + "&until=done", status: http.StatusBadRequest},
		{query: "repo=me/mine&commit=" + sha + "&timeout_s=0", status: http.StatusBadRequest, param: "timeout_s"},
	} {
		t.Run(tt.query, func(t *testing.T) {
			resp := env.waitCommit(t, tt.query)
			defer resp.Body.Close()
			assert.Equal(t, tt.status, resp.StatusCode)
			assert.Equal(t, tt.param, decodeV2Error(t, resp).Param)
		})
	}

	// a repo the user may not read is not found, whether the commit has a
	// pipeline there or not
	var bodies []string
	for _, commit := range []string{theirs.Commit, strings.Repeat("ab", 20)} {
		resp := env.waitCommit(t, "repo=other/theirs&timeout_s=1&commit="+commit)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "%s", body)
		bodies = append(bodies, string(body))
	}
	assert.Equal(t, bodies[0], bodies[1], "the same answer")
}

// waitCommit asks to wait for a commit with the query.
func (env *eventsV2Env) waitCommit(t *testing.T, query string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.srv.URL+"/api/v2/wait?"+query, nil)
	require.NoError(t, err)
	req.Header = loggedIn.Clone()
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	return resp
}

// The pipelines of a commit, push and PR: the wait ends once every one
// ended, with the worst status, whichever ended first.
func TestWaitCommitV2PushAndPR(t *testing.T) {
	for _, order := range []string{"push ends first", "PR ends first"} {
		t.Run(order, func(t *testing.T) {
			env := newEventsV2Env(t)
			push := env.commitRunning(t, env.mine, 1, sha, model.EventPush)
			pr := env.commitRunning(t, env.mine, 2, sha, model.EventPull)
			env.commitRunning(t, env.mine, 3, strings.Repeat("ab", 20), model.EventPush)
			first, second := push, pr
			if order == "PR ends first" {
				first, second = pr, push
			}

			done := env.waitPathAsync(t.Context(), t, "/api/v2/wait?repo=me/mine&timeout_s=10&commit="+strings.ToUpper(sha))
			env.finish(t, first, model.StatusSuccess)
			env.observe(t, env.mine, first.ID)
			select {
			case resp := <-done:
				resp.Body.Close()
				t.Fatal("the wait returned while a pipeline of the commit runs")
			case <-time.After(200 * time.Millisecond):
			}
			env.finish(t, second, model.StatusFailure)
			env.observe(t, env.mine, second.ID)

			r := commitResult(t, received(t, done)) //nolint:bodyclose // commitResult closes it
			assert.True(t, r.Done)
			assert.True(t, r.Met)
			assert.Equal(t, events.ReasonPipelineFinished, r.Reason)
			assert.Equal(t, "failure", r.Status, "the worst of success and failure")
			assert.Equal(t, sha, r.Commit, "lower case")
			assert.Equal(t, "me/mine", r.Repo)
			require.Len(t, r.Pipelines, 2, "not the pipeline of the other commit")
			assert.Equal(t, push.ID, r.Pipelines[0].Pipeline.ID, "oldest first")
			assert.Equal(t, pr.ID, r.Pipelines[1].Pipeline.ID)
			require.NotNil(t, r.Event)
			assert.Equal(t, events.PipelineFinished, r.Event.Type)
			assert.Equal(t, second.ID, r.Event.PipelineID)
		})
	}
}

// A wait from before the pipeline of the commit exists: a pipeline of
// another commit does not end it, the one of the commit joins it.
func TestWaitCommitV2PipelineAppears(t *testing.T) {
	env := newEventsV2Env(t)
	done := env.waitPathAsync(t.Context(), t, "/api/v2/wait?repo=me/mine&timeout_s=10&commit="+sha)
	other := env.commitRunning(t, env.mine, 1, strings.Repeat("ab", 20), model.EventPush)
	env.finish(t, other, model.StatusSuccess)
	env.observe(t, env.mine, other.ID)
	p := env.commitRunning(t, env.mine, 2, sha, model.EventPush)
	select {
	case resp := <-done:
		resp.Body.Close()
		t.Fatal("the wait returned before the pipeline of the commit ended")
	case <-time.After(200 * time.Millisecond):
	}
	env.finish(t, p, model.StatusFailure)
	env.observe(t, env.mine, p.ID)

	r := commitResult(t, received(t, done)) //nolint:bodyclose // commitResult closes it
	assert.True(t, r.Done)
	assert.Equal(t, "failure", r.Status)
	require.Len(t, r.Pipelines, 1)
	assert.Equal(t, p.ID, r.Pipelines[0].Pipeline.ID)
}

// restartAfterFind makes a restart, once, right after the pipelines were listed.
type restartAfterFind struct {
	store.Store
	once    *sync.Once
	restart func()
}

func (s restartAfterFind) PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	found, err := s.Store.PipelineFind(repoID, q)
	s.once.Do(s.restart)
	return found, err
}

// A red pipeline restarted between the list of the pipelines and the read of
// it: the wait goes on with the restart, which runs, though the others passed.
func TestWaitCommitV2RestartedWhileRead(t *testing.T) {
	env := newEventsV2Env(t)
	red := env.commitRunning(t, env.mine, 1, sha, model.EventPush)
	env.finish(t, red, model.StatusFailure)
	green := env.commitRunning(t, env.mine, 2, sha, model.EventPull)
	env.finish(t, green, model.StatusSuccess)
	var restarted *model.Pipeline
	once := new(sync.Once)
	env.wrap = func(s store.Store) store.Store {
		return restartAfterFind{Store: s, once: once, restart: func() {
			// not told yet, as a restart is once its workflows are superseded
			restarted = &model.Pipeline{
				RepoID: env.mine.ID, Branch: "main", Event: model.EventPush, Commit: sha, Status: model.StatusRunning, Parent: 1, PartialRestart: true,
			}
			assert.NoError(t, s.CreatePipeline(restarted))
			assert.NoError(t, s.WorkflowsCreate([]*model.Workflow{{PipelineID: restarted.ID, PID: 1, Name: "build", State: model.StatusRunning}}))
			workflows, err := s.WorkflowList(red)
			if assert.NoError(t, err) && assert.Len(t, workflows, 1) {
				won, err := s.WorkflowsSupersede(map[int64]int64{workflows[0].ID: 0}, restarted.Number)
				assert.NoError(t, err)
				assert.True(t, won)
			}
		}}
	}
	r := commitResult(t, env.waitCommit(t, "repo=me/mine&timeout_s=1&commit="+sha)) //nolint:bodyclose // commitResult closes it
	assert.False(t, r.Done)
	assert.Equal(t, view.WaitTimeout, r.Reason)
	assert.Empty(t, r.Status)
	require.Len(t, r.Pipelines, 3)
	assert.Equal(t, restarted.ID, r.Pipelines[0].Pipeline.SupersededByID)
	assert.Equal(t, restarted.ID, r.Pipelines[2].Pipeline.ID)

	env.finish(t, restarted, model.StatusFailure)
	r = commitResult(t, env.waitCommit(t, "repo=me/mine&timeout_s=5&commit="+sha)) //nolint:bodyclose // commitResult closes it
	assert.True(t, r.Done)
	assert.Equal(t, "failure", r.Status)
}

// A commit with no pipeline is not done until NoPipelineAfter after it was
// first asked for; then it is, with the reason no_pipeline.
func TestWaitCommitV2NoPipeline(t *testing.T) {
	env := newEventsV2Env(t)
	noPipelineAfter(t, time.Hour)
	r := commitResult(t, env.waitCommit(t, "repo=me/mine&timeout_s=1&commit="+sha)) //nolint:bodyclose // commitResult closes it
	assert.False(t, r.Done)
	assert.Equal(t, view.WaitTimeout, r.Reason)
	assert.Empty(t, r.Pipelines)
	assert.Equal(t, int64(3600), r.NoPipelineAfterS)

	// another commit, asked first now: none by the end of the time
	noPipelineAfter(t, 300*time.Millisecond)
	other := strings.Repeat("ab", 20)
	started := time.Now()
	r = commitResult(t, env.waitCommit(t, "repo=me/mine&timeout_s=5&commit="+other)) //nolint:bodyclose // commitResult closes it
	assert.Less(t, time.Since(started), 2*time.Second, "at the end of the time, not of the window")
	assert.True(t, r.Done)
	assert.False(t, r.Met)
	assert.Equal(t, view.ReasonNoPipeline, r.Reason)
	assert.Empty(t, r.Pipelines)

	// asked again later: still none
	r = commitResult(t, env.waitCommit(t, "repo=me/mine&timeout_s=1&commit="+other)) //nolint:bodyclose // commitResult closes it
	assert.True(t, r.Done)
	assert.Equal(t, view.ReasonNoPipeline, r.Reason)
}

// A wait for a commit the server stops answers at once, not done.
func TestWaitCommitV2ServerStops(t *testing.T) {
	env := newEventsV2Env(t)
	env.commitRunning(t, env.mine, 1, sha, model.EventPush)
	done := env.waitPathAsync(t.Context(), t, "/api/v2/wait?repo=me/mine&timeout_s=600&commit="+sha)
	stopped := time.Now()
	env.stop()
	r := commitResult(t, received(t, done)) //nolint:bodyclose // commitResult closes it
	assert.Less(t, time.Since(stopped), time.Second)
	assert.False(t, r.Done)
	assert.Equal(t, view.WaitStopping, r.Reason)
	require.Len(t, r.Pipelines, 1)
	assert.Equal(t, view.WaitStopping, r.Pipelines[0].Reason)
}

// A wait for a commit ends by the time its bot token expires.
func TestWaitCommitV2EndsWhenTheBotTokenExpires(t *testing.T) {
	env := newEventsV2Env(t)
	secret, hash, shown := model.NewBotTokenSecret()
	require.NoError(t, env.store.BotTokenCreate(&model.BotToken{
		OwnerID: env.user.ID, Name: "short", Hash: hash, Prefix: shown, Scopes: []model.BotScope{model.BotScopeRead},
		Created: time.Now().Unix(), Expires: time.Now().Add(time.Second).Unix(),
	}, env.user.Hash, 20, time.Now().Unix()))
	env.commitRunning(t, env.mine, 1, sha, model.EventPush)

	started := time.Now()
	status, body := env.call(t, http.MethodGet, "/api/v2/wait?repo=me/mine&timeout_s=30&commit="+sha, botAuth(secret), nil)
	assert.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"done":false`)
	assert.Less(t, time.Since(started), 2500*time.Millisecond, "not the 30 s asked")
}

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

package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	"go.woodpecker-ci.org/woodpecker/v3/server/testresults"
)

// TestDeleteStepLog: who may delete the log of a step, by both APIs, and what is told of it
// afterwards, to whom.
func TestDeleteStepLog(t *testing.T) {
	env := newHistoryEnv(t)
	logStore, windows, hub := server.Config.Services.LogStore, server.Config.Services.LogWindows, server.Config.Services.Events
	t.Cleanup(func() {
		server.Config.Services.LogStore, server.Config.Services.LogWindows, server.Config.Services.Events = logStore, windows, hub
	})
	server.Config.Services.Events = events.NewHub(events.Options{})
	stored := chunked.New(env.store, env.store, nil)
	explainer := explain.New(stored, explain.Options{})
	server.Config.Services.LogStore = explain.ForgetDeleted(stored, explainer, env.store, server.Config.Services.Events)
	server.Config.Services.LogWindows = explain.NewWindows(server.Config.Services.LogStore, explainer)
	env.engine, env.bots = load(http.NotFound, func(c *gin.Context) { c.Set("store", env.store) })
	sub, _ := server.Config.Services.Events.Subscribe(events.Filter{Types: []events.Type{events.StepLogDeleted}}, events.Cursor{})
	t.Cleanup(sub.Close)

	now := time.Now().Unix()
	admin := env.person(t, "ann", false, &model.Perm{Synced: now, Pull: true, Push: true, Admin: true})
	pusher := env.person(t, "writer", false, &model.Perm{Synced: now, Pull: true, Push: true})
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.owner.ID, RepoID: env.mine.ID, Synced: now, Pull: true, Push: true, Admin: true}))
	neighbor := env.person(t, "neighbor", false, &model.Perm{Synced: now, Pull: true})
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: neighbor.ID, RepoID: env.other.ID, Synced: now, Pull: true, Push: true, Admin: true}))
	runner, err := jobs.New(env.store, jobs.Options{})
	require.NoError(t, err)
	require.NoError(t, testresults.Register(runner, env.store, server.Config.Services.LogStore))
	number := int64(20)
	made := func(state model.StatusValue) (*model.Pipeline, *model.Step) {
		number++
		p := &model.Pipeline{RepoID: env.mine.ID, Number: number, Status: state}
		require.NoError(t, env.store.CreatePipeline(p))
		step := &model.Step{PipelineID: p.ID, PPID: 1, PID: 2, Name: "mtr", UUID: fmt.Sprint(p.ID), State: state, Attempt: 2, Started: now - 60}
		require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{{PipelineID: p.ID, PID: 1, Name: "build", State: state, Children: []*model.Step{step}}}))
		for attempt := 1; attempt <= 2; attempt++ {
			of := *step
			of.Attempt = attempt
			require.NoError(t, env.store.LogAppend(t.Context(), &of, []*model.LogEntry{{StepID: step.ID, Data: []byte("a")}, {StepID: step.ID, Line: 1, Data: []byte("main.b w1 [ fail ]")}}))
		}
		require.NoError(t, testresults.Enqueue(runner, step))
		return p, step
	}
	v1 := func(p *model.Pipeline, step *model.Step) string {
		return fmt.Sprintf("%s/logs/%d/%d", env.repoV1, p.Number, step.ID)
	}
	v2 := func(_ *model.Pipeline, step *model.Step) string { return fmt.Sprintf("/api/v2/steps/%d/log", step.ID) }
	all := func(p *model.Pipeline, _ *model.Step) string { return fmt.Sprintf("%s/logs/%d", env.repoV1, p.Number) }
	elsewhere := func(_ *model.Pipeline, step *model.Step) string {
		return fmt.Sprintf("/api/repos/%d/logs/%d/%d", env.other.ID, env.pipelines[env.other.ID].Number, step.ID)
	}
	meta := func(step *model.Step, auth http.Header) (m explain.LogMeta) {
		require.NoError(t, json.Unmarshal([]byte(env.call(http.MethodGet, v2(nil, step)+"/meta", "", auth)), &m))
		return m
	}
	bot := http.Header{bottoken.Header: {env.token(t, allScopes, env.mine.ID)}}

	for name, tt := range map[string]struct {
		path  func(*model.Pipeline, *model.Step) string
		auth  http.Header
		state model.StatusValue
		want  int
		by    string
	}{
		"an admin of the repo":            {v2, sessionAuth(t, admin), model.StatusFailure, http.StatusNoContent, "ann"},
		"an admin, with a token":          {v2, personalAuth(t, admin), model.StatusFailure, http.StatusNoContent, "ann"},
		"an admin, as the CLI does":       {v1, personalAuth(t, admin), model.StatusSuccess, http.StatusNoContent, "ann"},
		"an admin, all of a pipeline":     {all, personalAuth(t, admin), model.StatusSuccess, http.StatusNoContent, "ann"},
		"an admin of the server":          {v2, env.root, model.StatusFailure, http.StatusNoContent, "root"},
		"who may push":                    {v2, sessionAuth(t, pusher), model.StatusFailure, http.StatusForbidden, ""},
		"who may push, as the CLI does":   {v1, personalAuth(t, pusher), model.StatusFailure, http.StatusForbidden, ""},
		"who may push, all of a pipeline": {all, personalAuth(t, pusher), model.StatusFailure, http.StatusForbidden, ""},
		"who may not read":                {v2, personalAuth(t, env.person(t, "stranger", false, nil)), model.StatusFailure, http.StatusNotFound, ""},
		"an admin of another repo":        {v2, personalAuth(t, neighbor), model.StatusFailure, http.StatusForbidden, ""},
		"by the path of his own repo":     {elsewhere, personalAuth(t, neighbor), model.StatusFailure, http.StatusNotFound, ""},
		"a bot token of an admin":         {v2, bot, model.StatusFailure, http.StatusForbidden, ""},
		"a bot token of an admin, API v1": {v1, bot, model.StatusFailure, http.StatusForbidden, ""},
		"without a login":                 {v2, nil, model.StatusFailure, http.StatusUnauthorized, ""},
		"one that runs":                   {v2, sessionAuth(t, admin), model.StatusRunning, http.StatusConflict, ""},
		"one that runs, as the CLI does":  {v1, personalAuth(t, admin), model.StatusRunning, http.StatusUnprocessableEntity, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p, step := made(tt.state)
			w := env.do(http.MethodDelete, tt.path(p, step), tt.auth)
			require.Equal(t, tt.want, w.Code, w.Body.String())
			m := meta(step, sessionAuth(t, pusher))
			logged := env.history(env.repo+"/history?key=logs&limit=1", env.root).Items
			if tt.by == "" {
				assert.Equal(t, 2, m.LineCount)
				assert.False(t, m.Deleted)
				if len(logged) > 0 {
					assert.NotEqual(t, fmt.Sprintf("#%d mtr", p.Number), logged[0].Entry)
				}
				return
			}
			assert.Zero(t, m.LineCount)
			assert.Equal(t, []any{true, tt.by}, []any{m.Deleted, m.DeletedBy})
			at, err := time.Parse(time.RFC3339, m.DeletedAt)
			require.NoError(t, err)
			assert.WithinDuration(t, time.Now(), at, time.Minute)
			first := *step
			first.Attempt = 1
			left, err := env.store.LogFind(t.Context(), &first)
			require.NoError(t, err)
			assert.Empty(t, left, "of the attempts before too")

			tests, err := env.store.StepTestsOfStep(step.ID)
			require.NoError(t, err)
			require.Len(t, tests, 1, "read before it was deleted")
			assert.Equal(t, 1, tests[0].Failed)

			// what is left of it, as of a deletion that did not end, is read by nobody
			require.NoError(t, env.store.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Data: []byte("left")}}))
			assert.Zero(t, meta(step, sessionAuth(t, pusher)).LineCount)
			assert.Equal(t, tt.by, meta(step, sessionAuth(t, pusher)).DeletedBy)
			assert.NotContains(t, env.call(http.MethodGet, v2(p, step), "", personalAuth(t, pusher)), "left")

			require.Len(t, logged, 1)
			assert.Equal(t, fmt.Sprintf(`%s of repo owner/mine: logs/#%d mtr deleted {"attempts":2,"lines":4,"pipeline":%d,"step":"mtr","workflow":"build"} -> null`, tt.by, p.Number, p.Number),
				lines(t, env.history(env.repo+"/history?key=logs&limit=1", env.root))[0])
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			told, err := sub.Next(ctx)
			require.NoError(t, err)
			assert.Equal(t, []int64{step.ID, p.ID}, []int64{told.Event.StepID, told.Event.PipelineID})
			assert.NotContains(t, string(told.Data), tt.by, "the log tells by whom")

			gone := env.do(http.MethodGet, v1(p, step), personalAuth(t, pusher))
			assert.Equal(t, http.StatusGone, gone.Code)
			assert.Contains(t, gone.Body.String(), tt.by+" deleted the log on ")
			gone = env.do(http.MethodGet, v2(p, step)+"/download", personalAuth(t, pusher))
			assert.Equal(t, http.StatusNotFound, gone.Code)
			assert.Contains(t, gone.Body.String(), tt.by+" deleted the log on ")
			assert.Equal(t, tt.want, env.do(http.MethodDelete, tt.path(p, step), tt.auth).Code, "again")
			left, err = env.store.LogFind(t.Context(), step)
			require.NoError(t, err)
			assert.Empty(t, left)
			assert.Equal(t, tt.by, meta(step, sessionAuth(t, pusher)).DeletedBy)

			// the step runs again: the download of the attempt tells it still
			workflow, err := env.store.WorkflowByStep(step)
			require.NoError(t, err)
			workflow.State = model.StatusRunning
			require.NoError(t, env.store.WorkflowUpdate(workflow))
			_, err = env.store.WorkflowAttemptEnd(workflow.ID, max(workflow.Attempt, 1), model.AttemptAgentLost)
			require.NoError(t, err)
			gone = env.do(http.MethodGet, v2(p, step)+"/download?attempt=2", personalAuth(t, pusher))
			assert.Equal(t, http.StatusNotFound, gone.Code)
			assert.Contains(t, gone.Body.String(), tt.by+" deleted the log on ")
			assert.False(t, meta(step, sessionAuth(t, pusher)).Deleted, "the next has a log of its own")
		})
	}

	// the journal tells of them to admins alone
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, env.repo+"/history?key=logs", personalAuth(t, pusher)).Code)
	for name, auth := range map[string]http.Header{"who may push": personalAuth(t, pusher), "a bot token": bot} {
		for _, e := range env.history(env.repo+"/history", auth).Items {
			assert.NotEqual(t, model.SectionLogs, e.Key, name)
		}
	}
}

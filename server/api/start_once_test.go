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

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// The starts of API v1 make one pipeline of a key, also over a restart of the server.
func TestStartV1Once(t *testing.T) {
	env := newRunEnv(t)
	keys := NewIdempotencyKeys()
	var of *model.Pipeline
	send := func(start func(IdempotencyKeys) gin.HandlerFunc, key, query, body string) *httptest.ResponseRecorder {
		t.Helper()
		tc := newTestContext(t, env.store)
		withUser(env.user)(tc)
		withRepo(env.mine, &model.Perm{Push: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/?"+query, strings.NewReader(body))
		tc.Ctx.Request.Header.Set(IdempotencyKeyHeader, key)
		tc.Ctx.Set("pipeline", of)
		tc.Ctx.Set(pipeline.WorkflowEndKey, pipeline.WorkflowEnd{Store: env.store, Publisher: env.scheduler})
		start(keys)(tc.Ctx)
		return tc.Recorder
	}
	made := func(rec *httptest.ResponseRecorder) (p *model.Pipeline) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
		p, err := env.store.GetPipeline(p.ID)
		require.NoError(t, err)
		return p
	}
	of = made(send(CreatePipeline, "", "", `{"branch":"main"}`))
	workflows, err := env.store.WorkflowGetTree(of)
	require.NoError(t, err)
	workflows[0].State = model.StatusFailure
	require.NoError(t, env.store.WorkflowUpdate(workflows[0]))

	// a restart waits for its turn to build the config, and is told when to ask again
	was := restartWait
	restartWait = time.Millisecond
	release, err := acquireConfigBuild(t.Context(), configBuildsV2, time.Minute)
	require.NoError(t, err)
	refused := send(PostPipelineRestartFailed, "busy", "", "")
	release()
	restartWait = was
	assert.Equal(t, http.StatusTooManyRequests, refused.Code, refused.Body.String())
	assert.Equal(t, "5", refused.Header().Get("Retry-After"))

	for name, tt := range map[string]struct {
		start             func(IdempotencyKeys) gin.HandlerFunc
		query, body       string
		otherQ, otherBody string
	}{
		"create":         {CreatePipeline, "", `{"branch":"main","variables":{"A":"1","B":"2"}}`, "", `{"branch":"main"}`},
		"restart":        {PostPipeline, "A=1&B=2", "", "A=2&B=2", ""},
		"restart failed": {PostPipelineRestartFailed, "A=1", "", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			first := send(tt.start, name, tt.query, tt.body)
			p := made(first)
			assert.Empty(t, first.Header().Get("Idempotent-Replayed"))
			keys = NewIdempotencyKeys()
			again := send(tt.start, name, tt.query, tt.body)
			assert.Equal(t, p.ID, made(again).ID)
			assert.Equal(t, "true", again.Header().Get("Idempotent-Replayed"))
			assert.JSONEq(t, first.Body.String(), again.Body.String())
			assert.Equal(t, http.StatusConflict, send(tt.start, name, tt.otherQ, tt.otherBody).Code)
			assert.NotEqual(t, made(send(PostPipeline, "", "", "")).ID, made(send(PostPipeline, "", "", "")).ID)
			assert.Equal(t, http.StatusBadRequest, send(tt.start, strings.Repeat("k", idempotencyKeyMaxLen+1), tt.query, tt.body).Code)
		})
	}
}

// A branch that cannot be read is told with the reason.
func TestCreatePipelineOfNoBranch(t *testing.T) {
	env := newRunEnv(t)
	for err, want := range map[error]int{
		forge_types.ErrBranchNotFound:  http.StatusBadRequest,
		errors.New("connection reset"): http.StatusServiceUnavailable,
	} {
		env.headErr = err
		tc := newTestContext(t, env.store)
		withUser(env.user)(tc)
		withRepo(env.mine, &model.Perm{Push: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"branch":"main"}`))
		CreatePipeline(NewIdempotencyKeys())(tc.Ctx)
		assert.Equal(t, want, tc.Recorder.Code)
		assert.Contains(t, tc.Recorder.Body.String(), "branch")
	}
}

// unreadStore cannot read a pipeline.
type unreadStore struct{ store.Store }

func (unreadStore) GetPipeline(int64) (*model.Pipeline, error) {
	return nil, errors.New("the database is away")
}

// unknownStore loses the answer to what it stores, and tells nothing of it after.
type unknownStore struct {
	store.Store
	lost bool
}

func (s *unknownStore) CreatePipeline(*model.Pipeline, ...*model.Step) error {
	s.lost = true
	return errors.New("the connection was lost")
}

func (s *unknownStore) RequestKeyFind(hash string) (*model.RequestKey, error) {
	if s.lost {
		return nil, errors.New("the connection was lost")
	}
	return s.Store.RequestKeyFind(hash)
}

// A pipeline that is or may be there but cannot be read is no failure to start: the
// answer is one to ask again after.
func TestStartV1Unread(t *testing.T) {
	env := newRunEnv(t)
	keys := NewIdempotencyKeys()
	send := func(s store.Store, key string) *httptest.ResponseRecorder {
		tc := newTestContext(t, s)
		withUser(env.user)(tc)
		withRepo(env.mine, &model.Perm{Push: true})(tc)
		tc.Ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"branch":"main"}`))
		tc.Ctx.Request.Header.Set(IdempotencyKeyHeader, key)
		CreatePipeline(keys)(tc.Ctx)
		return tc.Recorder
	}
	assert.Equal(t, http.StatusGatewayTimeout, send(unreadStore{env.store}, "k").Code)
	again := send(env.store, "k")
	assert.Equal(t, http.StatusOK, again.Code)
	assert.Equal(t, "true", again.Header().Get("Idempotent-Replayed"))

	unknown := send(&unknownStore{Store: env.store}, "l")
	assert.Equal(t, http.StatusGatewayTimeout, unknown.Code)
	assert.Contains(t, unknown.Body.String(), "not known whether it started")
}

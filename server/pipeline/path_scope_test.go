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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestScopesPaths(t *testing.T) {
	repo := &model.Repo{Branch: "main"}
	assert.True(t, scopesPaths(repo, &model.Pipeline{Event: model.EventPush, Branch: "main"}))
	assert.False(t, scopesPaths(repo, &model.Pipeline{Event: model.EventPush, Branch: "next"}))
	assert.False(t, scopesPaths(repo, &model.Pipeline{Event: model.EventCron, Branch: "main"}))
	assert.False(t, scopesPaths(repo, &model.Pipeline{Event: model.EventPull, Branch: "main"}), "into it")
	assert.False(t, scopesPaths(&model.Repo{}, &model.Pipeline{Event: model.EventPush}))
}

func TestSettlePathScope(t *testing.T) {
	repo := &model.Repo{ID: 1, Branch: "main"}
	red := &model.Pipeline{ID: 11, Number: 1, Status: model.StatusFailure, ChangedFiles: []string{"a"}, PathScope: &model.PathScope{}}
	s := store_mocks.NewMockStore(t)
	s.On("PushesBefore", repo, int64(12), model.MaxOpenPushes+1).Return([]*model.Pipeline{red}, nil)
	s.On("PushesChanges", int64(1), []int64{1}).Return([]*model.Pipeline{red}, nil)
	s.On("PipelinePathScopeUpdate", mock.Anything).Return(nil).Once()
	p := &model.Pipeline{ID: 12, RepoID: 1, Number: 2, Event: model.EventPush, PathScope: &model.PathScope{}}
	require.NoError(t, settlePathScope(s, repo, p))
	assert.Equal(t, &model.PathScope{Since: []int64{1}}, p.PathScope)
	assert.Equal(t, []string{"a"}, p.OpenPushes.ChangedFiles)

	// no fewer run for a scope that cannot be stored
	s.On("PipelinePathScopeUpdate", mock.Anything).Return(errors.New("away")).Once()
	p.PathScope, p.OpenPushes = &model.PathScope{}, nil
	require.ErrorContains(t, settlePathScope(s, repo, p), "away")
}

func TestLoadOpenPushes(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	scope := &model.PathScope{Since: []int64{1, 2}}
	s.On("PushesChanges", int64(1), []int64{1, 2}).Return([]*model.Pipeline{{Number: 2, ChangedFiles: []string{"a"}}}, nil)
	p := &model.Pipeline{RepoID: 1, Number: 3, Event: model.EventPush, PathScope: scope}
	require.NoError(t, LoadOpenPushes(s, p))
	assert.Equal(t, &model.OpenPushes{Everything: true}, p.OpenPushes, "one was deleted")
	assert.Equal(t, model.PathsFilesUnknown, p.PathScope.Everything)
	assert.Equal(t, []int64{1, 2}, scope.Since, "the one given is not changed")

	deployed := &model.Pipeline{RepoID: 1, Number: 3, Event: model.EventDeploy, PathScope: scope}
	require.NoError(t, LoadOpenPushes(s, deployed))
	assert.Nil(t, deployed.OpenPushes)
	assert.Nil(t, restartedScope(deployed), "a deployment passes for no push")
}

func TestRestartedScope(t *testing.T) {
	first := &model.Pipeline{Number: 3, PathScope: &model.PathScope{Since: []int64{2}}}
	restarted := &model.Pipeline{Number: 5, PathScope: restartedScope(first)}
	assert.Equal(t, &model.PathScope{Push: 3, Since: []int64{2}}, restarted.PathScope)
	assert.Equal(t, int64(3), restartedScope(restarted).Push, "of the push, not of the restart")
	assert.Zero(t, first.PathScope.Push)
}

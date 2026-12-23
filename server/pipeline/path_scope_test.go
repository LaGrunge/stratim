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
	green := &model.Pipeline{Number: 1, Commit: "a", Status: model.StatusSuccess, PathScope: &model.PathScope{}}
	red := &model.Pipeline{Number: 2, Commit: "b", Status: model.StatusFailure, ChangedFiles: []string{"a"}, PathScope: &model.PathScope{Before: "a"}}
	skipped := &model.UnrunPush{ID: 7, Commit: "c", Before: "b", ChangedFiles: []string{"b"}}
	p := &model.Pipeline{ID: 12, RepoID: 1, Number: 3, Event: model.EventPush, Before: "c"}
	s := store_mocks.NewMockStore(t)
	s.On("PushesBefore", repo, p, model.MaxOpenPushes+1).Return([]*model.Pipeline{red, green}, nil)
	s.On("UnrunPushes", repo).Return([]*model.UnrunPush{skipped}, nil)
	s.On("PushesChanges", int64(1), []int64{2}).Return([]*model.Pipeline{red}, nil)
	s.On("UnrunPushesByID", []int64{7}).Return([]*model.UnrunPush{skipped}, nil)
	s.On("PipelinePathScopeUpdate", mock.Anything).Return(nil).Once()
	p.PathScope = unsettledScope(p)
	assert.Equal(t, model.PathsFilesUnknown, p.PathScope.Everything, "a restart of one never settled runs everything")
	require.NoError(t, settlePathScope(s, repo, p))
	assert.Equal(t, &model.PathScope{Before: "c", Since: []int64{2}, Unrun: []int64{7}}, p.PathScope)
	assert.Equal(t, []string{"a", "b"}, p.OpenPushes.ChangedFiles)

	// no fewer run for a scope that cannot be stored
	s.On("PipelinePathScopeUpdate", mock.Anything).Return(errors.New("away")).Once()
	p.PathScope, p.OpenPushes = unsettledScope(p), nil
	require.ErrorContains(t, settlePathScope(s, repo, p), "away")
}

func TestLoadOpenPushes(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	scope := &model.PathScope{Since: []int64{1, 2}}
	s.On("PushesChanges", int64(1), []int64{1, 2}).Return([]*model.Pipeline{{Number: 2, ChangedFiles: []string{"a"}}}, nil)
	s.On("UnrunPushesByID", mock.Anything).Return(nil, nil)
	p := &model.Pipeline{RepoID: 1, Number: 3, Event: model.EventPush, PathScope: scope}
	require.NoError(t, LoadOpenPushes(s, p))
	assert.Equal(t, &model.OpenPushes{Everything: true}, p.OpenPushes, "one was deleted")
	assert.Equal(t, model.PathsFilesUnknown, p.PathScope.Everything)
	assert.Equal(t, []int64{1, 2}, scope.Since, "the one given is not changed")

	deployed := &model.Pipeline{RepoID: 1, Number: 3, Event: model.EventDeploy, PathScope: scope}
	require.NoError(t, LoadOpenPushes(s, deployed))
	assert.Nil(t, deployed.OpenPushes)
	assert.Nil(t, deployed.PathScope, "a deployment passes for no push")
}

func TestKeepUnrun(t *testing.T) {
	repo := &model.Repo{ID: 1, Branch: "main"}
	s := store_mocks.NewMockStore(t)
	keepUnrun(s, repo, &model.Pipeline{Event: model.EventPush, Branch: "next"}, false) // not of the default branch
	s.On("UnrunPushCreate", &model.UnrunPush{
		RepoID: 1, Branch: "main", Commit: "b", Before: "a", FilesUnknown: true, ChangedFiles: []string{"a.go"}, Message: "m",
	}).Return(errors.New("away")).Once()
	keepUnrun(s, repo, &model.Pipeline{
		Event: model.EventPush, Branch: "main", Commit: "b", Before: "a", FilesUnknown: true, ChangedFiles: []string{"a.go"}, Message: "m",
	}, false)
}

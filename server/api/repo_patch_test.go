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
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// TestPatchRepoCancelPreviousDefaultBranch: it is changed when given, and left
// by a patch of something else.
func TestPatchRepoCancelPreviousDefaultBranch(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	patch := func(in map[string]any) bool {
		tc := newTestContext(t, s)
		withUser(user)(tc)
		withRepo(repo, &model.Perm{Admin: true})(tc)
		withRequest(http.MethodPatch, in)(tc)
		PatchRepo(tc.Ctx)
		require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())
		is, err := store.SettingsOf(s, repo)
		require.NoError(t, err)
		return model.CancelPreviousMain.In(is)
	}
	assert.False(t, patch(map[string]any{"cancel_previous_pipeline_events": []string{"push"}}), "push in the list is no wish for it")
	assert.True(t, patch(map[string]any{"cancel_previous_default_branch": true}))
	assert.True(t, patch(map[string]any{"allow_pr": true}))
	assert.False(t, patch(map[string]any{"cancel_previous_default_branch": false}))
}

// TestPatchRepoChosen: who sees the repo and whose pipelines wait are as they were sent,
// though the same held already, when the forge has another later.
func TestPatchRepoChosen(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	repo.IsSCMPrivate, repo.ForgeVisibility = true, model.VisibilityPrivate
	require.NoError(t, s.UpdateRepo(repo))
	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{Admin: true})(tc)
	withRequest(http.MethodPatch, map[string]any{"visibility": "private", "require_approval": "forks"})(tc)
	PatchRepo(tc.Ctx)
	require.Equal(t, http.StatusOK, tc.Recorder.Code, tc.Recorder.Body.String())

	stored, err := s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"visibility":"private","approval.required_for":"forks"}`, stored.Settings)
	stored.IsSCMPrivate, stored.ForgeVisibility = false, model.VisibilityPublic
	require.NoError(t, s.UpdateRepo(stored))
	stored, err = s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, model.VisibilityPrivate, stored.Visibility())
}

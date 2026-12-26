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
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// changeRepo changes the settings of the repo as an admin of it.
func changeRepo(t *testing.T, s store.Store, user *model.User, repo *model.Repo, settings model.SettingsPatch) {
	t.Helper()
	tc := newTestContext(t, s)
	withUser(user)(tc)
	withRepo(repo, &model.Perm{Admin: true})(tc)
	_, _, err := changeSettings(tc.Ctx, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName, &SettingsChange{Settings: settings})
	require.NoError(t, err)
}

// TestCancelPreviousDefaultBranch: it is changed when given, and left by a change of
// something else.
func TestCancelPreviousDefaultBranch(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	change := func(settings model.SettingsPatch) bool {
		changeRepo(t, s, user, repo, settings)
		is, err := store.SettingsOf(s, repo)
		require.NoError(t, err)
		return model.CancelPreviousMain.In(is)
	}
	assert.False(t, change(model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventPush})), "push in the list is no wish for it")
	assert.True(t, change(model.CancelPreviousMain.Patch(true)))
	assert.True(t, change(model.AcceptPulls.Patch(true)))
	assert.False(t, change(model.CancelPreviousMain.Patch(false)))
}

// TestRepoSettingsChosen: who sees the repo and whose pipelines wait are as they were sent,
// though the same held already, when the forge has another later.
func TestRepoSettingsChosen(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	repo.IsSCMPrivate, repo.ForgeVisibility = true, model.VisibilityPrivate
	require.NoError(t, s.UpdateRepo(repo))
	settings := model.Visibility.Patch(model.VisibilityPrivate)
	maps.Copy(settings, model.ApprovalRequiredFor.Patch(model.RequireApprovalForks))
	changeRepo(t, s, user, repo, settings)

	stored, err := s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"visibility":"private","approval.required_for":"forks"}`, stored.Settings)
	stored.IsSCMPrivate, stored.ForgeVisibility = false, model.VisibilityPublic
	require.NoError(t, s.UpdateRepo(stored))
	stored, err = s.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.Equal(t, model.VisibilityPrivate, stored.Visibility())
}

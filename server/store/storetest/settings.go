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

// Package storetest has what tests of other packages do to a store.
package storetest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// SetSettings has the repo set the settings, as its admin would.
func SetSettings(t testing.TB, s store.Store, repo *model.Repo, patches ...model.SettingsPatch) {
	t.Helper()
	for _, patch := range patches {
		_, _, err := s.SettingsPatch(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, patch, "", false, model.ChangedBy{})
		require.NoError(t, err, "set %s", patch)
	}
	stored, err := s.GetRepo(repo.ID)
	require.NoError(t, err)
	repo.Settings = stored.Settings
}

// SetPlace writes the owner, the name and the organization the repo has, which is made if
// there is none of the ID.
func SetPlace(t testing.TB, s store.Store, repo *model.Repo) {
	t.Helper()
	if _, err := s.OrgGet(repo.OrgID); repo.OrgID != 0 && errors.Is(err, types.ErrRecordNotExist) {
		require.NoError(t, s.OrgCreate(&model.Org{ID: repo.OrgID, ForgeID: repo.ForgeID, Name: fmt.Sprint("org-", repo.OrgID)}))
	}
	to := model.RepoPlace{Owner: repo.Owner, Name: repo.Name, FullName: repo.FullName, OrgID: repo.OrgID}
	require.NoError(t, s.RepoMove(repo.ID, to, model.ByServer))
}

// InForce are the settings that hold of a repo that sets those given, for tests
// without a store.
func InForce(t testing.TB, patches ...model.SettingsPatch) model.SettingsInForce {
	t.Helper()
	var stored string
	var err error
	for _, patch := range patches {
		stored, err = patch.Apply(stored)
		require.NoError(t, err)
	}
	is, err := model.ReadSettings(model.SettingsRepo, stored)
	require.NoError(t, err)
	return model.ResolveSettings([]model.LevelSettings{{Level: model.SettingsRepo, Settings: is}})
}

// MockSettings has every repo of the mocked store set the settings.
func MockSettings(t testing.TB, s *store_mocks.MockStore, patches ...model.SettingsPatch) {
	t.Helper()
	is := InForce(t, patches...)
	s.On("RepoSettings", mock.Anything).Return(func(repoIDs ...int64) (map[int64]model.SettingsInForce, error) {
		all := make(map[int64]model.SettingsInForce)
		for _, id := range repoIDs {
			all[id] = is
		}
		return all, nil
	}).Maybe()
}

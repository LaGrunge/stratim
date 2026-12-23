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
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func reviewPatch(value string) model.SettingsPatch {
	return model.SettingsPatch{model.SettingReviewBeforeMerge: []byte(value)}
}

func TestSettings(t *testing.T) {
	store, repo := newPullStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, store.OrgCreate(org))
	repo.OrgID = org.ID
	require.NoError(t, store.UpdateRepo(repo))
	of := func(level model.SettingsLevel, id int64) model.SettingsOf {
		return model.SettingsOf{Level: level, ID: id}
	}
	ofRepo, ofOrg, ofServer := of(model.SettingsRepo, repo.ID), of(model.SettingsOrg, org.ID), of(model.SettingsServer, 0)
	rules := func(of model.SettingsOf) (rules []string) {
		levels, err := store.Settings(of)
		require.NoError(t, err)
		for _, l := range levels {
			rules = append(rules, string(l.Level)+" "+string(l.ReviewBeforeMerge))
		}
		return rules
	}
	assert.Equal(t, []string{"repo ", "org ", "server "}, rules(ofRepo))

	for _, of := range []model.SettingsOf{ofServer, ofOrg, ofRepo} {
		require.NoError(t, store.SettingsPatch(of, reviewPatch(`"not_required"`)))
		require.NoError(t, store.SettingsPatch(of, reviewPatch(`"not_required"`)), "again")
	}
	require.NoError(t, store.SettingsPatch(ofOrg, reviewPatch(`"required"`)))
	assert.Equal(t, []string{"repo not_required", "org required", "server not_required"}, rules(ofRepo))
	assert.Equal(t, []string{"org required", "server not_required"}, rules(ofOrg))
	assert.Equal(t, []string{"server not_required"}, rules(ofServer))

	// what was loaded before writes no older settings back
	require.NoError(t, store.UpdateRepo(repo))
	require.NoError(t, store.OrgUpdate(org))
	assert.Equal(t, []string{"repo not_required", "org required", "server not_required"}, rules(ofRepo))

	require.NoError(t, store.SettingsPatch(ofRepo, reviewPatch("null")))
	is, err := store.PullSettings(repo)
	require.NoError(t, err)
	assert.Equal(t, model.ReviewRequired, is.ReviewBeforeMerge, "of its organization")

	for _, gone := range []model.SettingsOf{of(model.SettingsRepo, 1000), of(model.SettingsOrg, 1000)} {
		_, err := store.Settings(gone)
		require.ErrorIs(t, err, types.ErrRecordNotExist)
		require.ErrorIs(t, store.SettingsPatch(gone, reviewPatch("null")), types.ErrRecordNotExist)
	}
	require.Error(t, store.SettingsPatch(of("user", 1), reviewPatch("null")))

	// a repo whose organization is not known has those of the server
	another := newPullRepo(t, store, "b", true)
	assert.Equal(t, []string{"repo ", "org ", "server not_required"}, rules(of(model.SettingsRepo, another.ID)))
}

// TestSettingsOfNewer: what this server does not know, or cannot read, breaks no
// read of the repo, and stays as others are changed.
func TestSettingsOfNewer(t *testing.T) {
	store, repo := newPullStore(t)
	of := model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}
	put := func(stored any) {
		_, err := store.engine.Table("repos").Where("id = ?", repo.ID).Update(map[string]any{"settings": stored})
		require.NoError(t, err)
	}
	long := strings.Repeat("x", 3000)
	put(`{"new":["` + long + `"],"review_before_merge":7}`)
	_, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	is, err := store.PullSettings(repo)
	require.NoError(t, err)
	assert.Zero(t, is)
	require.NoError(t, store.SettingsPatch(of, reviewPatch(`"required"`)))
	got, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"new":["`+long+`"],"review_before_merge":"required"}`, got.Settings)

	put(nil) // as the column is of a repo stored before there was one
	_, err = store.GetRepo(repo.ID)
	require.NoError(t, err)
	require.NoError(t, store.SettingsPatch(of, reviewPatch(`"required"`)))
}

// TestSettingsAtOnce: of changes made at once none is lost.
func TestSettingsAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	for _, of := range []model.SettingsOf{{Level: model.SettingsRepo, ID: repo.ID}, {Level: model.SettingsServer}} {
		const n = 6
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for i := range n {
			wg.Go(func() {
				// keys no server knows: those are kept too
				errs <- store.SettingsPatch(of, model.SettingsPatch{fmt.Sprint("k", i): []byte("1")})
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		stored, err := store.ServerConfigGet(model.SettingsKey)
		if of.Level == model.SettingsRepo {
			var got *model.Repo
			got, err = store.GetRepo(repo.ID)
			stored = got.Settings
		}
		require.NoError(t, err)
		assert.JSONEq(t, `{"k0":1,"k1":1,"k2":1,"k3":1,"k4":1,"k5":1}`, stored)
	}
}

// TestPullApplySettings: a write is judged by the settings as they are then,
// whatever the repo it is given had.
func TestPullApplySettings(t *testing.T) {
	store, repo := newPullStore(t)
	_, err := savePull(store, repo, &model.Pull{Number: 7, State: model.PullOpen}, 0)
	require.NoError(t, err)
	judgedBy := func() (rule model.ReviewRule) {
		_, _, err := store.PullApply(repo, 7, 0, func(*model.Pull) bool { return false }, func(_ *model.Pull, around model.PullAround) bool {
			rule = around.Settings.ReviewBeforeMerge
			return false
		})
		require.NoError(t, err)
		return rule
	}
	assert.Empty(t, judgedBy())
	require.NoError(t, store.SettingsPatch(model.SettingsOf{Level: model.SettingsServer}, reviewPatch(`"not_required"`)))
	assert.Equal(t, model.ReviewNotRequired, judgedBy())
	require.NoError(t, store.SettingsPatch(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, reviewPatch(`"required"`)))
	assert.Equal(t, model.ReviewRequired, judgedBy())
}

// TestServerConfigGrows: a server of before, whose values were short, stores
// longer ones once its tables are synced.
func TestServerConfigGrows(t *testing.T) {
	store, _ := newPullStore(t)
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		t.Skip("its values have no length")
	}
	type ServerConfig struct {
		Key   string `xorm:"pk 'key'"`
		Value string `xorm:"value"`
	}
	require.NoError(t, store.engine.DropTables("server_configs"))
	require.NoError(t, store.engine.Table("server_configs").CreateTable(new(ServerConfig)))
	long := strings.Repeat("x", 1000)
	require.NoError(t, store.ServerConfigSet("before", "short"))
	require.Error(t, store.ServerConfigSet("k", long))
	require.NoError(t, store.engine.Sync(new(model.ServerConfig)))
	require.NoError(t, store.ServerConfigSet("k", long))
	for key, want := range map[string]string{"k": long, "before": "short"} {
		got, err := store.ServerConfigGet(key)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

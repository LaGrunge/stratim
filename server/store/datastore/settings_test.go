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
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func reviewPatch(value string) model.SettingsPatch {
	return model.SettingsPatch{model.ReviewBeforeMerge.Key(): []byte(value)}
}

// patchSettings changes them whatever is there.
func patchSettings(store *storage, of model.SettingsOf, patch model.SettingsPatch) error {
	_, _, err := store.SettingsPatch(of, patch, "", false, model.ChangedBy{})
	return err
}

func TestSettings(t *testing.T) {
	store, repo := newPullStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, store.OrgCreate(org))
	repo.OrgID = org.ID
	setOrg(t, store, repo)
	require.NoError(t, store.UpdateRepo(repo))
	of := func(level model.SettingsLevel, id int64) model.SettingsOf {
		return model.SettingsOf{Level: level, ID: id}
	}
	ofRepo, ofOrg := of(model.SettingsRepo, repo.ID), of(model.SettingsOrg, org.ID)
	rules := func(of model.SettingsOf) (rules []string) {
		levels, err := store.Settings(of)
		require.NoError(t, err)
		for _, l := range levels {
			rule := ""
			if own := model.ReviewBeforeMerge.Own(&l.Settings); own != nil {
				rule = string(*own)
			}
			rules = append(rules, string(l.Level)+" "+rule)
		}
		return rules
	}
	assert.Equal(t, []string{"repo ", "org ", "default "}, rules(ofRepo))

	for _, of := range []model.SettingsOf{ofOrg, ofRepo} {
		require.NoError(t, patchSettings(store, of, reviewPatch(`"not_required"`)))
		require.NoError(t, patchSettings(store, of, reviewPatch(`"not_required"`)), "again")
	}
	require.NoError(t, patchSettings(store, ofOrg, reviewPatch(`"required"`)))
	assert.Equal(t, []string{"repo not_required", "org required", "default "}, rules(ofRepo))
	assert.Equal(t, []string{"org required", "default "}, rules(ofOrg))

	// what was loaded before writes no older settings back
	require.NoError(t, store.UpdateRepo(repo))
	require.NoError(t, store.OrgUpdate(org))
	assert.Equal(t, []string{"repo not_required", "org required", "default "}, rules(ofRepo))

	require.NoError(t, patchSettings(store, ofRepo, reviewPatch("null")))
	is, err := store.PullSettings(repo)
	require.NoError(t, err)
	assert.Equal(t, model.ReviewRequired, model.ReviewBeforeMerge.In(is))
	assert.Equal(t, model.SettingsSource{Level: model.SettingsOrg, ID: org.ID, Name: "o"}, model.ReviewBeforeMerge.Is(is).From)

	for _, gone := range []model.SettingsOf{of(model.SettingsRepo, 1000), of(model.SettingsOrg, 1000)} {
		_, err := store.Settings(gone)
		require.ErrorIs(t, err, types.ErrRecordNotExist)
		require.ErrorIs(t, patchSettings(store, gone, reviewPatch("null")), types.ErrRecordNotExist)
	}
	require.Error(t, patchSettings(store, of("user", 1), reviewPatch("null")))

	// a repo whose organization is not known sets and inherits none
	another := newPullRepo(t, store, "b", true)
	assert.Equal(t, []string{"repo ", "org ", "default "}, rules(of(model.SettingsRepo, another.ID)))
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
	assert.Equal(t, model.SettingsDefault, model.ReviewBeforeMerge.Is(is).From.Level)
	require.NoError(t, patchSettings(store, of, reviewPatch(`"required"`)))
	got, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"new":["`+long+`"],"review_before_merge":"required"}`, got.Settings)

	put(nil) // as the column is of a repo stored before there was one
	_, err = store.GetRepo(repo.ID)
	require.NoError(t, err)
	require.NoError(t, patchSettings(store, of, reviewPatch(`"required"`)))
}

// TestSettingsAtOnce: of changes made at once none is lost.
func TestSettingsAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	of := model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}
	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			// keys no server knows: those are kept too
			errs <- patchSettings(store, of, model.SettingsPatch{fmt.Sprint("k", i): []byte("1")})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	got, err := store.GetRepo(repo.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"k0":1,"k1":1,"k2":1,"k3":1,"k4":1,"k5":1}`, got.Settings)
}

// TestPullApplySettings: a write is judged by the settings as they are then,
// whatever the repo it is given had.
func TestPullApplySettings(t *testing.T) {
	store, repo := newPullStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, store.OrgCreate(org))
	repo.OrgID = org.ID
	setOrg(t, store, repo)
	require.NoError(t, store.UpdateRepo(repo))
	_, err := savePull(store, repo, &model.Pull{Number: 7, State: model.PullOpen}, 0)
	require.NoError(t, err)
	judgedBy := func() (rule model.ReviewRule) {
		_, _, err := store.PullApply(repo, 7, 0, func(*model.Pull) bool { return false }, func(_ *model.Pull, around model.PullAround) bool {
			rule = model.ReviewBeforeMerge.In(around.Settings)
			return false
		})
		require.NoError(t, err)
		return rule
	}
	assert.Equal(t, model.ReviewRequired, judgedBy())
	require.NoError(t, patchSettings(store, model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}, reviewPatch(`"not_required"`)))
	assert.Equal(t, model.ReviewNotRequired, judgedBy())
	require.NoError(t, patchSettings(store, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, reviewPatch(`"required"`)))
	assert.Equal(t, model.ReviewRequired, judgedBy())
}

// TestSettingsUnreadableTold: a value that cannot be read is not lost in silence,
// nor told at every write of a pull request.
func TestSettingsUnreadableTold(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Org))
	defer closer()
	org := &model.Org{Name: "o", Settings: `{"review_before_merge":"by_two","new":1}`}
	require.NoError(t, store.OrgCreate(org))
	_, err := store.engine.ID(org.ID).Cols("settings").Update(org)
	require.NoError(t, err)

	var told bytes.Buffer
	before := log.Logger
	log.Logger = zerolog.New(&told)
	defer func() { log.Logger = before }()
	skippedSettings.Clear()
	for range 3 {
		levels, err := store.Settings(model.SettingsOf{Level: model.SettingsOrg, ID: org.ID})
		require.NoError(t, err)
		assert.Nil(t, model.ReviewBeforeMerge.Own(&levels[0].Settings))
	}
	assert.Equal(t, 1, strings.Count(told.String(), "\n"), told.String())
	assert.Contains(t, told.String(), "review_before_merge")
	assert.Contains(t, told.String(), `"name":"o"`)
}

// TestPullSettingsWait: once PullSettings tells the settings, every write of a pull
// request that took older ones is done, so that a read of the rows after it misses
// none.
func TestPullSettingsWait(t *testing.T) {
	store, repo := newPullStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, store.OrgCreate(org))
	repo.OrgID = org.ID
	setOrg(t, store, repo)
	require.NoError(t, store.UpdateRepo(repo))

	settling, release, wrote := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	go func() {
		_, _, err := store.PullApply(repo, 1, 0, func(row *model.Pull) bool {
			row.State = model.PullOpen
			return true
		}, func(row *model.Pull, around model.PullAround) bool {
			row.Title = string(model.ReviewBeforeMerge.In(around.Settings))
			once.Do(func() { close(settling) })
			<-release
			return true
		})
		wrote <- err
	}()
	<-settling

	type read struct {
		rule model.ReviewRule
		rows []*model.Pull
		err  error
	}
	done := make(chan read, 1)
	go func() {
		var got read
		if got.err = patchSettings(store, model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}, reviewPatch(`"not_required"`)); got.err == nil {
			var is model.SettingsInForce
			if is, got.err = store.PullSettings(repo); got.err == nil {
				got.rule = model.ReviewBeforeMerge.In(is)
				got.rows, got.err = store.PullsOpen(repo.ID)
			}
		}
		done <- got
	}()
	select {
	case got := <-done:
		done <- got // it did not wait: what it read tells
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-wrote)
	got := <-done
	require.NoError(t, got.err)
	assert.Equal(t, model.ReviewNotRequired, got.rule)
	require.Len(t, got.rows, 1, "the write was over")
	assert.Equal(t, string(model.ReviewRequired), got.rows[0].Title, "by the older settings")
}

// TestRepoSettings: of many repos as of one, whatever they are of.
func TestRepoSettings(t *testing.T) {
	store, repo := newPullStore(t)
	org := &model.Org{Name: "o", ForgeID: 1}
	require.NoError(t, store.OrgCreate(org))
	repo.OrgID = org.ID
	setOrg(t, store, repo)
	require.NoError(t, store.UpdateRepo(repo))
	sets, alone := newPullRepo(t, store, "b", true), newPullRepo(t, store, "c", true)
	sets.OrgID = org.ID
	setOrg(t, store, sets)
	require.NoError(t, store.UpdateRepo(sets))
	require.NoError(t, patchSettings(store, model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}, model.SettingsPatch{
		model.SettingTrackers: []byte(`{"ABC":{"url":"https://a.b/{key}"}}`),
	}))
	require.NoError(t, patchSettings(store, model.SettingsOf{Level: model.SettingsRepo, ID: sets.ID}, model.SettingsPatch{
		model.SettingTrackers: []byte(`{"ABC":{"off":true}}`), model.ReviewBeforeMerge.Key(): []byte(`"not_required"`),
	}))

	all, err := store.RepoSettings(repo.ID, sets.ID, alone.ID, 1000)
	require.NoError(t, err)
	require.Len(t, all, 3)
	for _, r := range []*model.Repo{repo, sets, alone} {
		one, err := store.PullSettings(r)
		require.NoError(t, err)
		assert.Equal(t, one, all[r.ID], r.FullName)
	}
	assert.Equal(t, "https://a.b/{key}", all[repo.ID].Trackers["ABC"].Value.URL)
	assert.True(t, all[sets.ID].Trackers["ABC"].Value.Off)
	assert.Empty(t, all[alone.ID].Trackers)
	all, err = store.RepoSettings()
	require.NoError(t, err)
	assert.Empty(t, all)
}

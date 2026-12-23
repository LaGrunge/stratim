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
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// closedForge is a forge that lists the pull requests that ended.
type closedForge struct {
	*mocks.MockForge
	*mocks.MockPullRequestClosedLister
}

func TestPeopleV2(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	const day = 24 * 60 * 60
	number := int64(0)
	insert := func(repo *model.Repo, login, avatar string, at int64) {
		number++
		_, _, err := env.store.PullApply(repo, number, 0, func(row *model.Pull) bool {
			row.State, row.Author, row.AuthorAvatar, row.CreatedAt = model.PullMerged, login, avatar, at
			return true
		}, nil)
		require.NoError(t, err)
	}
	insert(env.mine, "Zoe", "old", now-10*day)
	insert(env.open, "zoe", "new", now-day)
	insert(env.mine, "anna", "", now-80*day)
	insert(env.mine, "gone", "", now-91*day)
	insert(env.theirs, "secret", "", now)
	sync, err := env.store.PullSyncBegin(env.mine)
	require.NoError(t, err)
	sync.SeededAt, sync.ListSyncedAt = 1, now
	_, err = env.store.PullSyncSave(env.mine, sync)
	require.NoError(t, err)

	path := "/api/v2/people?repo=me/mine&repo=other/open"
	list := fetchJSON[view.PeopleList](t, env, path)
	assert.Equal(t, []view.PersonView{{Login: "anna", ForgeID: env.mine.ForgeID}, {Login: "zoe", ForgeID: env.mine.ForgeID, Avatar: "new"}}, list.Items,
		"each once, as they last took part, none of before the window")
	assert.Equal(t, []view.RepoError{{Repo: "other/open", Code: "warming"}}, list.Errors, "never read")
	since, err := time.Parse(time.RFC3339, list.Since)
	require.NoError(t, err)
	assert.InDelta(t, now-90*day, since.Unix(), 60)

	resp := env.fetch(t, path)
	resp.Body.Close()
	header := http.Header{"X-Test-User": {"1"}, "If-None-Match": {resp.Header.Get("ETag")}}
	status, _ := env.call(t, http.MethodGet, path, header, nil)
	assert.Equal(t, http.StatusNotModified, status)

	codes := func(path string) (codes []string) {
		t.Helper()
		for _, e := range fetchJSON[view.PeopleList](t, env, path).Errors {
			assert.NotEqual(t, env.theirs.FullName, e.Repo, "one the user may not read")
			codes = append(codes, e.Repo+" "+e.Code)
		}
		return codes
	}
	const mine = "/api/v2/people?repo=me/mine"
	assert.Empty(t, codes(mine), "its forge does not list those that ended")
	env.views.ForgeOf = func(*model.Repo) (forge.Forge, error) {
		return closedForge{mocks.NewMockForge(t), mocks.NewMockPullRequestClosedLister(t)}, nil
	}
	assert.Equal(t, []string{"me/mine history_reading"}, codes(mine))
	require.NoError(t, env.store.PullHistorySyncSave(env.mine, &model.PullHistorySync{ListedAt: now}))
	assert.Equal(t, []string{"me/mine history_reading"}, codes(mine), "listed, their reviews not read")
	require.NoError(t, env.store.PullHistorySyncSave(env.mine, &model.PullHistorySync{ListedAt: now, ReadAt: now}))
	assert.Empty(t, codes(mine))
	assert.Equal(t, []string{"other/open warming"}, codes(path))
	assert.Empty(t, codes("/api/v2/people"), "of the others nothing, also not that they were never read")
	sync.ResumedAt = now + 1
	_, err = env.store.PullSyncSave(env.mine, sync)
	require.NoError(t, err)
	assert.Equal(t, []string{"me/mine history_reading"}, codes(mine), "not read for long")
	sync.ResumedAt = 0
	_, err = env.store.PullSyncSave(env.mine, sync)
	require.NoError(t, err)

	// as the list of the pull requests tells it
	_, _, err = env.store.PullApply(env.mine, 100, 0, func(row *model.Pull) bool {
		row.State, row.Author, row.CreatedAt, row.ForgeUpdatedAt = model.PullOpen, "anna", now-2*day, now-day
		return true
	}, nil)
	require.NoError(t, err)
	require.NoError(t, env.store.PullReviewAsk(env.mine.ID, now-day))
	stale := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine").Errors
	require.Len(t, stale, 1)
	assert.Equal(t, []string{"me/mine reviews_stale"}, codes(mine))
	assert.Equal(t, "reviews_stale", stale[0].Code)

	list = fetchJSON[view.PeopleList](t, env, mine+"&repo="+strconv.FormatInt(env.mine.ID, 10))
	assert.Len(t, list.Errors, 1, "one repo by name and by id")
	all := fetchJSON[view.PeopleList](t, env, "/api/v2/people")
	assert.Equal(t, all.Items, fetchJSON[view.PeopleList](t, env, "/api/v2/people?repo=").Items, "as not given")

	for _, ref := range []string{"other/theirs", "no/such"} {
		resp := env.fetch(t, "/api/v2/people?repo="+ref)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, ref)
	}
	for _, p := range fetchJSON[view.PeopleList](t, env, "/api/v2/people").Items {
		assert.NotEqual(t, "secret", p.Login, "of a repo the user may not read")
	}
}

// TestPeopleOfForges: the same login of two forges is of two people.
func TestPeopleOfForges(t *testing.T) {
	env := newEventsV2Env(t)
	env.open.ForgeID = env.mine.ForgeID + 1
	require.NoError(t, env.store.UpdateRepo(env.open))
	now := time.Now().Unix()
	for _, repo := range []*model.Repo{env.open, env.mine} {
		_, _, err := env.store.PullApply(repo, 1, 0, func(row *model.Pull) bool {
			row.State, row.Author, row.AuthorAvatar, row.CreatedAt = model.PullMerged, "anna", repo.Name, now
			return true
		}, nil)
		require.NoError(t, err)
	}
	assert.Equal(t, []view.PersonView{
		{Login: "anna", ForgeID: env.mine.ForgeID, Avatar: "mine"}, {Login: "anna", ForgeID: env.open.ForgeID, Avatar: "open"},
	}, fetchJSON[view.PeopleList](t, env, "/api/v2/people?repo=me/mine&repo=other/open").Items)
}

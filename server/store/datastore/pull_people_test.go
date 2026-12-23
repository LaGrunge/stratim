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
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestPullPeople: who takes part in a pull request is kept with its row.
func TestPullPeople(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	const day = model.PullPersonStep
	write := func(repo *model.Repo, number int64, change func(*model.Pull)) {
		t.Helper()
		_, _, err := store.PullApply(repo, number, 0, func(row *model.Pull) bool {
			change(row)
			return true
		}, nil)
		require.NoError(t, err)
	}
	people := func(since int64, repos ...int64) map[string]int64 {
		t.Helper()
		found, err := store.PullPeople(repos, since)
		require.NoError(t, err)
		last := make(map[string]int64)
		for _, p := range found {
			last[p.Login] = p.LastAt
		}
		return last
	}
	write(repo, 1, func(row *model.Pull) {
		row.State, row.Author, row.AuthorAvatar, row.CreatedAt = model.PullOpen, "Anna", "a", 10*day
		row.Reviewers = []model.PullReviewer{
			{Login: "boris", RequestedAt: 11 * day, ReviewedAt: 12 * day},
			{Login: "asked", Requested: true},
			{Login: "o/team", Team: true, Requested: true},
			{Login: "spoke", UnansweredSince: 11 * day},
			{Login: "helper[bot]", ReviewedAt: 11 * day},
		}
	})
	assert.Equal(t, map[string]int64{"Anna": 10 * day, "boris": 12 * day, "asked": 10 * day}, people(0, repo.ID))
	assert.Equal(t, map[string]int64{"boris": 12 * day}, people(11*day, repo.ID))

	write(repo, 2, func(row *model.Pull) {
		row.State, row.Author, row.CreatedAt = model.PullMerged, "anna", 11*day-1
	})
	assert.EqualValues(t, 10*day, people(0, repo.ID)["Anna"], "not written for less than a day")
	write(repo, 2, func(row *model.Pull) { row.LastAuthorAt = 11 * day })
	assert.Equal(t, map[string]int64{"anna": 11 * day, "boris": 12 * day, "asked": 10 * day}, people(0, repo.ID),
		"one account in any case of its letters")
	found, err := store.PullPeople([]int64{repo.ID}, 0)
	require.NoError(t, err)
	assert.Equal(t, "a", found[0].Avatar, "kept when not told")

	write(repo, 3, func(row *model.Pull) { row.Author, row.CreatedAt = "boris", day })
	assert.EqualValues(t, 12*day, people(0, repo.ID)["boris"], "never earlier than it was")
	write(repo, 4, func(row *model.Pull) { row.Author, row.AuthorBot, row.CreatedAt = "robot", true, 20*day })
	write(other, 1, func(row *model.Pull) { row.Author, row.CreatedAt = "else", 20*day })
	assert.NotContains(t, people(0, repo.ID), "robot")
	assert.NotContains(t, people(0, repo.ID), "else")
	assert.Contains(t, people(0, repo.ID, other.ID), "else")
	assert.Empty(t, people(0))

	write(repo, 5, func(row *model.Pull) { row.Author, row.CreatedAt = "Copilot", 20*day })
	require.Contains(t, people(0, repo.ID), "Copilot")
	write(repo, 5, func(row *model.Pull) { row.AuthorBot = true })
	assert.NotContains(t, people(0, repo.ID), "Copilot", "its forge told it is a bot")
}

// TestPullPeopleOfAnyLogin: whatever the collation of the database takes for the
// same, two logins are two people, and none makes the write of its pull request
// fail.
func TestPullPeopleOfAnyLogin(t *testing.T) {
	store, repo := newPullStore(t)
	logins := []string{
		"ann", "ànn", "ann ", "an\u0131", "ani", "\u0130ann", "strasse", "straße", "李", "a%b", "a_b", "ａnn",
		strings.Repeat("и", 200), strings.Repeat("и", 199) + "й",
	}
	for i, login := range append(slices.Clone(logins), "ANN", strings.Repeat("x", 256)) {
		_, _, err := store.PullApply(repo, int64(i+1), 0, func(row *model.Pull) bool {
			row.State, row.Reviewers = model.PullOpen, []model.PullReviewer{{Login: login, ReviewedAt: 5}}
			return true
		}, nil)
		require.NoError(t, err, login)
	}
	found, err := store.PullPeople([]int64{repo.ID}, 0)
	require.NoError(t, err)
	var kept []string
	for _, p := range found {
		kept = append(kept, p.Login)
	}
	assert.ElementsMatch(t, logins, kept)
}

func TestPullSyncs(t *testing.T) {
	store, repo := newPullStore(t)
	other := newPullRepo(t, store, "b", true)
	_, err := store.PullSyncSave(repo, &model.PullSync{SeededAt: 5})
	require.NoError(t, err)
	syncs, err := store.PullSyncs([]int64{repo.ID, other.ID})
	require.NoError(t, err)
	require.Len(t, syncs, 1)
	assert.EqualValues(t, 5, syncs[0].SeededAt)
	syncs, err = store.PullSyncs(nil)
	require.NoError(t, err)
	assert.Empty(t, syncs)
}

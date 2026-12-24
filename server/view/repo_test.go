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

package view

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

func TestRepos(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(t, s.CreateUser(user))
	repo := func(name string, visibility model.RepoVisibility, pull bool) *model.Repo {
		r := &model.Repo{
			UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name,
			IsActive: true, ForgeVisibility: visibility, Branch: "main",
		}
		require.NoError(t, s.CreateRepo(r))
		require.NoError(t, s.PermUpsert(&model.Perm{UserID: user.ID, RepoID: r.ID, Pull: pull, Synced: time.Now().Unix()}))
		return r
	}
	a := repo("a", model.VisibilityPrivate, true)
	b := repo("b", model.VisibilityPrivate, true)
	denied := repo("denied", model.VisibilityPrivate, false)
	public := repo("public", model.VisibilityPublic, false) // anyone may read it
	for _, r := range []*model.Repo{b, denied, a, b} {
		require.NoError(t, s.CreatePipeline(&model.Pipeline{RepoID: r.ID, Status: model.StatusSuccess}))
	}
	names := func(list *RepoList) []string {
		var out []string
		for _, item := range list.Items {
			out = append(out, item.FullName)
		}
		return out
	}
	svc := &Service{}

	queries := datastore.CountQueries(t, s)
	list, err := svc.Repos(NewAccess(s, Principal{User: user}), nil, 0)
	require.NoError(t, err)
	assert.Len(t, queries.Take(), 6, "the repos, two for their settings, two for their newest pipelines, and the permissions, however many repos")
	assert.Equal(t, []string{"o/b", "o/a", "o/public"}, names(list), "a repo the user may not read left out")
	assert.Equal(t, "main", list.Items[0].DefaultBranch)

	list, err = svc.Repos(NewAccess(s, Principal{User: user, Bot: &model.BotToken{RepoIDs: []int64{a.ID, denied.ID, public.ID}}}), nil, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"o/a"}, names(list), "the token's repos, to the limit")

	user.Admin = true
	list, err = svc.Repos(NewAccess(s, Principal{User: user}), nil, MaxRepoLimit)
	require.NoError(t, err)
	assert.Equal(t, []string{"o/b", "o/a", "o/denied", "o/public"}, names(list), "an admin reads them all")

	for _, limit := range []int{-1, MaxRepoLimit + 1} {
		_, err = svc.Repos(NewAccess(s, Principal{User: user}), nil, limit)
		var e *Error
		require.True(t, errors.As(err, &e), limit)
		assert.Equal(t, "limit", e.Param)
	}
}

func TestNewestPipelinesChunked(t *testing.T) {
	ids := make([]int64, 0, 2*latestChunk+50)
	for id := int64(1); id <= 2*latestChunk+50; id++ {
		ids = append(ids, id)
	}
	var sizes []int
	newest, err := newestPipelines(ids, func(chunk []int64) ([]*model.Pipeline, error) {
		sizes = append(sizes, len(chunk))
		var out []*model.Pipeline
		for _, id := range chunk {
			if id%2 == 0 { // the even repos have pipelines, two of them
				out = append(out, &model.Pipeline{ID: id * 10, RepoID: id}, &model.Pipeline{ID: id*10 + 1, RepoID: id})
			}
		}
		return out, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []int{latestChunk, latestChunk, 50}, sizes, "latestChunk repos a read at most")
	assert.Len(t, newest, latestChunk+25)
	assert.Equal(t, int64(2*latestChunk*10+1), newest[2*latestChunk], "the newest of a repo")
	assert.Zero(t, newest[1], "none for a repo without pipelines")

	_, err = newestPipelines(ids, func([]int64) ([]*model.Pipeline, error) { return nil, errors.New("boom") })
	assert.Error(t, err)

	sizes = nil
	newest, err = newestPipelines(nil, func(chunk []int64) ([]*model.Pipeline, error) {
		sizes = append(sizes, len(chunk))
		return nil, nil
	})
	require.NoError(t, err)
	assert.Empty(t, newest)
	assert.Empty(t, sizes, "no read without repos")
}

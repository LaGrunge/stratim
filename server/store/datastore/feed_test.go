// Copyright 2021 Woodpecker Authors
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
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestGetPipelineQueue(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.User), new(model.Perm), new(model.Pipeline), new(model.Org))
	defer closer()

	user := &model.User{
		Login:       "joe",
		Email:       "foo@bar.com",
		AccessToken: "e42080dddf012c718e476da161d21ad5",
	}
	assert.NoError(t, store.CreateUser(user))

	repo1 := &model.Repo{
		Owner:         "bradrydzewski",
		Name:          "test",
		FullName:      "bradrydzewski/test",
		ForgeRemoteID: "1",
		IsActive:      true,
	}

	assert.NoError(t, store.CreateRepo(repo1))
	for _, perm := range []*model.Perm{
		{UserID: user.ID, RepoID: repo1.ID, Push: true, Admin: false},
	} {
		assert.NoError(t, store.PermUpsert(perm))
	}
	pipeline1 := &model.Pipeline{
		RepoID:  repo1.ID,
		Status:  model.StatusPending,
		Number:  1,
		Event:   "push",
		Commit:  "abc123",
		Branch:  "main",
		Ref:     "refs/heads/main",
		Message: "Initial commit",
		Author:  "joe",
		Email:   "foo@bar.com",
		Title:   "First pipeline",
	}
	assert.NoError(t, store.CreatePipeline(pipeline1))

	feed, err := store.GetPipelineQueue()
	assert.NoError(t, err)
	assert.Len(t, feed, 1)

	feedItem := feed[0]
	assert.Equal(t, repo1.ID, feedItem.RepoID)
	assert.Equal(t, repo1.FullName, feedItem.FullName)
	assert.Equal(t, pipeline1.ID, feedItem.ID)
	assert.Equal(t, pipeline1.Number, feedItem.Number)
	assert.EqualValues(t, pipeline1.Event, feedItem.Event)
	assert.EqualValues(t, pipeline1.Status, feedItem.Status)
	assert.Equal(t, pipeline1.Commit, feedItem.Commit)
	assert.Equal(t, pipeline1.Branch, feedItem.Branch)
	assert.Equal(t, pipeline1.Ref, feedItem.Ref)
	assert.Equal(t, pipeline1.Title, feedItem.Title)
	assert.Equal(t, pipeline1.Message, feedItem.Message)
	assert.Equal(t, pipeline1.Author, feedItem.Author)
	assert.Equal(t, pipeline1.Email, feedItem.Email)
}

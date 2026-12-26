// Copyright 2022 Woodpecker Authors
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

package cron

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestCreatePipeline(t *testing.T) {
	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	store := store_mocks.NewMockStore(t)
	ctx := t.Context()

	repoUser := &model.User{
		ID:    1,
		Login: "user1",
	}
	repo1 := &model.Repo{
		ID:       1,
		Name:     "repo1",
		Owner:    "owner1",
		FullName: "repo1/owner1",
		Branch:   "default",
		UserID:   repoUser.ID,
		IsActive: true,
	}

	// mock things
	store.On("GetRepo", mock.Anything).Return(repo1, nil)
	store.On("GetUser", mock.Anything).Return(repoUser, nil)
	_forge.On("BranchHead", mock.Anything, repoUser, repo1, "default").Return(&model.Commit{
		ForgeURL: "https://example.com/sha1",
		SHA:      "sha1",
	}, nil)
	_manager.On("ForgeFromRepo", repo1).Return(_forge, nil)
	server.Config.Services.Manager = _manager

	_, pipeline, err := CreatePipeline(ctx, store, &model.Cron{
		Name: "test",
	}, 0)
	assert.NoError(t, err)
	assert.EqualValues(t, &model.Pipeline{
		Branch:   "default",
		Commit:   "sha1",
		Event:    "cron",
		ForgeURL: "https://example.com/sha1",
		Ref:      "refs/heads/default",
		Cron:     "test",
	}, pipeline)

	// a cron of a workflow's config runs that workflow, with its variables
	_, pipeline, err = CreatePipeline(ctx, store, &model.Cron{
		Name: "nightly/full", Workflow: "nightly", Managed: true, Variables: map[string]string{"TIER": "full"},
	}, 7)
	assert.EqualValues(t, 7, pipeline.Timestamp)
	assert.NoError(t, err)
	assert.Equal(t, "nightly", pipeline.SelectedWorkflow)
	assert.Equal(t, "nightly/full", pipeline.Cron)
	assert.Equal(t, map[string]string{"TIER": "full"}, pipeline.AdditionalVariables)
}

func TestCalcNewNext(t *testing.T) {
	now := time.Unix(1661962369, 0)
	_, err := CalcNewNext("", "UTC", now)
	assert.Error(t, err)

	schedule, err := CalcNewNext("@every 5m", "UTC", now)
	assert.NoError(t, err)
	assert.EqualValues(t, 1661962669, schedule.Unix())

	// test some timezoning
	schedule, err = CalcNewNext("@midnight", "UTC", now)
	assert.NoError(t, err)
	assert.EqualValues(t, 1661990400, schedule.Unix())

	// test some timezoning
	schedule, err = CalcNewNext("@midnight", "Europe/Bucharest", now)
	assert.NoError(t, err)
	assert.EqualValues(t, 1661979600, schedule.Unix())
}

// The forge has askTimeout to answer: a round waits no longer for it.
func TestForgeIsNotWaitedForLong(t *testing.T) {
	manager, forge, store := manager_mocks.NewMockManager(t), forge_mocks.NewMockForge(t), store_mocks.NewMockStore(t)
	repo := &model.Repo{ID: 1, Branch: "main", UserID: 1, IsActive: true}
	store.On("GetRepo", mock.Anything).Return(repo, nil)
	store.On("GetUser", mock.Anything).Return(&model.User{ID: 1}, nil)
	store.On("CronSetRun", mock.Anything, mock.Anything).Return(true, nil)
	manager.On("ForgeFromRepo", repo).Return(forge, nil)
	server.Config.Services.Manager = manager
	forge.EXPECT().BranchHead(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ *model.User, _ *model.Repo, _ string) (*model.Commit, error) {
			deadline, ok := ctx.Deadline()
			assert.True(t, ok)
			assert.LessOrEqual(t, time.Until(deadline), askTimeout)
			return nil, context.DeadlineExceeded
		}).Once()

	now := time.Now()
	r := &round{store: store, now: now, began: now}
	cron := &model.Cron{ID: 1, RepoID: 1, NextExec: now.Add(time.Hour).Unix(), DueAt: now.Unix(), RetryUntil: now.Add(retryFor).Unix()}
	assert.ErrorIs(t, r.try(t.Context(), cron), context.DeadlineExceeded)
	assert.Equal(t, model.CronMissedForge, cron.MissedReason)
	assert.Equal(t, 1, cron.Tries, "tried again: the server does not stop")
}

// TestUnsettledRepo: a cron of a repo a person is to settle first cannot start, and the
// forge is not asked.
func TestUnsettledRepo(t *testing.T) {
	store := store_mocks.NewMockStore(t)
	repo := &model.Repo{ID: 1, IsActive: true, ForgeCheck: model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}}
	store.On("GetRepo", int64(1)).Return(repo, nil)
	_, _, err := CreatePipeline(t.Context(), store, &model.Cron{RepoID: 1}, 0)
	assert.EqualError(t, err, "settle it")
	reason, ok := MissedReason(err)
	assert.True(t, ok)
	assert.Equal(t, model.CronMissedUnsettled, reason)
	assert.Contains(t, reason.Text(), "its settings tell what to do")
}

// Copyright 2026 Woodpecker Authors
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

package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestMembershipCacheForgeScoping(t *testing.T) {
	cache := NewMembershipService()

	// two distinct users on two forges that happen to share the same
	// forge-local remote id
	userForge1 := &model.User{ID: 1, Login: "alice", ForgeID: 1, ForgeRemoteID: "42"}
	userForge2 := &model.User{ID: 2, Login: "bob", ForgeID: 2, ForgeRemoteID: "42"}

	forge1 := forge_mocks.NewMockForge(t)
	forge1.On("OrgMembership", mock.Anything, userForge1, "acme").
		Return(&model.OrgPerm{Member: true, Admin: true}, nil).Once()

	forge2 := forge_mocks.NewMockForge(t)
	forge2.On("OrgMembership", mock.Anything, userForge2, "acme").
		Return(&model.OrgPerm{}, nil).Once()

	perm1, err := cache.Get(t.Context(), forge1, userForge1, "acme")
	require.NoError(t, err)
	assert.True(t, perm1.Admin)

	// must NOT be served from userForge1's cache entry
	perm2, err := cache.Get(t.Context(), forge2, userForge2, "acme")
	require.NoError(t, err)
	assert.False(t, perm2.Member, "membership of a same-remote-id user on another forge leaked from the cache")
	assert.False(t, perm2.Admin)

	// repeated lookups are served from the per-user cache entries (the
	// .Once() expectations above fail the test on a second forge call)
	perm1again, err := cache.Get(t.Context(), forge1, userForge1, "acme")
	require.NoError(t, err)
	assert.True(t, perm1again.Admin)

	perm2again, err := cache.Get(t.Context(), forge2, userForge2, "acme")
	require.NoError(t, err)
	assert.False(t, perm2again.Member)
}

func TestMembershipKnown(t *testing.T) {
	now := time.Now()
	cache := &membershipCache{now: func() time.Time { return now }}
	user := &model.User{ID: 1, Login: "alice", ForgeID: 1}
	perm, _, fresh := cache.Known(user, "acme")
	assert.Nil(t, perm)
	assert.False(t, fresh)

	forge := forge_mocks.NewMockForge(t)
	forge.On("OrgMembership", mock.Anything, user, "acme").Return(&model.OrgPerm{Member: true}, nil).Once()
	_, err := cache.Get(t.Context(), forge, user, "acme")
	require.NoError(t, err)
	perm, at, fresh := cache.Known(user, "acme")
	assert.Equal(t, &model.OrgPerm{Member: true}, perm)
	assert.Equal(t, now, at)
	assert.True(t, fresh)

	told := now
	now = now.Add(membershipTTL)
	perm, at, fresh = cache.Known(user, "acme")
	assert.Equal(t, &model.OrgPerm{Member: true}, perm, "what was told is kept")
	assert.Equal(t, told, at)
	assert.False(t, fresh, "Get asks again")

	forge.On("OrgMembership", mock.Anything, user, "acme").Return(nil, errors.New("down")).Once()
	_, err = cache.Get(t.Context(), forge, user, "acme")
	require.Error(t, err)
	perm, _, _ = cache.Known(user, "acme")
	assert.NotNil(t, perm, "the forge did not answer")

	forge.On("OrgMembership", mock.Anything, user, "acme").Return(nil, forge_types.ErrNotImplemented).Once()
	perm, err = cache.Get(t.Context(), forge, user, "acme")
	require.NoError(t, err)
	assert.Equal(t, new(model.OrgPerm), perm)
	_, _, fresh = cache.Known(user, "acme")
	assert.True(t, fresh, "a forge that cannot tell is not asked over and over")
}

// TestMembershipOfWhenAsked: what the forge told is as old as the question, and an
// answer to an earlier one does not take the place of that to a later one.
func TestMembershipOfWhenAsked(t *testing.T) {
	now := time.Now()
	began := now
	cache := &membershipCache{now: func() time.Time { return now }}
	user := &model.User{ID: 1, Login: "alice", ForgeID: 1}
	later := forge_mocks.NewMockForge(t)
	later.On("OrgMembership", mock.Anything, user, "acme").Return(&model.OrgPerm{Member: true}, nil).Once()
	slow := forge_mocks.NewMockForge(t)
	slow.EXPECT().OrgMembership(mock.Anything, user, "acme").RunAndReturn(func(ctx context.Context, _ *model.User, _ string) (*model.OrgPerm, error) {
		now = now.Add(time.Minute)
		_, err := cache.Get(ctx, later, user, "acme")
		now = now.Add(time.Minute)
		return &model.OrgPerm{Member: true, Admin: true}, err
	}).Once()
	perm, err := cache.Get(t.Context(), slow, user, "acme")
	require.NoError(t, err)
	assert.False(t, perm.Admin)
	perm, at, _ := cache.Known(user, "acme")
	assert.False(t, perm.Admin)
	assert.Equal(t, began.Add(time.Minute), at)
}

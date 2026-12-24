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

package session

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// asked is what a forge tells of a repo, by its name.
type asked func(ctx context.Context, user *model.User, name string) (*model.Repo, error)

// renewalEnv has the server ask ask, over a store with repos named r1, r2 and so on.
func renewalEnv(t *testing.T, repos int, ask asked) (store.Store, []*model.Repo) {
	t.Helper()
	f := forge_mocks.NewMockForge(t)
	f.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, u *model.User, _ model.ForgeRemoteID, _, name string) (*model.Repo, error) {
			return ask(ctx, u, name)
		}).Maybe()
	manager := manager_mocks.NewMockManager(t)
	manager.EXPECT().ForgeFromRepo(mock.Anything).Return(f, nil).Maybe()
	orig := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = orig })
	server.Config.Services.Manager = manager

	s := datastore.NewTestStore(t)
	all := make([]*model.Repo, repos)
	for i := range all {
		name := fmt.Sprint("r", i+1)
		all[i] = &model.Repo{UserID: 1, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name}
		require.NoError(t, s.CreateRepo(all[i]))
	}
	return s, all
}

func requestOf(s store.Store, user *model.User) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	store.ToContext(c, s)
	c.Set("user", user)
	return c
}

func longAgo() int64 { return time.Now().Add(-3 * PermSyncInterval).Unix() }

// A renewal writes only what the forge told: when it does not answer, the rights
// stay as they were.
func TestRenewalOfNoAnswer(t *testing.T) {
	s, repos := renewalEnv(t, 1, func(context.Context, *model.User, string) (*model.Repo, error) { return nil, errors.New("502") })
	user, told := &model.User{ID: 1, Login: "a"}, longAgo()
	require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: repos[0].ID, Pull: true, Push: true, Admin: true, Synced: told}))
	r := NewRenewals()
	r.Repos(requestOf(s, user), repos[0].ID)
	r.Wait()
	perm, err := s.PermFind(user, repos[0])
	require.NoError(t, err)
	assert.True(t, perm.Push)
	assert.True(t, perm.Admin)
	assert.Equal(t, told, perm.Synced)
}

// What another wrote while the forge was asked stays: a sync that took the rights
// away, and one that told newer ones.
func TestLoadPermLosesToNewer(t *testing.T) {
	for name, meanwhile := range map[string]func(s store.Store, repoID int64) error{
		"taken away": func(s store.Store, _ int64) error { return s.PermPrune(1, nil, 1<<40) },
		"newer": func(s store.Store, repoID int64) error {
			return s.PermUpsert(&model.Perm{UserID: 1, RepoID: repoID, Synced: time.Now().Unix() + 60})
		},
	} {
		for _, answers := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, answers %t", name, answers), func(t *testing.T) {
				var s store.Store
				var repos []*model.Repo
				s, repos = renewalEnv(t, 1, func(context.Context, *model.User, string) (*model.Repo, error) {
					assert.NoError(t, meanwhile(s, repos[0].ID))
					if !answers {
						return nil, errors.New("502")
					}
					return &model.Repo{Perm: &model.Perm{Pull: true, Push: true, Admin: true}}, nil
				})
				user := &model.User{Login: "a"}
				require.NoError(t, s.CreateUser(user))
				require.NoError(t, s.PermUpsert(&model.Perm{UserID: 1, RepoID: repos[0].ID, Pull: true, Push: true, Synced: longAgo()}))
				perm, err := LoadPerm(t.Context(), s, RepoForge(repos[0]), user, repos[0], time.Now())
				require.NoError(t, err)
				assert.False(t, perm.Push || perm.Admin)
				if answers {
					assert.False(t, perm.Pull, "the newer is acted by")
				}
				stored, err := s.PermFind(user, repos[0])
				if name == "taken away" {
					assert.ErrorIs(t, err, types.ErrRecordNotExist)
					return
				}
				require.NoError(t, err)
				assert.False(t, stored.Pull || stored.Push || stored.Admin)
			})
		}
	}
}

// Each repo has a time of its own: one the forge does not answer of does not take
// that of the others.
func TestRenewalTimeOfEach(t *testing.T) {
	s, repos := renewalEnv(t, 3, func(ctx context.Context, _ *model.User, name string) (*model.Repo, error) {
		if name == "r1" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &model.Repo{Perm: &model.Perm{Pull: true}}, nil
	})
	r := NewRenewals()
	r.timeout = 20 * time.Millisecond
	r.Repos(requestOf(s, &model.User{ID: 1}), repos[0].ID, repos[1].ID, repos[2].ID)
	r.Wait()
	found, err := s.PermFindMany(&model.User{ID: 1}, []int64{repos[0].ID, repos[1].ID, repos[2].ID})
	require.NoError(t, err)
	assert.Len(t, found, 2)
	assert.NotContains(t, found, repos[0].ID)
}

// A server that stops asks for no more.
func TestRenewalStops(t *testing.T) {
	stopping, stop := context.WithCancelCause(t.Context())
	var calls atomic.Int32
	s, repos := renewalEnv(t, 3, func(ctx context.Context, _ *model.User, _ string) (*model.Repo, error) {
		calls.Add(1)
		stop(nil)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	c := requestOf(s, &model.User{ID: 1})
	middleware.Stopping(stopping)(c)
	r := NewRenewals()
	r.Repos(c, repos[0].ID, repos[1].ID, repos[2].ID)
	r.Wait()
	assert.EqualValues(t, 1, calls.Load())
	assert.Len(t, r.free, 1, "those not asked for are free")
}

// A renewal that ends frees what it never came to, not what another took since.
func TestRenewalEndsItsOwn(t *testing.T) {
	first, second := make(chan struct{}), make(chan struct{})
	var ofFirst atomic.Int32
	s, repos := renewalEnv(t, 2, func(_ context.Context, _ *model.User, name string) (*model.Repo, error) {
		if name == "r1" && ofFirst.Add(1) == 2 {
			<-second
		} else if name == "r2" {
			<-first
		}
		return nil, errors.New("502")
	})
	user := &model.User{ID: 1}
	r := NewRenewals()
	var passed atomic.Int64
	r.now = func() time.Time { return time.Now().Add(time.Duration(passed.Load())) }
	r.Repos(requestOf(s, user), repos[0].ID, repos[1].ID) // answers for the first, hangs at the second
	paused := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return !r.free[renewalKey{1, "repo", repos[0].ID}].IsZero()
	}
	require.Eventually(t, paused, 5*time.Second, time.Millisecond)
	passed.Store(int64(renewalPause))
	r.Repos(requestOf(s, user), repos[0].ID)
	require.Eventually(t, func() bool { return ofFirst.Load() == 2 }, 5*time.Second, time.Millisecond)
	close(first)
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.all == 1
	}, 5*time.Second, time.Millisecond)
	r.Repos(requestOf(s, user), repos[0].ID)
	time.Sleep(20 * time.Millisecond)
	assert.EqualValues(t, 2, ofFirst.Load(), "it is asked for once at a time")
	close(second)
	r.Wait()
}

// At a forge that hangs there are never more than so many calls, of all users and
// of one; a repo is not asked for twice at once, nor again right after.
func TestRenewalsBounded(t *testing.T) {
	answer := make(chan struct{})
	var running, most, calls atomic.Int32
	s, repos := renewalEnv(t, maxOfUser+1, func(context.Context, *model.User, string) (*model.Repo, error) {
		calls.Add(1)
		is := running.Add(1)
		defer running.Add(-1)
		for old := most.Load(); is > old && !most.CompareAndSwap(old, is); old = most.Load() {
		}
		<-answer
		return new(model.Repo), nil
	})
	r := NewRenewals()
	one := &model.User{ID: 1}
	for range 2 {
		for _, repo := range repos {
			r.Repos(requestOf(s, one), repo.ID, repo.ID)
		}
	}
	assert.Eventually(t, func() bool { return running.Load() == maxOfUser }, 5*time.Second, time.Millisecond)
	for id := range int64(200) {
		r.Repos(requestOf(s, &model.User{ID: id + 2}), repos[0].ID)
	}
	assert.Eventually(t, func() bool { return running.Load() == maxRenewals }, 5*time.Second, time.Millisecond)
	close(answer)
	r.Wait()
	assert.EqualValues(t, maxRenewals, most.Load())
	assert.EqualValues(t, maxRenewals, calls.Load(), "the rest are dropped")
	assert.Empty(t, r.ofUser)

	again := func(repo *model.Repo, want int32) {
		t.Helper()
		require.NoError(t, s.PermPrune(1, nil, 1<<40))
		r.Repos(requestOf(s, one), repo.ID)
		r.Wait()
		assert.Equal(t, want, calls.Load())
	}
	again(repos[0], maxRenewals)           // the pause
	again(repos[maxOfUser], maxRenewals+1) // one dropped has none
	r.now = func() time.Time { return time.Now().Add(renewalPause) }
	again(repos[0], maxRenewals+2)
}

// A bot token renews the rights of its owner on the repos it may use, a guest none.
func TestRenewalsOfABot(t *testing.T) {
	var asked []string
	s, repos := renewalEnv(t, 2, func(_ context.Context, user *model.User, name string) (*model.Repo, error) {
		asked = append(asked, fmt.Sprint(user.ID, name))
		return &model.Repo{Perm: &model.Perm{Pull: true, Push: true}}, nil
	})
	r := NewRenewals()
	bot := requestOf(s, &model.User{ID: 1})
	bot.Set(botKey, &model.BotToken{ID: 1, RepoIDs: []int64{repos[1].ID}})
	r.Repos(bot, repos[0].ID, repos[1].ID)
	r.Repos(requestOf(s, nil), repos[0].ID)
	r.Wait()
	assert.Equal(t, []string{"1r2"}, asked)
}

// The token of a user who was not there for long is refreshed before the forge is
// asked with it.
func TestLoadPermRefreshesTheToken(t *testing.T) {
	s, repos := renewalEnv(t, 1, func(_ context.Context, user *model.User, _ string) (*model.Repo, error) {
		if user.AccessToken != "new" {
			return nil, errors.New("401")
		}
		return &model.Repo{Perm: &model.Perm{Pull: true, Push: true}}, nil
	})
	user := &model.User{Login: "a", AccessToken: "old", RefreshToken: "r", Expiry: longAgo()}
	require.NoError(t, s.CreateUser(user))
	f, err := server.Config.Services.Manager.ForgeFromRepo(repos[0])
	require.NoError(t, err)
	perm, err := LoadPerm(t.Context(), s, func() (forge.Forge, error) { return refreshing{f}, nil }, user, repos[0], time.Now())
	require.NoError(t, err)
	assert.True(t, perm.Push)
}

// refreshing is a forge whose tokens expire.
type refreshing struct{ forge.Forge }

func (refreshing) Refresh(_ context.Context, user *model.User) (bool, error) {
	user.AccessToken, user.Expiry = "new", time.Now().Add(time.Hour).Unix()
	return true, nil
}

// A forge that does not answer is waited for only so long, and what is stored
// stays; one who hangs up does not end the question.
func TestLoadPermAsksForSoLong(t *testing.T) {
	previous := permAskTime
	permAskTime = 20 * time.Millisecond
	t.Cleanup(func() { permAskTime = previous })
	s, repos := renewalEnv(t, 2, func(ctx context.Context, _ *model.User, name string) (*model.Repo, error) {
		if name == "answers" {
			return &model.Repo{Perm: &model.Perm{Pull: true, Push: true}}, ctx.Err()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return &model.Repo{Perm: &model.Perm{Pull: true, Push: true, Admin: true}}, nil
		}
	})
	user := &model.User{Login: "a", AccessToken: "t"}
	require.NoError(t, s.CreateUser(user))
	stored := &model.Perm{UserID: user.ID, RepoID: repos[0].ID, Pull: true, Push: true, Synced: longAgo()}
	require.NoError(t, s.PermUpsert(stored))
	perm, err := LoadPerm(t.Context(), s, RepoForge(repos[0]), user, repos[0], time.Now())
	require.NoError(t, err)
	assert.False(t, perm.Admin, "waited for too long")
	kept, err := s.PermFind(user, repos[0])
	require.NoError(t, err)
	assert.True(t, kept.Push)
	assert.Equal(t, stored.Synced, kept.Synced)

	gone, hangUp := context.WithCancelCause(t.Context())
	hangUp(errors.New("hung up"))
	repos[1].Name = "answers"
	perm, err = Principal{User: user}.Perm(gone, s, RepoForge(repos[1]), repos[1], time.Now())
	require.NoError(t, err)
	assert.True(t, perm.Push)
}

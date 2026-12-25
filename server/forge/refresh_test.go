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

package forge_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// refresherForge combines MockForge (satisfies forge.Forge) and MockRefresher
// (satisfies forge.Refresher) so the Refresh function's type assertion succeeds.
type refresherForge struct {
	*forge_mocks.MockForge
	*forge_mocks.MockRefresher
}

func expiredUser(id int64) *model.User {
	return &model.User{
		ID:           id,
		Login:        fmt.Sprintf("user%d", id),
		AccessToken:  "old-access-token",
		RefreshToken: "old-refresh-token",
		Expiry:       time.Now().UTC().Unix() - 100, // expired
	}
}

func freshUser(id int64) *model.User {
	return &model.User{
		ID:           id,
		Login:        fmt.Sprintf("user%d", id),
		AccessToken:  "valid-access-token",
		RefreshToken: "valid-refresh-token",
		Expiry:       time.Now().UTC().Unix() + 7200, // 2 hours from now
	}
}

func TestRefresh_NonExpiredToken(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}
	user := freshUser(1)

	forge.Refresh(t.Context(), f, mockStore, user)

	// Refresher.Refresh should NOT be called since token is still valid
	mockRefresher.AssertNotCalled(t, "Refresh", mock.Anything, mock.Anything)
}

func TestRefresh_ExpiredToken(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}
	user := expiredUser(1)

	mockStore.On("GetUser", int64(1)).Return(expiredUser(1), nil)
	mockRefresher.On("Refresh", mock.Anything, user).Return(true, nil).Run(func(args mock.Arguments) {
		u, ok := args.Get(1).(*model.User)
		if !ok {
			return
		}
		u.AccessToken = "new-access-token"
		u.RefreshToken = "new-refresh-token"
		u.Expiry = time.Now().UTC().Unix() + 3600
	})
	mockStore.On("UserRenewTokens", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	forge.Refresh(t.Context(), f, mockStore, user)

	assert.Equal(t, "new-access-token", user.AccessToken)
	assert.Equal(t, "new-refresh-token", user.RefreshToken)
	mockRefresher.AssertCalled(t, "Refresh", mock.Anything, user)
	mockStore.AssertCalled(t, "UserRenewTokens", user, "old-access-token", "old-refresh-token")
}

func TestRefresh_ExpiredTokenNoUpdate(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}
	user := expiredUser(2)

	mockStore.On("GetUser", int64(2)).Return(expiredUser(2), nil)
	// Refresh returns false (no update needed), e.g. token was already refreshed
	mockRefresher.On("Refresh", mock.Anything, user).Return(false, nil)

	forge.Refresh(t.Context(), f, mockStore, user)

	mockRefresher.AssertCalled(t, "Refresh", mock.Anything, user)
	// UserRenewTokens should NOT be called when Refresh returns false
	mockStore.AssertNotCalled(t, "UserRenewTokens", mock.Anything, mock.Anything, mock.Anything)
}

func TestRefresh_ConcurrentRefreshSerialized(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}

	var refreshCount atomic.Int32
	mockStore.On("GetUser", int64(42)).Return(expiredUser(42), nil)

	mockRefresher.On("Refresh", mock.Anything, mock.Anything).Return(true, nil).Run(func(args mock.Arguments) {
		refreshCount.Add(1)
		// Simulate network latency so concurrent callers overlap
		time.Sleep(50 * time.Millisecond)
		u, ok := args.Get(1).(*model.User)
		if !ok {
			return
		}
		u.AccessToken = "new-access-token"
		u.RefreshToken = "new-refresh-token"
		u.Expiry = time.Now().UTC().Unix() + 3600
	})
	mockStore.On("UserRenewTokens", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	const numGoroutines = 10
	var wg sync.WaitGroup
	users := make([]*model.User, numGoroutines)

	for i := range numGoroutines {
		users[i] = expiredUser(42) // same user ID
	}

	wg.Add(numGoroutines)
	for i := range numGoroutines {
		go func(u *model.User) {
			defer wg.Done()
			forge.Refresh(t.Context(), f, mockStore, u)
		}(users[i])
	}
	wg.Wait()

	// Only one actual refresh call should have been made
	assert.Equal(t, int32(1), refreshCount.Load(), "expected exactly 1 refresh call, got %d", refreshCount.Load())

	// All goroutines should have the fresh tokens
	for i := range users {
		assert.Equal(t, "new-access-token", users[i].AccessToken, "user[%d] missing new access token", i)
		assert.Equal(t, "new-refresh-token", users[i].RefreshToken, "user[%d] missing new refresh token", i)
	}
}

func TestRefresh_ConcurrentRefreshError(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}

	mockStore.On("GetUser", int64(99)).Return(expiredUser(99), nil)
	mockRefresher.On("Refresh", mock.Anything, mock.Anything).Return(false, fmt.Errorf("token was already used")).Run(func(_ mock.Arguments) {
		time.Sleep(50 * time.Millisecond)
	})

	const numGoroutines = 5
	var wg sync.WaitGroup
	users := make([]*model.User, numGoroutines)

	for i := range numGoroutines {
		users[i] = expiredUser(99) // same user ID
	}

	wg.Add(numGoroutines)
	for i := range numGoroutines {
		go func(u *model.User) {
			defer wg.Done()
			forge.Refresh(t.Context(), f, mockStore, u)
		}(users[i])
	}
	wg.Wait()

	// Tokens should remain unchanged (error path)
	for i := range users {
		assert.Equal(t, "old-access-token", users[i].AccessToken, "user[%d] token should be unchanged after error", i)
	}

	// Store.UserRenewTokens should NOT be called on error
	mockStore.AssertNotCalled(t, "UserRenewTokens", mock.Anything, mock.Anything, mock.Anything)
}

func TestRefresh_StaleCopyUsesStoredToken(t *testing.T) {
	mockForge := forge_mocks.NewMockForge(t)
	mockRefresher := forge_mocks.NewMockRefresher(t)
	mockStore := store_mocks.NewMockStore(t)

	f := &refresherForge{MockForge: mockForge, MockRefresher: mockRefresher}
	// Loaded before another request refreshed and stored a new token pair.
	user := expiredUser(7)

	mockStore.On("GetUser", int64(7)).Return(freshUser(7), nil)

	forge.Refresh(t.Context(), f, mockStore, user)

	// Refreshing again would reuse a rotated (single-use) refresh token.
	mockRefresher.AssertNotCalled(t, "Refresh", mock.Anything, mock.Anything)
	mockStore.AssertNotCalled(t, "UserRenewTokens", mock.Anything, mock.Anything, mock.Anything)
	assert.Equal(t, "valid-access-token", user.AccessToken)
	assert.Equal(t, "valid-refresh-token", user.RefreshToken)
}

// Without the stored tokens nothing is exchanged: those of the caller may be used up.
func TestRefresh_StoreReloadFails(t *testing.T) {
	mockRefresher := forge_mocks.NewMockRefresher(t) // expects no call
	mockStore := store_mocks.NewMockStore(t)
	f := &refresherForge{MockForge: forge_mocks.NewMockForge(t), MockRefresher: mockRefresher}
	user := expiredUser(8)
	mockStore.On("GetUser", int64(8)).Return(nil, fmt.Errorf("db unavailable"))

	forge.Refresh(t.Context(), f, mockStore, user)

	assert.Equal(t, "old-access-token", user.AccessToken)
}

// rotating is a forge that takes each refresh token once.
type rotating struct {
	*forge_mocks.MockForge
	mu        sync.Mutex
	valid     string
	exchanged int
}

func (r *rotating) Refresh(_ context.Context, u *model.User) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.RefreshToken != r.valid {
		return false, errors.New("the refresh token was used")
	}
	r.exchanged++
	r.valid = fmt.Sprint("refresh-", r.exchanged)
	u.AccessToken, u.RefreshToken, u.Expiry = fmt.Sprint("access-", r.exchanged), r.valid, time.Now().Unix()+7200
	return true, nil
}

// A bot token acts as a copy of its owner that is not stored: what the forge gives for
// the owner's refresh token is, and once however many ask.
func TestRefresh_ForABot(t *testing.T) {
	s := datastore.NewTestStore(t)
	owner := expiredUser(0)
	require.NoError(t, s.CreateUser(owner))
	f := &rotating{MockForge: forge_mocks.NewMockForge(t), valid: "old-refresh-token"}

	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			bot := *owner
			bot.ActsForBot, bot.Admin = true, false
			forge.Refresh(t.Context(), f, s, &bot)
			assert.Equal(t, "access-1", bot.AccessToken)
			assert.True(t, bot.ActsForBot)
		})
	}
	all.Wait()
	assert.Equal(t, 1, f.exchanged)
	stored, err := s.GetUser(owner.ID)
	require.NoError(t, err)
	assert.Equal(t, "access-1", stored.AccessToken)
	assert.Equal(t, f.valid, stored.RefreshToken, "the one the forge takes next")
	assert.Greater(t, stored.Expiry, time.Now().Unix())
}

// A token that could not be stored is not used either.
func TestRefresh_SavingFails(t *testing.T) {
	mockStore := store_mocks.NewMockStore(t)
	mockStore.On("GetUser", int64(9)).Return(expiredUser(9), nil)
	mockStore.On("UserRenewTokens", mock.Anything, mock.Anything, mock.Anything).Return(fmt.Errorf("db unavailable"))
	user := expiredUser(9)
	forge.Refresh(t.Context(), &rotating{MockForge: forge_mocks.NewMockForge(t), valid: "old-refresh-token"}, mockStore, user)
	assert.Equal(t, "old-access-token", user.AccessToken)
}

func TestRefresh_NonRefresherForge(t *testing.T) {
	// MockForge does NOT implement Refresher, so the type assertion should fail
	// and Refresh should be a no-op
	mockForge := forge_mocks.NewMockForge(t)
	mockStore := store_mocks.NewMockStore(t)

	user := expiredUser(1)

	forge.Refresh(t.Context(), mockForge, mockStore, user)

	// Token should be unchanged
	assert.Equal(t, "old-access-token", user.AccessToken)
	mockStore.AssertNotCalled(t, "UserRenewTokens", mock.Anything, mock.Anything, mock.Anything)
}

// hungRefresher answers a refresh once let, or once its context is done.
type hungRefresher struct {
	*forge_mocks.MockForge
	started chan context.Context
	let     chan struct{}
	broken  bool
}

func (h *hungRefresher) Refresh(ctx context.Context, u *model.User) (bool, error) {
	h.started <- ctx
	if h.broken {
		var none *model.User
		u.Login = none.Login // panics
	}
	select {
	case <-h.let:
		u.AccessToken = "new-access-token"
		u.Expiry = time.Now().Unix() + 7200
		return true, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Whoever waits for a refresh waits no longer than their context lets, the one
// who began it too; it goes on without them, for so long at most, and its token
// is stored.
func TestRefresh_WaitsForTheCallerOnly(t *testing.T) {
	stored := make(chan string, 1)
	mockStore := store_mocks.NewMockStore(t)
	mockStore.On("GetUser", int64(50)).Return(expiredUser(50), nil)
	mockStore.On("UserRenewTokens", mock.Anything, mock.Anything, mock.Anything).Return(nil).Run(func(args mock.Arguments) {
		if u, ok := args.Get(0).(*model.User); ok {
			stored <- u.AccessToken
		}
	})
	f := &hungRefresher{MockForge: forge_mocks.NewMockForge(t), started: make(chan context.Context, 2), let: make(chan struct{})}

	for range 2 { // the one who began it, and one who joined
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		returned := make(chan string)
		go func() {
			user := expiredUser(50)
			forge.Refresh(ctx, f, mockStore, user)
			returned <- user.AccessToken
		}()
		select {
		case token := <-returned:
			assert.Equal(t, "old-access-token", token)
		case <-time.After(5 * time.Second):
			t.Fatal("waits on")
		}
	}
	refresh := <-f.started
	assert.Empty(t, f.started, "one refresh")
	assert.NoError(t, refresh.Err(), "goes on without who began it")
	until, limited := refresh.Deadline()
	assert.True(t, limited, "a limit of its own")
	assert.WithinDuration(t, time.Now(), until, time.Minute)
	close(f.let)
	assert.Equal(t, "new-access-token", <-stored)
}

func TestRefresh_Panic(t *testing.T) {
	mockStore := store_mocks.NewMockStore(t)
	mockStore.On("GetUser", int64(51)).Return(expiredUser(51), nil)
	f := &hungRefresher{MockForge: forge_mocks.NewMockForge(t), started: make(chan context.Context, 1), broken: true}
	user := expiredUser(51)
	forge.Refresh(t.Context(), f, mockStore, user)
	assert.Equal(t, "old-access-token", user.AccessToken)
}

// Who has no token of the forge any more is to sign in: nothing is exchanged.
func TestRefresh_NoTokens(t *testing.T) {
	mockRefresher := forge_mocks.NewMockRefresher(t) // expects no call
	mockStore := store_mocks.NewMockStore(t)
	f := &refresherForge{MockForge: forge_mocks.NewMockForge(t), MockRefresher: mockRefresher}

	forge.Refresh(t.Context(), f, mockStore, &model.User{ID: 21})

	// read before they were cleared
	user := expiredUser(21)
	mockStore.On("GetUser", int64(21)).Return(&model.User{ID: 21}, nil).Once()
	forge.Refresh(t.Context(), f, mockStore, user)
	assert.Empty(t, user.AccessToken)
	assert.Empty(t, user.RefreshToken)
}

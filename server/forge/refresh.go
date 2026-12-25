// Copyright 2023 Woodpecker Authors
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

package forge

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Refresher is an optional interface for OAuth token refresh support.
//
// Tokens are checked before each operation. If expiring within 30 minutes,
// Refresh() is called automatically.
//
// Implementations: GitLab, Bitbucket (GitHub/Gitea tokens don't expire).
type Refresher interface {
	// Refresh attempts to refresh the user's OAuth access token.
	// Should update u.AccessToken, u.RefreshToken, and u.Expiry.
	// Returns true if any fields were updated.
	// Caller must persist updated user to database.
	Refresh(ctx context.Context, u *model.User) (bool, error)
}

// refreshGroup deduplicates concurrent token refresh calls per user.
// When multiple goroutines try to refresh the same user's token simultaneously
// (e.g., from concurrent API requests), only one refresh executes and the
// others wait for its result. This prevents race conditions with single-use
// refresh tokens (e.g., Forgejo with InvalidateRefreshTokens=true).
var refreshGroup singleflight.Group

// refreshResult carries token data through singleflight so waiting goroutines
// can update their own *model.User copies.
type refreshResult struct {
	AccessToken  string
	RefreshToken string
	Expiry       int64
}

// refreshTimeout is how long a refresh may take: the next of the user is not
// held up by one the forge never answers.
const refreshTimeout = 30 * time.Second

// tokenMinTTL is the remaining ttl, in seconds, until a token is refreshed.
const tokenMinTTL = 1800

// Refresh refreshes the OAuth token of the user if it ends soon and the forge
// can. It waits until ctx is done at most.
func Refresh(ctx context.Context, forge Forge, _store store.Store, user *model.User) {
	if refresher, ok := forge.(Refresher); ok {
		// Check to see if the user token is expired or
		// will expire within the next 30 minutes (1800 seconds).
		// If not, there is nothing we really need to do here.
		if time.Now().UTC().Unix() < (user.Expiry - tokenMinTTL) {
			return
		}
		if user.AccessToken == "" && user.RefreshToken == "" {
			return // they are to sign in first
		}

		key := fmt.Sprintf("refresh-%d", user.ID)
		// The refresh is everybody's who waits for it, of the user as stored: it
		// goes on without the caller, for refreshTimeout. Cut off, it could lose
		// a single-use token the forge took already.
		refreshed := refreshGroup.DoChan(key, func() (any, error) {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
			defer cancel()
			return refresh(ctx, refresher, _store, user.ID)
		})
		var result singleflight.Result
		select {
		case result = <-refreshed:
		case <-ctx.Done():
			log.Warn().Err(ctx.Err()).Msgf("oauth token of user '%s' is not refreshed in time", user.Login)
			return
		}
		if result.Err != nil {
			log.Error().Err(result.Err).Msgf("refresh oauth token of user '%s' failed", user.Login)
			return
		}

		// Copy fresh tokens into the caller's user object. This is necessary
		// because callers have their own *model.User copies that weren't passed
		// to refresher.Refresh().
		if r, ok := result.Val.(*refreshResult); ok {
			user.AccessToken = r.AccessToken
			user.RefreshToken = r.RefreshToken
			user.Expiry = r.Expiry
		}
	}
}

// refresh refreshes the token of the user with the id, if none did meanwhile, and
// stores it. It works on the user as stored, never on the copy of the caller: that may
// predate a refresh, and forges with single-use refresh tokens (e.g. Bitbucket Cloud)
// reject a used one and may revoke the whole token family. Or it is the copy a bot
// token acts as, which cannot be stored.
func refresh(ctx context.Context, refresher Refresher, _store store.Store, userID int64) (_ *refreshResult, err error) {
	defer func() {
		// it runs on a goroutine of its own, where nobody else recovers
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	user, err := _store.GetUser(userID)
	if err != nil {
		return nil, fmt.Errorf("load the user: %w", err)
	}
	signedIn := user.AccessToken != "" || user.RefreshToken != ""
	if signedIn && time.Now().UTC().Unix() >= user.Expiry-tokenMinTTL {
		usedAccess, usedRefresh := user.AccessToken, user.RefreshToken
		userUpdated, err := refresher.Refresh(ctx, user)
		if err != nil {
			return nil, err
		}
		if userUpdated {
			err := _store.UserRenewTokens(user, usedAccess, usedRefresh)
			if errors.Is(err, types.ErrForgeTokensOver) {
				// those stored since are the ones to use, if there are any
				user, err = _store.GetUser(userID)
			}
			if err != nil {
				return nil, fmt.Errorf("store the new token: %w", err)
			}
		}
	}
	return &refreshResult{
		AccessToken:  user.AccessToken,
		RefreshToken: user.RefreshToken,
		Expiry:       user.Expiry,
	}, nil
}

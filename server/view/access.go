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

package view

import (
	"errors"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

var (
	// The user of a request and the repos they may read are looked up again
	// after AccessTTL.
	AccessTTL = time.Minute
	// A repo whose access could not be looked up stays denied for
	// AccessBackoff.
	AccessBackoff = 30 * time.Second
)

// Access tells the repos the user of a request or stream may read, by
// perm.CanReadStored, from the repos and permissions as they are now;
// with a bot token, only those of the repos it is restricted to.
// What it found is trusted for AccessTTL; then the user and the repos
// are looked up again.
type Access struct {
	store store.Store
	user  *model.User
	// hash is the user's hash when the request started; a new one, as a
	// reset of the user's tokens makes, ends it.
	hash string
	// bot is the bot token of the request, if any; the user is then its
	// owner as the token acts.
	bot *model.BotToken

	repos   map[int64]accessEntry
	checked time.Time
}

type accessEntry struct {
	allowed bool
	until   time.Time
}

// Principal is who a request is of: a user, and the bot token it came with,
// if any, the user then its owner as the token acts.
type Principal struct {
	User *model.User
	Bot  *model.BotToken
}

// canReadStored tells whether the principal may read a repo from the stored
// permission of its user, never asking the forge: nothing of a repo a bot
// token is restricted away from.
func (p Principal) canReadStored(s store.Store, repo *model.Repo) (bool, error) {
	if p.Bot != nil && !p.Bot.AllowsRepo(repo.ID) {
		return false, nil
	}
	return perm.CanReadStored(s, p.User, repo)
}

func NewAccess(s store.Store, p Principal) *Access {
	return &Access{store: s, user: p.User, hash: p.User.Hash, bot: p.Bot, repos: make(map[int64]accessEntry), checked: time.Now()}
}

// Store is the store the access looks things up in.
func (a *Access) Store() store.Store { return a.store }

func (a *Access) Principal() Principal {
	return Principal{User: a.user, Bot: a.bot}
}

// Refresh looks the user, and the bot token, up again once AccessTTL
// passed, and forgets the repos looked up. It returns ErrUserGone once the
// user is gone or has another hash, or the bot token is not active any
// more. A bot token does not depend on the hash of its owner.
func (a *Access) Refresh() error {
	now := time.Now()
	if now.Sub(a.checked) < AccessTTL {
		return nil
	}
	if a.bot != nil {
		owner, err := bottoken.Recheck(a.store, a.bot, now)
		if _, refused := errors.AsType[*bottoken.RefusedError](err); refused {
			return ErrUserGone
		}
		if err != nil {
			log.Error().Err(err).Int64("bot_token", a.bot.ID).Msg("view: cannot look up a bot token")
			a.checked = now.Add(AccessBackoff - AccessTTL) // again after the backoff
			return nil
		}
		a.user = owner
		a.checked = now
		clear(a.repos)
		return nil
	}
	user, err := a.store.GetUser(a.user.ID)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		return ErrUserGone
	case err == nil && user.Hash != a.hash:
		return ErrUserGone
	case err != nil:
		log.Error().Err(err).Str("user", a.user.Login).Msg("view: cannot look up the user")
		a.checked = time.Now().Add(AccessBackoff - AccessTTL) // again after the backoff
		return nil
	}
	a.user = user
	a.checked = time.Now()
	clear(a.repos)
	return nil
}

// Allowed tells whether the user may read the repo with the id.
func (a *Access) Allowed(repoID int64) (bool, error) {
	if err := a.Refresh(); err != nil {
		return false, err
	}
	if entry, ok := a.repos[repoID]; ok && time.Now().Before(entry.until) {
		return entry.allowed, nil
	}
	repo, err := a.store.GetRepo(repoID)
	if err != nil {
		if !errors.Is(err, types.ErrRecordNotExist) {
			log.Error().Err(err).Int64("repo", repoID).Msg("view: cannot look up a repo")
		}
		a.deny(repoID)
		return false, nil
	}
	return a.canRead(repo), nil
}

// canRead tells whether the user may read the repo, from the stored
// permission: a stream never asks the forge.
func (a *Access) canRead(repo *model.Repo) bool {
	allowed, err := a.Principal().canReadStored(a.store, repo)
	if err != nil {
		log.Error().Err(err).Int64("repo", repo.ID).Msg("view: cannot look up a permission")
		a.deny(repo.ID)
		return false
	}
	a.repos[repo.ID] = accessEntry{allowed: allowed, until: a.checked.Add(AccessTTL)}
	return allowed
}

// CanPush tells whether the user may push to the repo by the permission
// stored, as the routes that need push count it; a bot token also needs
// the restart scope, its owner's permission counting. An error is none.
func (a *Access) CanPush(repo *model.Repo) bool {
	if a.bot != nil && (!a.bot.HasScope(model.BotScopeRestart) || !a.bot.AllowsRepo(repo.ID)) {
		return false
	}
	if a.user == nil {
		return false
	}
	stored, err := a.store.PermFind(a.user, repo)
	if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		log.Error().Err(err).Int64("repo", repo.ID).Msg("view: cannot look up a permission")
		return false
	}
	return perm.EffectivePerm(a.user, repo, stored).Push
}

// CachedAllowed tells whether the user may read the repo by what was looked
// up and is still trusted, without a look up: false when nothing is.
func (a *Access) CachedAllowed(repoID int64) bool {
	if time.Since(a.checked) >= AccessTTL {
		return false
	}
	entry, ok := a.repos[repoID]
	return ok && entry.allowed && time.Now().Before(entry.until)
}

// deny denies the repo for AccessBackoff.
func (a *Access) deny(repoID int64) {
	a.repos[repoID] = accessEntry{until: time.Now().Add(AccessBackoff)}
}

// FindRepo finds a repo by id or full name the user may read.
func (a *Access) FindRepo(ref string) (*model.Repo, error) {
	if err := a.Refresh(); err != nil {
		return nil, err
	}
	var repo *model.Repo
	var err error
	if id, parseErr := strconv.ParseInt(ref, 10, 64); parseErr == nil {
		repo, err = a.store.GetRepo(id)
	} else {
		repo, err = a.store.GetRepoName(ref)
	}
	if err != nil {
		return nil, notFoundOr(err)
	}
	if !a.canRead(repo) {
		return nil, ErrNotFound
	}
	return repo, nil
}

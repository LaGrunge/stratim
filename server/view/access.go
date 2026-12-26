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
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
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

	repos map[int64]accessEntry
	// perms are the stored permissions of the user looked up, by repo id;
	// nil for a repo without one. They are trusted as long as repos.
	perms   map[int64]*model.Perm
	checked time.Time
	due     []int64
	dueOrgs []*model.Org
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

func NewAccess(s store.Store, p Principal) *Access {
	a := &Access{store: s, user: p.User, bot: p.Bot, repos: make(map[int64]accessEntry), perms: make(map[int64]*model.Perm), checked: time.Now()}
	if p.User != nil {
		a.hash = p.User.Hash
	}
	return a
}

// Store is the store the access looks things up in.
func (a *Access) Store() store.Store { return a.store }

func (a *Access) Principal() Principal {
	return Principal{User: a.user, Bot: a.bot}
}

// login is the login of the user, "" of nobody.
func (a *Access) login() string {
	if a.user == nil {
		return ""
	}
	return a.user.Login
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
		clear(a.perms)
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
	clear(a.perms)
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
// permission, as perm.CanReadStored tells it: a stream never asks the forge.
func (a *Access) canRead(repo *model.Repo) bool {
	allowed, err := a.canReadStored(repo)
	if err != nil {
		log.Error().Err(err).Int64("repo", repo.ID).Msg("view: cannot look up a permission")
		a.deny(repo.ID)
		return false
	}
	a.repos[repo.ID] = accessEntry{allowed: allowed, until: a.checked.Add(AccessTTL)}
	return allowed
}

// canReadStored is perm.CanReadStored by the permissions looked up: one
// not looked up yet is read.
func (a *Access) canReadStored(repo *model.Repo) (bool, error) {
	if a.bot != nil && !a.bot.AllowsRepo(repo.ID) {
		return false, nil
	}
	return perm.CanReadWith(a.user, repo, func() (*model.Perm, error) { return a.storedPerm(repo) })
}

// storedPerm is the stored permission of the user on the repo, nil for
// none: as looked up, or read.
func (a *Access) storedPerm(repo *model.Repo) (*model.Perm, error) {
	if stored, ok := a.perms[repo.ID]; ok {
		return stored, nil
	}
	stored, err := a.store.PermFind(a.user, repo)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		stored = nil
	case err != nil:
		return nil, err
	}
	a.perms[repo.ID] = stored
	return stored, nil
}

// primePerms looks up the stored permissions of the user on the repos not
// looked up yet in one read, for canRead and CanPush to find. A read that
// fails leaves them to be read one by one.
func (a *Access) primePerms(repos []*model.Repo) {
	if a.user == nil {
		return
	}
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		if _, ok := a.perms[repo.ID]; !ok {
			ids = append(ids, repo.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	found, err := a.store.PermFindMany(a.user, ids)
	if err != nil {
		log.Error().Err(err).Msg("view: cannot look up the permissions of repos")
		return
	}
	for _, id := range ids {
		a.perms[id] = found[id] // nil: none stored
	}
}

// CanPush tells whether the user may push to the repo by the permission
// stored, as the routes that need push count it; a bot token also needs
// the restart scope, its owner's permission counting. One too old to act by is
// none, and is told by Due; an error is none.
func (a *Access) CanPush(repo *model.Repo) bool {
	if !a.TellsValues() {
		return false // whatever the forge tells
	}
	is, _ := a.ofUser(repo)
	return is.Push
}

// TellsValues tells whether the values of variables may be told, if the user may push: a
// bot token needs the scope to start something with them.
func (a *Access) TellsValues() bool {
	return a.bot == nil || a.bot.HasScope(model.BotScopeRestart)
}

// ReadsAsPusher tells whether what those who may push to the repo see of its settings is
// told: its crons, and that there are secrets and registries, by name. A bot token reads
// by the push of its owner, whatever its scopes: they are for what it changes, see
// CanPush. Values, as of variables, are told by CanPush.
func (a *Access) ReadsAsPusher(repo *model.Repo) bool {
	is, _ := a.ofUser(repo)
	return is.Push
}

// ofUser is what the user, whatever token they use, may do on the repo by a permission
// that is not too old, with how far the one stored can be relied on. One that is not
// fresh is told by Due.
func (a *Access) ofUser(repo *model.Repo) (*model.Perm, perm.State) {
	state := perm.Fresh
	is := a.effectiveOfUser(repo, func(stored *model.Perm) *model.Perm {
		now := time.Now()
		state = perm.StateOf(a.user, repo, stored, now)
		if state != perm.Fresh && !slices.Contains(a.due, repo.ID) {
			a.due = append(a.due, repo.ID)
		}
		return perm.ToActBy(a.user, repo, stored, now)
	})
	return is, state
}

// Due are the repos whose rights the answer needed, and the forge is to be asked
// for again.
func (a *Access) Due() []int64 { return a.due }

// DueOrgs are the organizations of which the answer needed the rights, and the forge is
// to be asked for again.
func (a *Access) DueOrgs() []*model.Org { return a.dueOrgs }

// effective is what the principal may do on the repo, but read it, by what of the
// permission stored counts, nil for none. A bot token administers nothing, and
// pushes with the restart scope only.
func (a *Access) effective(repo *model.Repo, counts func(stored *model.Perm) *model.Perm) *model.Perm {
	is := a.effectiveOfUser(repo, counts)
	if a.bot != nil {
		is.Push, is.Admin = is.Push && a.bot.HasScope(model.BotScopeRestart), false
	}
	return is
}

// effectiveOfUser is effective of the user whose the token is, on the repos the token
// may use.
func (a *Access) effectiveOfUser(repo *model.Repo, counts func(stored *model.Perm) *model.Perm) *model.Perm {
	if a.user == nil || a.bot != nil && !a.bot.AllowsRepo(repo.ID) {
		return new(model.Perm)
	}
	stored, err := a.storedPerm(repo)
	if err != nil {
		log.Error().Err(err).Int64("repo", repo.ID).Msg("view: cannot look up a permission")
		return new(model.Perm)
	}
	return perm.EffectivePerm(a.user, repo, counts(stored))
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

// lookUp reads the repos of refs, ids or full names, and the permissions on them
// at once; a name may be that of repos of several forges. One not found, as under a
// name it had before, is left out.
func (a *Access) lookUp(refs []string) ([]*model.Repo, error) {
	var ids []int64
	var names []string
	for _, ref := range refs {
		if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
			ids = append(ids, id)
		} else {
			names = append(names, ref)
		}
	}
	repos, err := a.store.RepoFindMany(ids, names)
	if err != nil {
		return nil, err
	}
	if len(repos) > 1 {
		a.primePerms(repos)
	}
	return repos, nil
}

// finder is FindRepo for refs, their repos and permissions read at once: only one
// not found so is looked up by itself.
func (a *Access) finder(refs []string) (func(ref string) (*model.Repo, error), error) {
	if err := a.Refresh(); err != nil {
		return nil, err
	}
	repos, err := a.lookUp(refs)
	if err != nil {
		return nil, err
	}
	found := make(map[string]*model.Repo, len(repos)+len(repos))
	for _, repo := range repos {
		found[strconv.FormatInt(repo.ID, 10)] = repo
		name := strings.ToLower(repo.FullName)
		found[name] = a.nearer(found[name], repo)
	}
	return func(ref string) (*model.Repo, error) {
		repo := found[strings.ToLower(ref)]
		if repo == nil {
			if _, err := strconv.ParseInt(ref, 10, 64); err == nil {
				return nil, ErrNotFound
			}
			// it may have had the name before
			if repo, err = a.store.GetRepoName(ref); err != nil {
				return nil, notFoundOr(err)
			}
		}
		if !a.canRead(repo) {
			return nil, ErrNotFound
		}
		return repo, nil
	}, nil
}

// nearer is the one of two repos of one name, on two forges, that the user means:
// the one they may read, then that of their own forge, then the first there was. The
// first given may be nil.
func (a *Access) nearer(x, y *model.Repo) *model.Repo {
	if x == nil {
		return y
	}
	of := func(is func(*model.Repo) bool) int {
		switch isX, isY := is(x), is(y); {
		case isX == isY:
			return 0
		case isX:
			return -1
		}
		return 1
	}
	if cmp.Or(
		of(a.canRead),
		of(func(repo *model.Repo) bool { return repo.ForgeID == a.user.ForgeID }),
		cmp.Compare(x.ID, y.ID),
	) > 0 {
		return y
	}
	return x
}

// FindRepo finds a repo by id or full name the user may read.
func (a *Access) FindRepo(ref string) (*model.Repo, error) {
	find, err := a.finder([]string{ref})
	if err != nil {
		return nil, err
	}
	return find(ref)
}

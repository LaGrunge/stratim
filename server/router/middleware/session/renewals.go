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

package session

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// The rights of a user on a repo, or in an organization, are renewed once in
	// renewalPause at most, whether the forge answered or not.
	renewalPause = 30 * time.Second
	// The forge has renewalTimeout to tell those on one.
	renewalTimeout = 10 * time.Second
	// At most maxRenewals run at once, each asking the forge one thing at a time,
	// and maxOfUser of a user. One more is dropped: a later request has it done.
	maxRenewals = 16
	maxOfUser   = 2
)

// Renewals ask the forge for the rights of users beside the requests that
// show them, which do not wait for it: a later request has what it told.
type Renewals struct {
	timeout time.Duration
	now     func() time.Time

	mu sync.Mutex
	// free is when the rights of a key may be asked for again; zero as long as a
	// renewal has them
	free map[renewalKey]time.Time
	// all are the renewals that run, ofUser those of a user
	all     int
	ofUser  map[int64]int
	running sync.WaitGroup
}

type renewalKey struct {
	userID int64
	kind   string
	id     int64
}

// NewRenewals gives renewals, none of which runs.
func NewRenewals() *Renewals {
	return &Renewals{timeout: renewalTimeout, now: time.Now, free: make(map[renewalKey]time.Time), ofUser: make(map[int64]int)}
}

// Repos renews the rights of the user of the request on the repos, those that
// are to be synced: with a bot token those of its owner, by which it acts, on the repos
// it may use.
func (r *Renewals) Repos(c *gin.Context, ids ...int64) {
	s := store.FromContext(c)
	if bot := Bot(c); bot != nil {
		ids = slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return !bot.AllowsRepo(id) })
	}
	renew(r, c, "repo", ids, func(id int64) int64 { return id }, func(ctx context.Context, user *model.User, id int64) error {
		repo, err := s.GetRepo(id)
		if err != nil {
			return err
		}
		_, err = LoadPerm(ctx, s, RepoForge(repo), user, repo, r.now())
		return err
	})
}

// Orgs renews the rights of the user of the request in the organizations. A bot token
// acts in none.
func (r *Renewals) Orgs(c *gin.Context, orgs ...*model.Org) {
	if Bot(c) != nil {
		return
	}
	renew(r, c, "org", orgs, func(org *model.Org) int64 { return org.ID }, func(ctx context.Context, user *model.User, org *model.Org) error {
		_, err := OrgPerm(ctx, user, org)
		return err
	})
}

// Wait waits for the renewals that run.
func (r *Renewals) Wait() { r.running.Wait() }

// start takes those of the keys that are free, for a renewal to run: none when too
// many run.
func (r *Renewals) start(userID int64, keys []renewalKey) []renewalKey {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	maps.DeleteFunc(r.free, func(_ renewalKey, at time.Time) bool { return !at.IsZero() && !now.Before(at) })
	if r.all >= maxRenewals || r.ofUser[userID] >= maxOfUser {
		return nil
	}
	var taken []renewalKey
	for _, key := range keys {
		if _, busy := r.free[key]; !busy {
			r.free[key] = time.Time{}
			taken = append(taken, key)
		}
	}
	if len(taken) > 0 {
		r.all++
		r.ofUser[userID]++
	}
	return taken
}

// asked starts the pause of a key.
func (r *Renewals) asked(key renewalKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.free[key] = r.now().Add(renewalPause)
}

// end ends a renewal, and frees the keys it did not come to: one asked for may be
// another's by now.
func (r *Renewals) end(userID int64, left []renewalKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, key := range left {
		delete(r.free, key)
	}
	r.all--
	if r.ofUser[userID]--; r.ofUser[userID] == 0 {
		delete(r.ofUser, userID)
	}
}

func renew[T any](r *Renewals, c *gin.Context, kind string, all []T, id func(T) int64, ask func(context.Context, *model.User, T) error) {
	if User(c) == nil || len(all) == 0 {
		return
	}
	user := *User(c)
	keys, of := make([]renewalKey, 0, len(all)), make(map[renewalKey]T, len(all))
	for _, one := range all {
		key := renewalKey{user.ID, kind, id(one)}
		keys, of[key] = append(keys, key), one
	}
	keys = r.start(user.ID, keys)
	if len(keys) == 0 {
		return
	}
	// the request ends before them, the server does not
	ctx, cancel := context.WithCancelCause(store.InjectToContext(context.WithoutCancel(c.Request.Context()), store.FromContext(c)))
	stopping := middleware.StoppingOf(c)
	r.running.Go(func() {
		defer cancel(nil)
		left := keys
		defer func() { r.end(user.ID, left) }()
		defer func() {
			if v := recover(); v != nil { // no request is there to end by it
				log.Error().Interface("panic", v).Str("of", kind).Msg("renewing the rights of a user panicked")
			}
		}()
		go func() {
			select {
			case <-stopping:
				cancel(errors.New("the server stops"))
			case <-ctx.Done():
			}
		}()
		for _, key := range keys {
			if ctx.Err() != nil {
				return
			}
			left = left[1:]
			err := func() error {
				defer r.asked(key)
				ctx, cancel := context.WithTimeout(ctx, r.timeout)
				defer cancel()
				return ask(ctx, &user, of[key])
			}()
			if err != nil {
				log.Warn().Err(err).Str("user", user.Login).Str("of", kind).Int64("id", key.id).
					Msg("cannot renew the rights of a user: they stay as they were told")
			}
		}
	})
}

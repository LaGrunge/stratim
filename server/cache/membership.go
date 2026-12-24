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

package cache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// MembershipService is a service to check for user membership.
type MembershipService interface {
	// Get returns if the user is a member of the organization.
	Get(ctx context.Context, _forge forge.Forge, u *model.User, org string) (*model.OrgPerm, error)
	// Known is what the forge last told, and when, without asking it: nil if it
	// was not asked since the server started. Fresh tells that Get would not
	// ask it either.
	Known(u *model.User, org string) (perm *model.OrgPerm, at time.Time, fresh bool)
}

// membershipTTL is how long Get takes what the forge told for true.
const membershipTTL = 10 * time.Minute

type membershipCache struct {
	// told is what the forge told of each user and organization, by
	// membershipKey
	told sync.Map
	now  func() time.Time
}

type membershipKey struct {
	// the ID of the user, as ForgeRemoteID is only unique per forge: the
	// permissions of one forge are not those of another
	userID int64
	org    string
}

type membership struct {
	perm *model.OrgPerm
	at   time.Time
}

// NewMembershipService creates a new membership service.
func NewMembershipService() MembershipService {
	return &membershipCache{now: time.Now}
}

func (c *membershipCache) Known(u *model.User, org string) (*model.OrgPerm, time.Time, bool) {
	told, ok := c.told.Load(membershipKey{u.ID, org})
	if !ok {
		return nil, time.Time{}, false
	}
	is, _ := told.(membership)
	return is.perm, is.at, c.now().Sub(is.at) < membershipTTL
}

// Get returns if the user is a member of the organization.
func (c *membershipCache) Get(ctx context.Context, _forge forge.Forge, u *model.User, org string) (*model.OrgPerm, error) {
	if perm, _, fresh := c.Known(u, org); fresh {
		return perm, nil
	}

	asked := c.now()
	perm, err := _forge.OrgMembership(ctx, u, org)
	switch {
	case errors.Is(err, forge_types.ErrNotImplemented):
		log.Debug().Msg("Could not check user org membership as forge adapter did not implement it")
		perm = nil
	case err != nil:
		return nil, err
	}
	if perm == nil {
		perm = new(model.OrgPerm)
	}
	// what the forge told when it was asked later is not written over
	key, is := membershipKey{u.ID, org}, membership{perm: perm, at: asked}
	for {
		old, told := c.told.LoadOrStore(key, is)
		if !told {
			return perm, nil
		}
		if newer, _ := old.(membership); newer.at.After(asked) {
			return newer.perm, nil
		}
		if c.told.CompareAndSwap(key, old, is) {
			return perm, nil
		}
	}
}

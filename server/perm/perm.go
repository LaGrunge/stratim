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

// Package perm tells what a user may do on a repo from their stored
// permission, without HTTP: the checks the API and the views share.
package perm

import (
	"errors"
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// SyncInterval is how long the stored permission of a user on a repo is used
// before the forge of the repo is asked for it again.
const SyncInterval = time.Hour

// NeedsSync tells whether the stored permission of a user on a repo is to be
// synced from the repo's forge before it is used: it is older than
// SyncInterval. Admins, guests and users of another forge are never synced:
// the token of a user of another forge must not be sent to it.
func NeedsSync(user *model.User, repo *model.Repo, perm *model.Perm, now time.Time) bool {
	return user != nil && !user.Admin && user.ForgeID == repo.ForgeID &&
		time.Unix(perm.Synced, 0).Add(SyncInterval).Before(now)
}

// ToActBy is what of the stored permission of a user on a repo, nil for none,
// anything goes by that lets them act, or shows what a reader may not see, when the
// forge is not asked or does not answer: one that is to be synced lets them read
// only. What is merely told of it is told as it is stored, with its StateOf.
func ToActBy(user *model.User, repo *model.Repo, stored *model.Perm, now time.Time) *model.Perm {
	is := new(model.Perm)
	if stored != nil {
		*is = *stored
	}
	if NeedsSync(user, repo, is, now) {
		is.Push, is.Admin = false, false
	}
	return is
}

// State tells how far what the forge told a user may do can be relied on. The
// server checks it again whenever it is used.
type State string

const (
	// Fresh: the server acts by it as it is.
	Fresh State = "fresh"
	// Stale was told by the forge a while ago: it is asked again before it is used,
	// and may tell something else.
	Stale State = "stale"
	// Unknown was never told by the forge: the user may do what everybody may, and
	// perhaps more.
	Unknown State = "unknown"
)

// StateOf is how far the stored permission of a user on a repo, nil for none, can
// be relied on.
func StateOf(user *model.User, repo *model.Repo, perm *model.Perm, now time.Time) State {
	switch {
	case perm == nil && NeedsSync(user, repo, new(model.Perm), now):
		return Unknown
	case perm != nil && NeedsSync(user, repo, perm, now):
		return Stale
	}
	return Fresh
}

// OwnOrg tells whether the organization is the user's: the one they are given, unless it
// is of another owner of the forge.
func OwnOrg(user *model.User, org *model.Org) bool {
	return user.OrgID != 0 && user.OrgID == org.ID && (!org.ForgeRemoteID.IsValid() || org.ForgeRemoteID == user.ForgeRemoteID)
}

// InOrg is what a user may do in an organization: all in their own, and an admin
// of the server in every one; else what their forge tells, which ofForge gives.
func InOrg(user *model.User, org *model.Org, ofForge func() (*model.OrgPerm, error)) (*model.OrgPerm, error) {
	if OwnOrg(user, org) || user.Admin {
		return &model.OrgPerm{Member: true, Admin: true}, nil
	}

	// orgs of other forges can share a name with orgs of the user's
	// forge, so a membership looked up on the user's forge proves
	// nothing about them
	if org.ForgeID != user.ForgeID {
		return new(model.OrgPerm), nil
	}

	perm, err := ofForge()
	if err != nil || perm == nil {
		return new(model.OrgPerm), err
	}
	return perm, nil
}

// EffectivePerm is what a user may do on a repo given their stored
// permission: an admin everything; anyone pull a public repo, and a logged
// in user an internal one. The perm given may be nil; it is not changed.
func EffectivePerm(user *model.User, repo *model.Repo, perm *model.Perm) *model.Perm {
	effective := new(model.Perm)
	if perm != nil {
		*effective = *perm
	}
	if user != nil && user.Admin {
		effective.Pull = true
		effective.Push = true
		effective.Admin = true
	}
	if is := repo.Visibility(); is == model.VisibilityPublic || (is == model.VisibilityInternal && user != nil) {
		effective.Pull = true
	}
	return effective
}

// CanRead tells whether a user may read a repo, its pipelines and their
// events, given their stored permission.
func CanRead(user *model.User, repo *model.Repo, perm *model.Perm) bool {
	return EffectivePerm(user, repo, perm).Pull
}

// CanReadStored tells whether a user may read a repo from the permission
// stored, without asking the forge: a permission older than
// SyncInterval counts as LoadPerm counts it when the forge cannot
// confirm it, which keeps pull. No stored permission is none.
func CanReadStored(s store.Store, user *model.User, repo *model.Repo) (bool, error) {
	return CanReadWith(user, repo, func() (*model.Perm, error) {
		perm, err := s.PermFind(user, repo)
		switch {
		case errors.Is(err, types.ErrRecordNotExist):
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("find the permission of %s on %s: %w", user.Login, repo.FullName, err)
		}
		return perm, nil
	})
}

// CanReadWith is CanReadStored by the stored permission stored gives, nil
// for none; it is asked only of a user that is not an admin, on a repo not
// anyone may read.
func CanReadWith(user *model.User, repo *model.Repo, stored func() (*model.Perm, error)) (bool, error) {
	if CanRead(user, repo, nil) { // an admin, or a repo anyone may read
		return true, nil
	}
	if user == nil {
		return false, nil
	}
	perm, err := stored()
	if err != nil {
		return false, err
	}
	return CanRead(user, repo, perm), nil
}

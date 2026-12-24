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
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// PermNeedsSync is perm.NeedsSync.
func PermNeedsSync(user *model.User, repo *model.Repo, stored *model.Perm, now time.Time) bool {
	return perm.NeedsSync(user, repo, stored, now)
}

// EffectivePerm is perm.EffectivePerm.
func EffectivePerm(user *model.User, repo *model.Repo, stored *model.Perm) *model.Perm {
	return perm.EffectivePerm(user, repo, stored)
}

// CanRead is perm.CanRead.
func CanRead(user *model.User, repo *model.Repo, stored *model.Perm) bool {
	return perm.CanRead(user, repo, stored)
}

// CanReadStored is perm.CanReadStored.
func CanReadStored(s store.Store, user *model.User, repo *model.Repo) (bool, error) {
	return perm.CanReadStored(s, user, repo)
}

// LoadPerm gives the stored permission of a user on a repo, synced from the
// repo's forge first when PermNeedsSync says so. That the repo is not there for
// them, or that they have no access, is an answer too. When the forge gives none, the
// permission is that of perm.ToActBy for this once: what is stored stays what the
// forge told, and it is asked again next time. The forge is got only to sync. Of
// an admin or a guest, it gives an empty permission: EffectivePerm completes it.
func LoadPerm(ctx context.Context, s store.Store, getForge func() (forge.Forge, error), user *model.User, repo *model.Repo, now time.Time) (*model.Perm, error) {
	if user == nil || user.Admin {
		return new(model.Perm), nil
	}

	stored, err := s.PermFind(user, repo)
	known := err == nil
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		stored = new(model.Perm)
	case err != nil:
		log.Error().Err(err).Msgf("error fetching permission for %s %s", user.Login, repo.FullName)
		return new(model.Perm), nil
	}
	if !PermNeedsSync(user, repo, stored, now) {
		return stored, nil
	}

	told, err := askPerm(ctx, s, getForge, user, repo)
	switch {
	case err != nil:
		if stored.Push || stored.Admin {
			log.Warn().Err(err).Msgf("could not sync user permission for %s %s, falling back to read only",
				user.Login, repo.FullName)
		}
		return perm.ToActBy(user, repo, stored, now), nil
	case told == nil && !known:
		// none, as nothing stored tells: asked again next time, for the repo may be
		// shared with them any moment
		return new(model.Perm), nil
	}
	is := model.Perm{UserID: user.ID, RepoID: repo.ID, Synced: now.Unix()}
	if told != nil {
		is.Pull, is.Push, is.Admin = told.Pull, told.Push, told.Admin
	}
	if err := s.PermUpsert(&is); err != nil {
		return nil, fmt.Errorf("store the permission of %s on %s: %w", user.Login, repo.FullName, err)
	}
	log.Debug().Msgf("synced user permission for %s %s", user.Login, repo.FullName)
	// a sync since may have told something else, or have taken it away
	switch stored, err = s.PermFind(user, repo); {
	case errors.Is(err, types.ErrRecordNotExist):
		return new(model.Perm), nil
	case err != nil:
		return nil, fmt.Errorf("find the permission of %s on %s: %w", user.Login, repo.FullName, err)
	}
	return stored, nil
}

// permAskTime is how long the forge has to tell what a user may do.
var permAskTime = 10 * time.Second

// askPerm asks the forge what the user may do on the repo: nil when it tells they
// have no access. An error is no answer.
func askPerm(ctx context.Context, s store.Store, getForge func() (forge.Forge, error), user *model.User, repo *model.Repo) (*model.Perm, error) {
	_forge, err := getForge()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, permAskTime)
	defer cancel()
	// the user may be away for long, and a bot token, or a renewal, ask with theirs
	forge.Refresh(ctx, _forge, s, user)
	is, err := _forge.Repo(ctx, user, repo.ForgeRemoteID, repo.Owner, repo.Name)
	switch {
	case errors.Is(err, forge_types.ErrRepoNotFound), errors.Is(err, forge_types.ErrRepoDenied):
		return nil, nil //nolint:nilnil
	case err != nil:
		return nil, err
	case is.Perm == nil:
		return new(model.Perm), nil
	}
	return is.Perm, nil
}

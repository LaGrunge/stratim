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

package webhook

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// OwnerRefused is why a repo is not followed to the owner or the name the forge tells:
// a person is to settle it.
type OwnerRefused struct{ Reason string }

func (e *OwnerRefused) Error() string { return e.Reason }

var (
	errNameTaken   = &OwnerRefused{"The repository has another name on the forge, which another repository has here."}
	errOtherOwner  = &OwnerRefused{"The repository has an owner on the forge whose name another owner has here. If that one is gone, delete its organization here."}
	errOwnerUntold = &OwnerRefused{"The server cannot tell that the organization with the name of the repository's owner is that owner's. Delete that organization here if it is another's, else remove the repository here and enable it again."}
)

// provers is how many repos of an organization the forge is asked for to tell whose it is.
const provers = 5

// refusals are the reasons Follow notes, until it succeeds.
var refusals = []string{errNameTaken.Reason, errOtherOwner.Reason, errOwnerUntold.Reason}

// Follow takes over the name and the owner a repo has on its forge: each change of them
// here goes through it. Told is the answer of the forge to the server, never what a
// webhook says. The old name leads to the repo still, and it is of the organization of
// its owner, see orgOf. Nothing is changed when that cannot be told; an OwnerRefused is
// noted with the repo.
func Follow(ctx context.Context, s store.Store, f forge.Forge, user *model.User, repo, told *model.Repo, by model.ChangedBy) error {
	err := follow(ctx, s, f, user, repo, told, by)
	is := repo.ForgeCheck
	if refused, ok := errors.AsType[*OwnerRefused](err); ok {
		is.State, is.Reason = model.ForgeUnchecked, refused.Reason
	} else if _, checks := f.(forge.RepoChecker); err == nil && !checks && slices.Contains(refusals, is.Reason) {
		is.Reason = reasonNoCheck
	}
	if is != repo.ForgeCheck {
		if err := s.RepoForgeChecked(repo.ID, is, nil); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot note how a repo stands with its forge")
		}
		repo.ForgeCheck = is
	}
	return err
}

func follow(ctx context.Context, s store.Store, f forge.Forge, user *model.User, repo, told *model.Repo, by model.ChangedBy) error {
	org, renamed, err := orgOf(ctx, s, f, user, repo, told)
	if err != nil {
		return fmt.Errorf("cannot tell the organization of %s: %w", told.FullName, err)
	}
	if told.FullName == repo.FullName && org.ID == repo.OrgID && !renamed {
		return nil
	}
	to := model.RepoPlace{Owner: told.Owner, Name: told.Name, FullName: told.FullName, OrgID: org.ID}
	if renamed {
		to.OrgRenamed = org.ForgeRemoteID
	}
	err = s.RepoMove(repo.ID, to, by)
	if errors.Is(err, store_types.ErrInsertDuplicateDetected) {
		err = errNameTaken
	}
	if err != nil {
		return fmt.Errorf("cannot take over the name %s: %w", to.FullName, err)
	}
	log.Info().Str("repo", repo.FullName).Str("now", to.FullName).Bool("org-renamed", renamed).Msg("a repo has another place on its forge")
	wasOrg := repo.OrgID
	repo.Owner, repo.Name, repo.FullName, repo.OrgID = to.Owner, to.Name, to.FullName, to.OrgID
	if reader := server.Config.Services.Pulls; reader != nil && repo.IsActive && repo.OrgID != wasOrg {
		if err := reader.Judge(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot have the pull requests judged by the settings of another organization at once")
		}
	}
	return nil
}

// OrgOfNew is the organization of the owner the forge told of a repo that is enabled for
// the first time.
func OrgOfNew(ctx context.Context, s store.Store, f forge.Forge, user *model.User, told *model.Repo) (*model.Org, error) {
	org, _, err := orgOf(ctx, s, f, user, new(model.Repo), told)
	return org, err
}

// orgOf tells whose the repo is, as the forge told the server of it: the organization
// with the ID of its owner, renamed when it has another name here; else that with the
// name of the owner, once it is told to be the owner's, whose ID it is given; else one
// that is made. An OwnerRefused when that is not known.
func orgOf(ctx context.Context, s store.Store, f forge.Forge, user *model.User, repo, told *model.Repo) (org *model.Org, renamed bool, err error) {
	if told.Owner == "" || told.FullName != told.Owner+"/"+told.Name {
		return nil, false, fmt.Errorf("the forge told the name %q of %q of the owner %q", told.FullName, told.Name, told.Owner)
	}
	id := told.OwnerRemoteID
	named, err := s.OrgFindByName(told.Owner, told.ForgeID)
	isNamed := err == nil
	if err != nil && !errors.Is(err, store_types.ErrRecordNotExist) {
		return nil, false, err
	}
	if id.IsValid() {
		org, err = s.OrgFindByRemoteID(told.ForgeID, id)
		if err == nil && isNamed && named.ID != org.ID {
			return nil, false, errOtherOwner
		}
		if !errors.Is(err, store_types.ErrRecordNotExist) {
			return org, !isNamed, err
		}
	}
	switch {
	case !isNamed:
		org, err = makeOrg(ctx, s, f, user, told)
		return org, false, err
	case id.IsValid() && named.ForgeRemoteID.IsValid():
		return nil, false, errOtherOwner
	case !id.IsValid() && (repo.ID == 0 || repo.OrgID == named.ID):
		return named, false, nil // the forge tells no more than the name
	case repo.OrgID == named.ID && repo.ForgeRemoteID == told.ForgeRemoteID && strings.EqualFold(repo.Owner, told.Owner):
		// the first ID told of the owner it has
	default:
		if err := proveOwner(ctx, s, f, user, named, repo, told); err != nil {
			return nil, false, err
		}
	}
	if id.IsValid() {
		err = s.OrgSetRemoteID(named.ID, id)
	}
	return named, false, err
}

func makeOrg(ctx context.Context, s store.Store, f forge.Forge, user *model.User, told *model.Repo) (*model.Org, error) {
	org, err := f.Org(ctx, user, told.Owner)
	if err != nil {
		return nil, fmt.Errorf("cannot get the owner %s: %w", told.Owner, err)
	}
	if told.OwnerRemoteID.IsValid() {
		if org.ForgeRemoteID.IsValid() && org.ForgeRemoteID != told.OwnerRemoteID {
			return nil, errOtherOwner // the name went on meanwhile
		}
		org.ForgeRemoteID = told.OwnerRemoteID
	}
	org.ForgeID = told.ForgeID
	// one that was made meanwhile is found the next time
	return org, s.OrgCreate(org)
}

// proveOwner is nil when the organization, which has the name of the owner told of the
// repo, is that owner's: as nothing is of another in it, or as the forge tells the same
// owner of another repo of it now.
func proveOwner(ctx context.Context, s store.Store, f forge.Forge, user *model.User, org *model.Org, repo, told *model.Repo) error {
	if empty, err := s.OrgIsEmpty(org.ID, told.OwnerRemoteID); err != nil || empty {
		return err
	}
	repos, err := s.OrgRepoList(org, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: provers + 1}})
	if err != nil {
		return err
	}
	for _, other := range repos {
		if other.ID == repo.ID || !other.ForgeRemoteID.IsValid() {
			continue
		}
		is, err := repoToldBy(ctx, f, user, other, other.Owner, other.Name)
		switch {
		case errors.Is(err, types.ErrRateLimited):
			return err
		case errors.Is(err, types.ErrRepoNotFound), errors.Is(err, types.ErrRepoDenied), errors.Is(err, types.ErrTokenRefused):
			continue // the user may not see it
		case err != nil:
			return err
		case strings.EqualFold(is.Owner, told.Owner) && is.OwnerRemoteID == told.OwnerRemoteID:
			return nil
		}
	}
	return errOwnerUntold
}

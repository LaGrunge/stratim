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
	"strings"
	"sync"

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

// thenAgain is told with a refusal noted: no pipeline is made of the webhooks meanwhile.
const thenAgain = " Once it is settled, push again, or have the forge deliver its webhook again."

func nameTaken(fullName string) error {
	return &OwnerRefused{"The repository is called " + fullName + " on the forge, and another repository has that name here. If that one is gone, remove it here; if it has another name too, press \"Connect again\" in its settings."}
}

func orgNameTaken(name string) error {
	return &OwnerRefused{"The organization of the repository is called " + name + " on the forge, and another organization has that name here. An administrator of the server is to settle which one is to have it."}
}

func ownerUntold(name string) error {
	return &OwnerRefused{"The server cannot tell that the organization " + name + " here is of the owner the repository has on the forge. An administrator of the server is to settle whose it is."}
}

func nameWentOn(name string) error {
	return &OwnerRefused{"The name " + name + " went to another owner on the forge while the server looked. Press \"Connect again\" in the settings of the repository."}
}

// otherOwner tells of the organization that has the name of the owner told of a repo,
// and is of another; id is that of the owner told.
func otherOwner(s store.Store, org *model.Org, id model.ForgeRemoteID) error {
	empty, err := s.OrgIsEmpty(org.ID, id)
	if err != nil {
		return err
	}
	what := "An administrator of the server is to settle whose it is."
	if empty {
		what = "Nothing is of it: an administrator of the server can delete it."
	}
	return &OwnerRefused{"The organization " + org.Name + " here is of another owner of the forge than the repository, who had the name before. " + what}
}

// provers is how many repos of an organization the forge is asked for to tell whose it is.
const provers = 5

// repoLocks has a *sync.Mutex of each repo, by id.
var repoLocks sync.Map

func repoLock(id int64) *sync.Mutex {
	lock, _ := repoLocks.LoadOrStore(id, new(sync.Mutex))
	mutex, _ := lock.(*sync.Mutex)
	return mutex
}

// LockRepo holds back others that connect the repo with its forge or turn it off, until
// unlock: the repo is to be read again after it.
func LockRepo(id int64) (unlock func()) {
	lock := repoLock(id)
	lock.Lock()
	return lock.Unlock
}

// Follow takes over the name and the owner a repo has on its forge: each change of them
// here goes through it. Told is the answer of the forge to the server, never what a
// webhook says. The old name leads to the repo still, and it is of the organization of
// its owner, see orgOf. Nothing is changed when that cannot be told; an OwnerRefused is
// noted with the repo.
func Follow(ctx context.Context, s store.Store, f forge.Forge, user *model.User, repo, told *model.Repo, by model.ChangedBy) error {
	err := follow(ctx, s, f, user, repo, told, by)
	is := repo.ForgeCheck
	if refused, ok := errors.AsType[*OwnerRefused](err); ok {
		is.State, is.Reason = model.ForgeUnsettled, refused.Reason+thenAgain
	} else if err == nil && is.State == model.ForgeUnsettled {
		// settled: looked at again as soon as can be
		is.State, is.Reason, is.CheckedAt = "", "", 0
		if _, checks := f.(forge.RepoChecker); !checks {
			is.State, is.Reason = model.ForgeUnchecked, reasonNoCheck
		}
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
	to := model.RepoPlace{Owner: told.Owner, Name: told.Name, FullName: told.FullName, OrgID: org.ID, Of: repo.ForgeRemoteID}
	if renamed {
		to.OrgRenamed = org.ForgeRemoteID
	}
	err = s.RepoMove(repo.ID, to, by)
	switch {
	case errors.Is(err, store_types.ErrOrgNameTaken):
		err = orgNameTaken(to.Owner)
	case errors.Is(err, store_types.ErrInsertDuplicateDetected):
		err = nameTaken(to.FullName)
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
	org, renamed, err := orgOf(ctx, s, f, user, new(model.Repo), told)
	if err != nil || !renamed {
		return org, err
	}
	org.Name = told.Owner
	err = s.OrgUpdate(org, "name")
	if errors.Is(err, store_types.ErrOrgNameTaken) {
		err = orgNameTaken(told.Owner)
	}
	return org, err
}

// orgOf tells whose the repo is, as the forge told the server of it: the one it is of, as
// long as nothing but the first ID of its owner is new; the organization of its owner by
// the ID, see OrgOfOwner of the store, renamed when it has another name here; else that
// with the name of the owner, once it is told to be the owner's, whose ID it is given;
// else one that is made. An OwnerRefused when that is not known.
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
	if id.IsValid() && isNamed && !named.ForgeRemoteID.IsValid() && repo.ID != 0 && repo.OrgID == named.ID &&
		repo.ForgeRemoteID == told.ForgeRemoteID && strings.EqualFold(repo.Owner, told.Owner) {
		// the first ID told of the owner it has: it stays, also when that person has another
		// organization here, with the ID or without
		err = s.OrgSetRemoteID(named.ID, id)
		if errors.Is(err, store_types.ErrInsertDuplicateDetected) {
			err = nil
		}
		return named, false, err
	}
	if id.IsValid() {
		org, err = s.OrgOfOwner(told.ForgeID, id)
		if err == nil && isNamed && named.ID != org.ID {
			return nil, false, otherOwner(s, named, id)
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
		return nil, false, otherOwner(s, named, id)
	case !id.IsValid() && (repo.ID == 0 || repo.OrgID == named.ID):
		return named, false, nil // the forge tells no more than the name
	default:
		if err := proveOwner(ctx, s, f, user, named, repo.ID, told.Owner, id); err != nil {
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
			return nil, nameWentOn(told.Owner)
		}
		org.ForgeRemoteID = told.OwnerRemoteID
	}
	org.ForgeID = told.ForgeID
	// one that was made meanwhile is found the next time
	return org, s.OrgCreate(org)
}

// OwnsOrg is nil when the organization is told to be the user's, who the forge just told
// of; an OwnerRefused when it is not.
func OwnsOrg(ctx context.Context, s store.Store, f forge.Forge, user *model.User, org *model.Org) error {
	return proveOwner(ctx, s, f, user, org, 0, user.Login, user.ForgeRemoteID)
}

// proveOwner is nil when the organization, that OrgOfOwner of the store does not tell to be
// the owner's, is of the owner that has the name and the ID on the forge: as nothing is of another in it, or as the forge tells that owner of a repo
// of it now, but the one with repoID.
func proveOwner(ctx context.Context, s store.Store, f forge.Forge, user *model.User, org *model.Org, repoID int64, owner string, id model.ForgeRemoteID) error {
	if empty, err := s.OrgIsEmpty(org.ID, id); err != nil || empty {
		return err
	}
	repos, err := s.OrgRepoList(org, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: provers + 1}})
	if err != nil {
		return err
	}
	for _, other := range repos {
		if other.ID == repoID || !other.ForgeRemoteID.IsValid() {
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
		case strings.EqualFold(is.Owner, owner) && (is.OwnerRemoteID == id || !is.OwnerRemoteID.IsValid()):
			return nil // a name is of one owner at a time, where no ID is told
		}
	}
	return ownerUntold(org.Name)
}

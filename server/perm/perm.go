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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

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
	if repo.Visibility == model.VisibilityPublic || (repo.Visibility == model.VisibilityInternal && user != nil) {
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
// PermSyncInterval counts as LoadPerm counts it when the forge cannot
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

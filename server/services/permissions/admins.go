// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package permissions

import (
	"strings"
	"sync"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/utils"
)

func NewAdmins(admins []string) *Admins {
	adminsLowercase := make([]string, len(admins))
	for i, a := range admins {
		adminsLowercase[i] = strings.ToLower(a)
	}
	return &Admins{admins: utils.SliceToBoolMap(adminsLowercase), revoked: make(map[person]bool)}
}

type Admins struct {
	mu sync.RWMutex
	// admins is the list read at server start, it never changes
	admins  map[string]bool
	revoked map[person]bool
}

// person is one user of one forge: by the ID there, or by the login.
type person struct {
	forge int64
	id    model.ForgeRemoteID
	login string
}

func byLogin(user *model.User) person {
	return person{forge: user.ForgeID, login: strings.ToLower(user.Login)}
}

func personOf(user *model.User) person {
	if user.ForgeRemoteID.IsValid() {
		return person{forge: user.ForgeID, id: user.ForgeRemoteID}
	}
	return byLogin(user)
}

func (a *Admins) isListed(user *model.User) bool {
	return a.admins[strings.ToLower(user.Login)]
}

// isRevoked finds who was revoked by the ID under any login, and any other of the login.
func (a *Admins) isRevoked(user *model.User) bool {
	return a.revoked[personOf(user)] || a.revoked[byLogin(user)]
}

// IsAdmin reports whether the user gets admin at sign in: listed and not revoked.
func (a *Admins) IsAdmin(user *model.User) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.isListed(user) && !a.isRevoked(user)
}

// IsRevoked reports whether the user is listed, but admin was revoked until the
// server restarts.
func (a *Admins) IsRevoked(user *model.User) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.isListed(user) && a.isRevoked(user)
}

// Revoke stops granting admin to a listed user until the server restarts, so a
// revoked admin does not get admin back at their next sign in. It is of the person,
// also under another login, and of the login, whoever has it on the forge next. Who
// has the login on another forge keeps admin.
func (a *Admins) Revoke(user *model.User) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.isListed(user) {
		a.revoked[personOf(user)] = true
		a.revoked[byLogin(user)] = true
	}
}

// Restore undoes Revoke: the user is granted admin at sign in again while listed.
// Who had the login before stays revoked by the ID.
func (a *Admins) Restore(user *model.User) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.revoked, personOf(user))
	delete(a.revoked, byLogin(user))
}

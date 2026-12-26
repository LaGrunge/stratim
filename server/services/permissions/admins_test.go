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
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestAdmins(t *testing.T) {
	a := NewAdmins([]string{"woodpecker-ci"})
	assert.True(t, a.IsAdmin(&model.User{Login: "woodpecker-ci"}))
	assert.False(t, a.IsAdmin(&model.User{Login: "not-woodpecker-ci"}))
	empty := NewAdmins([]string{})
	assert.False(t, empty.IsAdmin(&model.User{Login: "woodpecker-ci"}))
	assert.False(t, empty.IsAdmin(&model.User{Login: "not-woodpecker-ci"}))
}

func TestAdminsRevoke(t *testing.T) {
	a := NewAdmins([]string{"Alice", "bob"})

	a.Revoke(&model.User{Login: "ALICE"})
	alice := &model.User{Login: "alice"}
	assert.False(t, a.IsAdmin(alice), "revoke must ignore case like NewAdmins")
	assert.True(t, a.IsRevoked(alice), "the UI must see the revoke")
	bob := &model.User{Login: "bob"}
	assert.True(t, a.IsAdmin(bob), "other admins must stay")
	assert.False(t, a.IsRevoked(bob))

	unknown := &model.User{Login: "unknown"}
	a.Revoke(unknown)
	assert.False(t, a.IsRevoked(unknown), "only listed logins can be revoked")
	assert.False(t, a.IsAdmin(unknown), "revoking must not add a login to the list")
}

// TestAdminsRevokeIsOfOnePerson: of two of one login on two forges each has their own.
func TestAdminsRevokeIsOfOnePerson(t *testing.T) {
	a := NewAdmins([]string{"alice"})
	here := &model.User{Login: "alice", ForgeID: 1, ForgeRemoteID: "7"}
	there := &model.User{Login: "Alice", ForgeID: 2, ForgeRemoteID: "7"}

	a.Revoke(here)
	assert.True(t, a.IsAdmin(there))
	a.Revoke(there)
	a.Restore(here)
	assert.True(t, a.IsAdmin(here))
	assert.False(t, a.IsAdmin(there))
	assert.True(t, a.IsRevoked(there))

	// it stays with who signs in first after it, and is undone then too
	added := &model.User{Login: "alice", ForgeID: 3}
	a.Revoke(added)
	signedIn := &model.User{Login: "alice", ForgeID: 3, ForgeRemoteID: "9"}
	assert.False(t, a.IsAdmin(signedIn))
	a.Restore(signedIn)
	assert.True(t, a.IsAdmin(signedIn))
	assert.True(t, a.IsAdmin(added))
}

// TestAdminsRevokeIsOfTheLoginToo: a new account of the login is granted nothing until
// an admin gives it back, and who was revoked stays so under any login.
func TestAdminsRevokeIsOfTheLoginToo(t *testing.T) {
	a := NewAdmins([]string{"ann", "beth"})
	first := &model.User{Login: "Ann", ForgeID: 1, ForgeRemoteID: "7"}
	next := &model.User{Login: "ann", ForgeID: 1, ForgeRemoteID: "8"}
	far := &model.User{Login: "ann", ForgeID: 2, ForgeRemoteID: "8"}
	renamed := &model.User{Login: "beth", ForgeID: 1, ForgeRemoteID: "7"}

	a.Revoke(first)
	assert.False(t, a.IsAdmin(next))
	assert.True(t, a.IsRevoked(next))
	assert.False(t, a.IsAdmin(renamed))
	assert.True(t, a.IsAdmin(&model.User{Login: "beth", ForgeID: 1, ForgeRemoteID: "9"}), "the new login is not revoked")
	assert.True(t, a.IsAdmin(far))

	a.Revoke(far)
	a.Restore(next)
	assert.True(t, a.IsAdmin(next))
	assert.False(t, a.IsAdmin(first), "by the ID still")
	assert.False(t, a.IsAdmin(renamed))
	assert.False(t, a.IsAdmin(far))

	a.Restore(first)
	assert.True(t, a.IsAdmin(first))
	assert.True(t, a.IsAdmin(renamed))
	assert.False(t, a.IsAdmin(far))
}

// TestAdminsRestoreAfterARename: the login of then goes with the revoke.
func TestAdminsRestoreAfterARename(t *testing.T) {
	a := NewAdmins([]string{"root", "boss"})
	a.Revoke(&model.User{Login: "root", ForgeID: 1, ForgeRemoteID: "7"})
	renamed := &model.User{Login: "boss", ForgeID: 1, ForgeRemoteID: "7"}
	next := &model.User{Login: "root", ForgeID: 1, ForgeRemoteID: "8"}
	require.False(t, a.IsAdmin(renamed))
	require.False(t, a.IsAdmin(next))

	a.Restore(renamed)
	assert.True(t, a.IsAdmin(renamed))
	assert.True(t, a.IsAdmin(next))
	assert.False(t, a.IsRevoked(next))
}

// A revoke in the admin settings can run while other users sign in.
func TestAdminsRevokeConcurrentWithIsAdmin(t *testing.T) {
	a := NewAdmins([]string{"alice", "bob"})
	user := &model.User{Login: "bob"}

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { a.IsAdmin(user) })
		wg.Go(func() { a.IsRevoked(user) })
	}
	wg.Go(func() { a.Revoke(&model.User{Login: "alice"}) })
	wg.Wait()

	assert.False(t, a.IsAdmin(&model.User{Login: "alice"}))
}

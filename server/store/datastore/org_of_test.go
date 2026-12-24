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

package datastore

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestOrgListOf(t *testing.T) {
	store, closer := newTestStore(t, new(model.Org), new(model.User), new(model.Repo), new(model.Perm), new(model.Redirection))
	defer closer()
	user := &model.User{Login: "me", ForgeID: 1, ForgeRemoteID: "1", Hash: "h"}
	require.NoError(t, store.CreateUser(user))
	repos := 0
	repo := func(org *model.Org, active bool, perm *model.Perm) {
		t.Helper()
		repos++
		name := fmt.Sprint("r", repos)
		r := &model.Repo{ForgeID: 1, ForgeRemoteID: model.ForgeRemoteID(name), OrgID: org.ID, Owner: org.Name, Name: name, FullName: org.Name + "/" + name, IsActive: active}
		require.NoError(t, store.CreateRepo(r))
		if perm != nil {
			perm.RepoID = r.ID
			require.NoError(t, store.PermUpsert(perm))
		}
	}
	org := func(name string, isUser bool) *model.Org {
		o := &model.Org{Name: name, ForgeID: 1, IsUser: isUser, Settings: "{}"}
		require.NoError(t, store.OrgCreate(o))
		return o
	}
	pull := func() *model.Perm { return &model.Perm{UserID: user.ID, Pull: true} }

	zeta, acme := org("zeta", false), org("acme", false)
	repo(zeta, true, pull())
	repo(zeta, true, pull())
	repo(acme, false, pull())
	repo(org("somebody", true), true, pull())
	repo(org("denied", false), true, &model.Perm{UserID: user.ID})
	repo(org("others", false), true, &model.Perm{UserID: user.ID + 1, Pull: true})
	repo(org("never-told", false), true, nil)
	org("empty", false)

	orgs, err := store.OrgListOf(user)
	require.NoError(t, err)
	var names []string
	for _, o := range orgs {
		names = append(names, o.Name)
		assert.Empty(t, o.Settings)
		assert.EqualValues(t, 1, o.ForgeID)
	}
	assert.Equal(t, []string{"acme", "me", "zeta"}, names, "once each, also of a repo turned off")

	orgs, err = store.OrgListOf(&model.User{ID: 1000})
	require.NoError(t, err)
	assert.Empty(t, orgs)
}

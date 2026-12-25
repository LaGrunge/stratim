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

package perm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestInOwnOrg: the organization of a user is the one they are given, whatever its name.
func TestInOwnOrg(t *testing.T) {
	none := func() (*model.OrgPerm, error) { return nil, nil }
	for name, test := range map[string]struct {
		user *model.User
		org  *model.Org
		all  bool
	}{
		"theirs":         {&model.User{Login: "ann", ForgeID: 1, OrgID: 3}, &model.Org{ID: 3, Name: "was", ForgeID: 1}, true},
		"with their ID":  {&model.User{Login: "ann", ForgeID: 1, ForgeRemoteID: "9", OrgID: 3}, &model.Org{ID: 3, Name: "ann", ForgeID: 1, ForgeRemoteID: "9"}, true},
		"with another":   {&model.User{Login: "ann", ForgeID: 1, ForgeRemoteID: "9", OrgID: 3}, &model.Org{ID: 3, Name: "ann", ForgeID: 1, ForgeRemoteID: "5"}, false},
		"of their name":  {&model.User{Login: "ann", ForgeID: 1, OrgID: 3}, &model.Org{ID: 4, Name: "ann", ForgeID: 1}, false},
		"they have none": {&model.User{Login: "ann", ForgeID: 1}, &model.Org{Name: "ann", ForgeID: 1}, false},
	} {
		is, err := InOrg(test.user, test.org, none)
		require.NoError(t, err)
		assert.Equal(t, test.all, is.Admin, name)
		assert.Equal(t, test.all, is.Member, name)
	}
}

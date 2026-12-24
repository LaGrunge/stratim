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

//go:build test

package forge_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// A refresh of the forge token from a copy of the user read before a reset
// of the secret writes the new forge token and keeps the new secret.
func TestRefreshKeepsTheSecret(t *testing.T) {
	s := datastore.NewTestStore(t)
	user := &model.User{Login: "refreshed", ForgeRemoteID: "1", Hash: "old", AccessToken: "old-access-token", Expiry: time.Now().Unix() - 100}
	require.NoError(t, s.CreateUser(user))
	stale, err := s.GetUser(user.ID)
	require.NoError(t, err)
	secret, err := s.UserResetSecret(user.ID, time.Now().Unix())
	require.NoError(t, err)

	refresher := forge_mocks.NewMockRefresher(t)
	refresher.On("Refresh", mock.Anything, mock.Anything).Return(true, nil).Run(func(args mock.Arguments) {
		u, ok := args.Get(1).(*model.User)
		require.True(t, ok)
		u.AccessToken = "new-access-token"
		u.Expiry = time.Now().Unix() + 3600
	})
	forge.Refresh(t.Context(), &refresherForge{MockForge: forge_mocks.NewMockForge(t), MockRefresher: refresher}, s, stale)

	stored, err := s.GetUser(user.ID)
	require.NoError(t, err)
	assert.Equal(t, "new-access-token", stored.AccessToken)
	assert.Equal(t, secret, stored.Hash, "the old secret is not written back")
}

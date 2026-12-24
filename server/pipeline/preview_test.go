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

package pipeline

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
)

// A config read is kept for a while and only so many of them; one that failed is
// not.
func TestPreviewerKeepsConfigs(t *testing.T) {
	configs := config_service_mocks.NewMockService(t)
	manager := manager_mocks.NewMockManager(t)
	manager.On("ConfigServiceFromRepo", mock.Anything).Return(configs)
	previous := server.Config.Services.Manager
	server.Config.Services.Manager = manager
	t.Cleanup(func() { server.Config.Services.Manager = previous })

	now := time.Unix(1000, 0)
	p := newPreviewer(func() time.Time { return now })
	repo := &model.Repo{ID: 1, FullName: "a/b"}
	read := func(commit string) error {
		_, err := p.config(t.Context(), previewKey{repoID: 1, commit: commit}, nil, nil, repo, &model.Pipeline{Commit: commit})
		return err
	}
	fetch := func(err error) {
		var files []*forge_types.FileMeta
		if err == nil {
			files = []*forge_types.FileMeta{{Name: "a"}}
		}
		configs.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(files, err).Once()
	}

	fetch(errors.New("away"))
	require.Error(t, read("c"))
	fetch(nil)
	require.NoError(t, read("c"), "asked again")
	now = now.Add(previewTTL - time.Second)
	require.NoError(t, read("c"), "kept")
	p.keepCheckout(previewKey{repoID: 1, commit: "c"}, []*model.CheckoutRepo{{Name: "X"}})
	kept, ok := p.kept(previewKey{repoID: 1, commit: "c"})
	assert.True(t, ok)
	assert.Len(t, kept.checkout, 1)
	now = now.Add(time.Second)
	fetch(nil)
	require.NoError(t, read("c"), "read anew")

	for i := range previewKept {
		now = now.Add(time.Millisecond)
		fetch(nil)
		require.NoError(t, read(fmt.Sprint(i)))
	}
	assert.Len(t, p.configs, previewKept)
	_, ok = p.kept(previewKey{repoID: 1, commit: "c"})
	assert.False(t, ok, "the oldest made room")
}

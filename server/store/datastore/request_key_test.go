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
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// The request of a pipeline is stored with it, or neither is.
func TestRequestKeys(t *testing.T) {
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.PipelineConfig), new(model.Config))
	defer closer()
	repo := &model.Repo{FullName: "o/r", Owner: "o", Name: "r"}
	require.NoError(t, store.CreateRepo(repo))

	key := func(hash string, created int64) *model.RequestKey {
		return &model.RequestKey{Hash: hash, Fingerprint: "f", Created: created}
	}
	first := &model.Pipeline{RepoID: repo.ID, Request: key("a", 100)}
	require.NoError(t, store.CreatePipeline(first))
	got, err := store.RequestKeyFind("a")
	require.NoError(t, err)
	assert.Equal(t, &model.RequestKey{Hash: "a", Fingerprint: "f", PipelineID: first.ID, Created: 100}, got)

	require.ErrorIs(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID, Request: key("a", 101)}), types.ErrRequestMade)
	count, err := store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "no pipeline of a request that made one")

	second := &model.Pipeline{RepoID: repo.ID, Request: key("b", 200)}
	require.NoError(t, store.CreatePipeline(second))
	require.NoError(t, store.RequestKeysDeleteBefore(200))
	_, err = store.RequestKeyFind("a")
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = store.RequestKeyFind("b")
	require.NoError(t, err)
	require.NoError(t, store.RequestKeyDelete("b", first.ID))
	_, err = store.RequestKeyFind("b")
	require.NoError(t, err, "it is of another pipeline")
	require.NoError(t, store.RequestKeyDelete("b", second.ID))
	require.NoError(t, store.RequestKeyDelete("b", second.ID), "none is there")
	_, err = store.RequestKeyFind("b")
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}

// Two servers store a pipeline of one request at once: one is stored, and the key
// tells which.
func TestRequestKeyAtOnce(t *testing.T) {
	store, repo := newPullStore(t)
	for round := range 5 {
		hash := fmt.Sprint(round)
		pipelines := make([]*model.Pipeline, 2)
		errs := make([]error, len(pipelines))
		var wg sync.WaitGroup
		for i := range pipelines {
			pipelines[i] = &model.Pipeline{RepoID: repo.ID, Request: &model.RequestKey{Hash: hash, Fingerprint: "f", Created: 100}}
			wg.Go(func() { errs[i] = store.CreatePipeline(pipelines[i]) })
		}
		wg.Wait()
		won := slices.Index(errs, nil)
		require.NotEqual(t, -1, won, errs)
		require.ErrorIs(t, errs[1-won], types.ErrRequestMade)
		got, err := store.RequestKeyFind(hash)
		require.NoError(t, err)
		assert.Equal(t, pipelines[won].ID, got.PipelineID)
	}
	count, err := store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 5, count)
}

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
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestSecretAsks(t *testing.T) {
	store, closer := newTestStore(t)
	defer closer()
	repo := &model.Repo{ID: 1, Branch: "main"}
	put := func(branch string, pipeline int64, secrets ...string) {
		t.Helper()
		asks := &model.SecretAsks{Branch: branch, PipelineID: pipeline, Pipeline: pipeline * 10, Unsure: []model.SecretAsksUnsure{model.SecretAsksNames}}
		for _, secret := range secrets {
			asks.Asks = append(asks.Asks, model.SecretAsk{Secret: secret, Workflow: "w", Steps: []string{"s"}})
		}
		require.NoError(t, store.SecretAsksPut(repo, asks))
	}
	told := func() []string {
		t.Helper()
		all, err := store.SecretAsks(repo)
		require.NoError(t, err)
		var told []string
		for _, asks := range all {
			line := fmt.Sprint(asks.Branch, " ", asks.Pipeline, asks.Unsure)
			for _, ask := range asks.Asks {
				line += " " + ask.Secret
			}
			told = append(told, line)
		}
		return told
	}

	assert.Empty(t, told())
	put("main", 3, "a", "b")
	put("Main", 4, "a", "b")
	put("main", 2, "old")
	assert.Equal(t, []string{"Main 40 [names] a b", "main 30 [names] a b"}, told(), "an older pipeline changes nothing, and Main is another branch")
	put("main", 5)
	require.NoError(t, store.SecretAsksPut(&model.Repo{ID: 2}, &model.SecretAsks{Branch: "main", PipelineID: 9}))
	assert.Equal(t, []string{"main 50 [names]", "Main 40 [names] a b"}, told())

	for i := range int64(model.MaxSecretAsks) {
		put(fmt.Sprint("b", i), 10+i, "c")
	}
	kept := told()
	require.Len(t, kept, model.MaxSecretAsks+1, "one more than are told, of which one is the default branch")
	assert.Equal(t, "main 50 [names]", kept[model.MaxSecretAsks])
	assert.Equal(t, "b0 100 [names] c", kept[model.MaxSecretAsks-1])
	put("more", 200, "c")
	kept = told()
	require.Len(t, kept, model.MaxSecretAsks+2, "the default branch is told however old")
	assert.Equal(t, []string{"b1 110 [names] c", "b0 100 [branches]", "main 50 [names]"}, kept[model.MaxSecretAsks-1:], "nothing of the oldest but that it is there")
	for i := range int64(10) {
		require.NoError(t, store.SecretAsksForget(repo, fmt.Sprint("b", 90+i), 0))
	}
	kept = told()
	require.Len(t, kept, 93)
	assert.Equal(t, []string{"b1 110 [names] c", "b0 100 [branches]", "main 50 [names]", "Main 40 [branches]"}, kept[89:], "those stay unknown once others are gone")
	put("b0", 201, "d")
	assert.Equal(t, "b0 2010 [names] d", told()[0], "until they are built again")
	require.NoError(t, store.SecretAsksPut(repo, &model.SecretAsks{Branch: "later", PipelineID: 300, Created: 9}))
	require.NoError(t, store.SecretAsksForget(repo, "later", 8))
	assert.Equal(t, "later 0 []", told()[0], "made again after it was deleted")
	require.NoError(t, store.SecretAsksForget(&model.Repo{ID: 2}, "later", 9))
	require.NoError(t, store.SecretAsksForget(repo, "later", 9))
	assert.Equal(t, "b0 2010 [names] d", told()[0])
	others, err := store.SecretAsks(&model.Repo{ID: 2})
	require.NoError(t, err)
	assert.Len(t, others, 1, "those of another repo stay")
}

// builtMeanwhile has a branch built again after the old ones were read, before they are
// emptied.
type builtMeanwhile struct {
	build func()
	done  bool
}

func (b *builtMeanwhile) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	return c.Ctx, nil
}

func (b *builtMeanwhile) AfterProcess(c *contexts.ContextHook) error {
	if !b.done && strings.HasPrefix(c.SQL, "SELECT") && strings.Contains(c.SQL, "asks_key") {
		b.done = true
		b.build()
	}
	return nil
}

func TestSecretAsksBuiltAsOldOnesAreEmptied(t *testing.T) {
	store := writersStore(t, new(model.SecretAsks), new(model.Repo))
	repo := &model.Repo{ID: 1, Branch: "main"}
	put := func(branch string, pipeline int64) {
		require.NoError(t, store.SecretAsksPut(repo, &model.SecretAsks{Branch: branch, PipelineID: pipeline, Asks: []model.SecretAsk{{Secret: "s", Workflow: "w"}}}))
	}
	for i := range int64(model.MaxSecretAsks) {
		put(fmt.Sprint("b", i), 1+i)
	}
	hook := &builtMeanwhile{build: func() { put("b0", 1000) }}
	store.engine.AddHook(hook)
	put("new", 900)
	require.True(t, hook.done)
	asks, err := store.SecretAsks(repo)
	require.NoError(t, err)
	assert.Equal(t, "b0", asks[0].Branch)
	assert.Len(t, asks[0].Asks, 1, "it is not old any more")
	assert.Empty(t, asks[0].Unsure)
}

// TestSecretNameByCase: names that differ by case only are one name within a level.
func TestSecretNameByCase(t *testing.T) {
	store, closer := newTestStore(t, new(model.Secret))
	defer closer()
	create := func(repo, org int64, name string) error {
		return store.SecretCreate(&model.Secret{RepoID: repo, OrgID: org, Name: name, Value: "v"}, model.ChangedBy{})
	}
	for _, of := range [][2]int64{{1, 0}, {0, 7}, {0, 0}, {2, 0}} {
		require.NoError(t, create(of[0], of[1], "Token"), "a level has its own")
		require.NoError(t, create(of[0], of[1], "token2"))
		for _, name := range []string{"token", "TOKEN", "Token"} {
			err := create(of[0], of[1], name)
			assert.ErrorIs(t, err, types.ErrInsertDuplicateDetected)
			assert.ErrorContains(t, err, `there is a secret "Token" already`)
		}
	}
}

func TestAroundWithoutValues(t *testing.T) {
	store, closer := newTestStore(t, new(model.Secret), new(model.Registry))
	defer closer()
	repo := &model.Repo{ID: 1, OrgID: 7}
	by := model.ChangedBy{}
	for _, of := range [][2]int64{{1, 0}, {0, 7}, {0, 0}, {2, 0}, {0, 8}} {
		require.NoError(t, store.SecretCreate(&model.Secret{RepoID: of[0], OrgID: of[1], Name: "a", Value: "private", Events: []model.WebhookEvent{"push"}, Note: "n"}, by))
		require.NoError(t, store.RegistryCreate(&model.Registry{RepoID: of[0], OrgID: of[1], Address: "a", Username: "u", Password: "private"}, by))
	}
	secrets, err := store.SecretsAround(repo)
	require.NoError(t, err)
	require.Len(t, secrets, 3)
	for _, s := range secrets {
		assert.Empty(t, s.Value)
		assert.Equal(t, "n", s.Note)
	}
	registries, err := store.RegistriesAround(repo)
	require.NoError(t, err)
	require.Len(t, registries, 3)
	for _, r := range registries {
		assert.Empty(t, r.Password)
		assert.Equal(t, "u", r.Username)
	}
}

// TestSecretAsksPlan: every read and write of the asks of a repo is by an index of it.
func TestSecretAsksPlan(t *testing.T) {
	driver, _ := testDriverConfig()
	store, closer := newTestStore(t)
	defer closer()
	var all []*model.SecretAsks
	for repo := range int64(60) {
		for branch := range int64(50) {
			asks := &model.SecretAsks{RepoID: repo, Branch: fmt.Sprint("b", branch), PipelineID: branch + 1, Asks: []model.SecretAsk{{Secret: strings.Repeat("s", 500), Workflow: "w"}}}
			require.NoError(t, asks.Keyed())
			all = append(all, asks)
		}
	}
	insertAll(t, store, all, 100)
	switch driver {
	case "mysql":
		_, err := store.engine.Query("ANALYZE TABLE secret_asks")
		require.NoError(t, err)
	case "postgres":
		_, err := store.engine.Exec("ANALYZE secret_asks")
		require.NoError(t, err)
	}
	asked := &askedQueries{all: true}
	store.engine.AddHook(asked)
	repo := &model.Repo{ID: 30, Branch: "b1"}
	require.NoError(t, store.SecretAsksPut(repo, &model.SecretAsks{Branch: "b2", PipelineID: 100}))
	require.NoError(t, store.SecretAsksPut(repo, &model.SecretAsks{Branch: "new", PipelineID: 101}))
	got, err := store.SecretAsks(repo)
	require.NoError(t, err)
	assert.Len(t, got, 51)
	seen := 0
	for _, query := range asked.queries {
		if strings.HasPrefix(query.sql, "INSERT") || strings.HasPrefix(query.sql, "BEGIN") || strings.HasPrefix(query.sql, "COMMIT") {
			continue
		}
		seen++
		plan := fmt.Sprint(explained(t, store.engine, query))
		t.Log(query.sql, plan)
		assert.NotContains(t, plan, "Seq Scan", query.sql)
		assert.NotContains(t, plan, "SCAN ", query.sql)
		assert.NotContains(t, plan, "type:ALL", query.sql)
	}
	assert.GreaterOrEqual(t, seen, 5)
}

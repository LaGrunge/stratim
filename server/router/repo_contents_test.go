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

package router

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestRepoContentsToldToAdmins: who may delete a repo is told what is lost with it.
func TestRepoContentsToldToAdmins(t *testing.T) {
	env := newBotRouterEnv(t)
	require.NoError(t, env.store.SecretCreate(&model.Secret{RepoID: env.mine.ID, Name: "token", Value: "x"}, model.ChangedBy{}))
	path := fmt.Sprintf("/api/v2/repos/%d/contents", env.mine.ID)
	now := time.Now().Unix()
	for name, is := range map[string]struct {
		perm *model.Perm
		code int
	}{
		"stranger": {&model.Perm{Synced: now}, http.StatusNotFound},
		"writer":   {&model.Perm{Synced: now, Pull: true, Push: true}, http.StatusForbidden},
		"admin":    {&model.Perm{Synced: now, Pull: true, Push: true, Admin: true}, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			auth := personalAuth(t, env.person(t, name, false, is.perm))
			require.Equal(t, is.code, env.do(http.MethodGet, path, auth).Code)
			if is.code == http.StatusOK {
				assert.Equal(t, view.RepoContents{Pipelines: 1, Secrets: 1, Unfinished: []view.UnfinishedPipeline{}}, tell[view.RepoContents](t, env, path, auth))
			}
		})
	}
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, nil).Code)
}

// TestRepoTellsWhoseAccess: who may push is told whose access to the forge the server uses,
// and that there is none once that user is gone.
func TestRepoTellsWhoseAccess(t *testing.T) {
	env := newBotRouterEnv(t)
	now := time.Now().Unix()
	writer := personalAuth(t, env.person(t, "writer", false, &model.Perm{Synced: now, Pull: true, Push: true}))
	reader := personalAuth(t, env.person(t, "reader", false, &model.Perm{Synced: now, Pull: true}))
	of := func(auth http.Header) *view.RepoForge {
		return tell[view.RepoList](t, env, fmt.Sprintf("/api/v2/repos?repo=%d", env.mine.ID), auth).Items[0].Forge
	}
	assert.Nil(t, of(reader))
	require.NotNil(t, of(writer))
	assert.Equal(t, env.owner.Login, of(writer).ActsAs)
	env.mine.UserID = 9999
	require.NoError(t, env.store.UpdateRepo(env.mine))
	require.NotNil(t, of(writer))
	assert.Empty(t, of(writer).ActsAs)
}

// TestWholeRepoIsForItsAdmins: who only reads or writes a repo neither deletes, connects nor
// moves it, nor has the server use their access for it.
func TestWholeRepoIsForItsAdmins(t *testing.T) {
	env := newBotRouterEnv(t)
	env.forge(t) // asked for nothing
	now := time.Now().Unix()
	root := fmt.Sprintf("/api/repos/%d", env.mine.ID)
	for name, perm := range map[string]*model.Perm{
		"reader": {Synced: now, Pull: true},
		"writer": {Synced: now, Pull: true, Push: true},
	} {
		auth := personalAuth(t, env.person(t, name, false, perm))
		for _, does := range [][2]string{
			{http.MethodDelete, ""},
			{http.MethodDelete, "?remove=true"},
			{http.MethodPost, "/chown"},
			{http.MethodPost, "/repair"},
			{http.MethodPost, "/move?to=owner/new"},
		} {
			t.Run(name+" "+does[0]+does[1], func(t *testing.T) {
				assert.Equal(t, http.StatusForbidden, env.do(does[0], root+does[1], auth).Code)
			})
		}
	}
	is, err := env.store.GetRepo(env.mine.ID)
	require.NoError(t, err)
	assert.Equal(t, []any{env.owner.ID, "owner/mine"}, []any{is.UserID, is.FullName})
}

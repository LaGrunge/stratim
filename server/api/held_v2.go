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

package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// SecretsV2
//
//	@Summary		Secrets that hold in a repo
//	@Description	The secrets of the repo and those it has of its organization and the server, by name: where each is set,
//	@Description	which pipelines and plugins get it, what it overrides, and the workflows whose steps ask for it. Never a
//	@Description	value. Who asks is read from the config of each branch when a pipeline is made; unsure tells why there may
//	@Description	be more. Needs push access to the repo. The note is told of a secret of the repo, and not to a bot token.
//	@Router			/v2/repos/{repo_id}/secrets [get]
//	@Produce		json
//	@Success		200	{object}	view.SecretList
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repository secrets
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func SecretsV2(c *gin.Context) {
	list, err := secretsOf(c, c.Param("repo_id"))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// RegistriesV2
//
//	@Summary		Registries that hold in a repo
//	@Description	The registries whose credentials the pipelines of a repo have: its own, and those of its organization, the
//	@Description	server and a file of the server, by address, with what each overrides. Never a password. Needs push access to
//	@Description	the repo. The user name is told of a registry of the repo, and not to a bot token.
//	@Router			/v2/repos/{repo_id}/registries [get]
//	@Produce		json
//	@Success		200	{object}	view.RegistryList
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repository registries
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func RegistriesV2(c *gin.Context) {
	list, err := registriesOf(c, c.Param("repo_id"))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func secretsOf(c *gin.Context, ref string) (*view.SecretList, error) {
	repo, err := pushedRepo(c, ref, "secrets")
	if err != nil {
		return nil, err
	}
	_store := store.FromContext(c)
	is, err := store.SettingsOf(_store, repo)
	if err != nil {
		return nil, err
	}
	held, err := server.Config.Services.Manager.SecretServiceOf(is).SecretsHeld(repo)
	if err != nil {
		return nil, err
	}
	asks, err := _store.SecretAsks(repo)
	if err != nil {
		return nil, err
	}
	return view.NewSecretList(repo, held, asks, session.Bot(c) == nil), nil
}

func registriesOf(c *gin.Context, ref string) (*view.RegistryList, error) {
	repo, err := pushedRepo(c, ref, "registries")
	if err != nil {
		return nil, err
	}
	is, err := store.SettingsOf(store.FromContext(c), repo)
	if err != nil {
		return nil, err
	}
	held, err := server.Config.Services.Manager.RegistryServiceOf(is).RegistriesHeld(repo)
	if err != nil {
		return nil, err
	}
	return view.NewRegistryList(repo, held, session.Bot(c) == nil), nil
}

// Copyright 2024 Woodpecker Authors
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
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// GetForges
//
//	@Summary	List forges
//	@Router		/forges [get]
//	@Produce	json
//	@Success	200	{array}	Forge
//	@Tags		Forges
//	@Param		Authorization	header	string	false	"Insert your personal access token"				default(Bearer <personal access token>)
//	@Param		page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param		perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetForges(c *gin.Context) {
	forges, err := store.FromContext(c).ForgeList(session.Pagination(c).All())
	if err != nil {
		c.String(http.StatusInternalServerError, "Error getting forge list. %s", err)
		return
	}

	user := session.User(c)
	if user != nil && user.Admin {
		for i, forge := range forges {
			forges[i], _ = forge.WithoutGitPassword()
		}
		c.JSON(http.StatusOK, forges)
		return
	}

	// copy forges data without sensitive information
	for i, forge := range forges {
		forges[i] = forge.PublicCopy()
	}

	c.JSON(http.StatusOK, forges)
}

// GetForge
//
//	@Summary	Get a forge
//	@Router		/forges/{forge_id} [get]
//	@Produce	json
//	@Success	200	{object}	Forge
//	@Tags		Forges
//	@Param		Authorization	header	string	false	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		forge_id		path	int		true	"the forge's id"
func GetForge(c *gin.Context) {
	forgeID, err := strconv.ParseInt(c.Param("forge_id"), 10, 64)
	if err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	forge, err := store.FromContext(c).ForgeGet(forgeID)
	if err != nil {
		handleDBError(c, err)
		return
	}

	user := session.User(c)
	if user != nil && user.Admin {
		writeForge(c, forge)
	} else {
		c.JSON(http.StatusOK, forge.PublicCopy())
	}
}

// PatchForge
//
//	@Summary		Update a forge
//	@Description	Writes all of its fields. An empty client secret keeps the stored one, and so does an empty git-password of
//	@Description	a Bitbucket Data Center, while type, url and oauth_host stay and skip_verify is not turned on. Else they are
//	@Description	to be given again: without them nothing is written.
//	@Router			/forges/{forge_id} [patch]
//	@Produce		json
//	@Success		200	{object}	Forge
//	@Failure		422
//	@Tags			Forges
//	@Param			Authorization	header	string						true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			forge_id		path	int							true	"the forge's id"
//	@Param			forgeData		body	ForgeWithOAuthClientSecret	true	"the forge's data"
func PatchForge(c *gin.Context) {
	_store := store.FromContext(c)

	in := &model.ForgeWithOAuthClientSecret{}
	err := c.Bind(in)
	if err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	forgeID, err := strconv.ParseInt(c.Param("forge_id"), 10, 64)
	if err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	forge, err := _store.ForgeGet(forgeID)
	if err != nil {
		handleDBError(c, err)
		return
	}
	if err = keepForgeSecrets(forge, in); err != nil {
		c.String(http.StatusUnprocessableEntity, err.Error())
		return
	}
	forge.URL = in.URL
	forge.Type = in.Type
	forge.OAuthClientID = in.OAuthClientID
	forge.OAuthHost = in.OAuthHost
	forge.SkipVerify = in.SkipVerify
	forge.Orgs = in.Orgs
	forge.AdditionalOptions = in.AdditionalOptions
	forge.OAuthClientSecret = in.OAuthClientSecret

	err = _store.ForgeUpdate(forge)
	if err != nil {
		c.AbortWithStatus(http.StatusConflict)
		return
	}
	server.Config.Services.Manager.ForgeChanged(forgeID)

	writeForge(c, forge)
}

// errForgeSecretsAnew is of a change of a forge that needs its secrets with it.
var errForgeSecretsAnew = errors.New("the secrets of a forge are kept only while its type, url and oauth_host stay " +
	"and skip_verify is not turned on: give them again")

// keepForgeSecrets puts the stored secrets into a change that gives none, if they are for
// the same forge still. One that its type has no use for is not kept.
func keepForgeSecrets(stored *model.Forge, in *model.ForgeWithOAuthClientSecret) error {
	same := stored.SameTarget(&in.Forge)
	if in.OAuthClientSecret == "" && stored.OAuthClientSecret != "" && setup.TakesClientSecret(in.Type) {
		if !same {
			return errForgeSecretsAnew
		}
		in.OAuthClientSecret = stored.OAuthClientSecret
	}

	if !setup.TakesGitPassword(in.Type) {
		return nil
	}
	given, ok := in.AdditionalOptions[model.ForgeOptionGitPassword]
	password, has := stored.AdditionalOptions[model.ForgeOptionGitPassword]
	if (ok && given != "" && given != nil) || !has || password == "" {
		return nil
	}
	if !same {
		return errForgeSecretsAnew
	}
	if in.AdditionalOptions == nil {
		in.AdditionalOptions = make(map[string]any)
	}
	in.AdditionalOptions[model.ForgeOptionGitPassword] = password
	return nil
}

// PostForge
//
//	@Summary		Create a new forge
//	@Description	Creates a new forge
//	@Router			/forges [post]
//	@Produce		json
//	@Success		200	{object}	Forge
//	@Tags			Forges
//	@Param			Authorization	header	string						true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			forge			body	ForgeWithOAuthClientSecret	true	"the forge's data"
func PostForge(c *gin.Context) {
	in := &model.ForgeWithOAuthClientSecret{}
	err := c.Bind(in)
	if err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}

	forge := &model.Forge{
		URL:               in.URL,
		Type:              in.Type,
		OAuthClientID:     in.OAuthClientID,
		OAuthClientSecret: in.OAuthClientSecret,
		OAuthHost:         in.OAuthHost,
		SkipVerify:        in.SkipVerify,
		Orgs:              in.Orgs,
		AdditionalOptions: in.AdditionalOptions,
	}
	if err = store.FromContext(c).ForgeCreate(forge); err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}
	writeForge(c, forge)
}

// writeForge answers an admin with the forge.
func writeForge(c *gin.Context, forge *model.Forge) {
	told, _ := forge.WithoutGitPassword()
	c.JSON(http.StatusOK, told)
}

// DeleteForge
//
//	@Summary		Delete a forge
//	@Description	Its repos and users stay, without a forge to ask. The one set by the environment of the server is not
//	@Description	deleted.
//	@Router			/forges/{forge_id} [delete]
//	@Produce		plain
//	@Success		204
//	@Failure		409
//	@Tags			Forges
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			forge_id		path	int		true	"the forge's id"
func DeleteForge(c *gin.Context) {
	_store := store.FromContext(c)

	forgeID, err := strconv.ParseInt(c.Param("forge_id"), 10, 64)
	if err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	if forgeID == model.ForgeOfEnv {
		c.String(http.StatusConflict, "this forge is set by the environment of the server")
		return
	}

	forge, err := _store.ForgeGet(forgeID)
	if err != nil {
		handleDBError(c, err)
		return
	}

	if err = _store.ForgeDelete(forge); err != nil {
		c.String(http.StatusInternalServerError, "Error deleting forge. %s", err)
		return
	}
	server.Config.Services.Manager.ForgeChanged(forgeID)
	c.Status(http.StatusNoContent)
}

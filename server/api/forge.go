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
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"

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
//	@Description	to be given again: without them nothing is written, and the users sign in again to have their repos.
//	@Description	Another type or url needs moved: that it is the same forge, with the same repos and users. Of the forge set
//	@Description	by the environment of the server only orgs are changed.
//	@Router			/forges/{forge_id} [patch]
//	@Produce		json
//	@Success		200	{object}	Forge
//	@Failure		409
//	@Failure		422
//	@Tags			Forges
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			forge_id		path	int			true	"the forge's id"
//	@Param			forgeData		body	ForgePatch	true	"the forge's data"
func PatchForge(c *gin.Context) {
	_store := store.FromContext(c)

	in := &model.ForgePatch{}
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

	forgeChanges.Lock()
	defer forgeChanges.Unlock()

	forge, err := _store.ForgeGet(forgeID)
	if err != nil {
		handleDBError(c, err)
		return
	}
	if forgeID == model.ForgeOfEnv {
		if !onlyOrgsDiffer(forge, &in.ForgeWithOAuthClientSecret) {
			c.String(http.StatusConflict, errForgeOfEnv+": only its orgs are changed here")
			return
		}
		forge.Orgs = in.Orgs
	} else if err = changeForge(forge, in); err != nil {
		c.String(http.StatusUnprocessableEntity, err.Error())
		return
	}

	err = _store.ForgeUpdate(forge)
	if err != nil {
		c.AbortWithStatus(http.StatusConflict)
		return
	}
	server.Config.Services.Manager.ForgeChanged(forgeID)

	writeForge(c, forge)
}

// forgeChanges is held from reading what a change of the forges depends on until it is
// written.
var forgeChanges sync.Mutex

const errForgeOfEnv = "this forge is set by the environment of the server"

// onlyOrgsDiffer tells whether a change of the forge is of its orgs alone. A secret that
// is not given is not changed.
func onlyOrgsDiffer(stored *model.Forge, in *model.ForgeWithOAuthClientSecret) bool {
	options := maps.Clone(in.AdditionalOptions)
	if password := options[model.ForgeOptionGitPassword]; password == nil || password == "" {
		delete(options, model.ForgeOptionGitPassword)
	}
	told := stored.AdditionalOptions
	if _, given := options[model.ForgeOptionGitPassword]; !given {
		without, _ := stored.WithoutGitPassword()
		told = without.AdditionalOptions
	}
	return in.Type == stored.Type && in.URL == stored.URL && in.OAuthClientID == stored.OAuthClientID &&
		in.OAuthHost == stored.OAuthHost && in.SkipVerify == stored.SkipVerify &&
		(in.OAuthClientSecret == "" || in.OAuthClientSecret == stored.OAuthClientSecret) &&
		maps.EqualFunc(options, told, reflect.DeepEqual)
}

// errForgeElsewhere is of a change of where a forge is that does not say it has moved.
var errForgeElsewhere = errors.New("another type or url is of another forge: add that one. If it is the same forge, " +
	"which has moved and has the same repos and users, say so with moved")

// changeForge makes the change of the forge, unless something is wrong with it.
func changeForge(forge *model.Forge, in *model.ForgePatch) error {
	if err := cleanForge(&in.Forge); err != nil {
		return err
	}
	// it is compared as it would be stored now
	was := *forge
	_ = cleanForge(&was)
	if (was.Type != in.Type || was.URL != in.URL) && !in.Moved {
		return errForgeElsewhere
	}
	if err := keepForgeSecrets(&was, &in.ForgeWithOAuthClientSecret); err != nil {
		return err
	}

	forge.URL = in.URL
	forge.Type = in.Type
	forge.OAuthClientID = in.OAuthClientID
	forge.OAuthClientSecret = in.OAuthClientSecret
	forge.OAuthHost = in.OAuthHost
	forge.SkipVerify = in.SkipVerify
	forge.Orgs = in.Orgs
	forge.AdditionalOptions = in.AdditionalOptions
	return checkForge(forge)
}

// cleanForge writes the addresses of the forge in the one way they are stored.
func cleanForge(forge *model.Forge) error {
	url, err := setup.URL(forge.Type, forge.URL)
	if err != nil {
		return err
	}
	host, err := setup.OAuthHost(forge.Type, forge.OAuthHost)
	if err != nil {
		return err
	}
	forge.URL, forge.OAuthHost = url, host
	return nil
}

func checkForge(forge *model.Forge) error {
	if err := setup.Check(forge); err != nil {
		return fmt.Errorf("the forge does not work as it is set: %w", err)
	}
	return nil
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
//	@Description	Creates a new forge. One that cannot be set up so is refused: nobody is asked for that, so its secrets may
//	@Description	be wrong still.
//	@Router			/forges [post]
//	@Produce		json
//	@Success		200	{object}	Forge
//	@Failure		422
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
	if err = cleanForge(forge); err == nil {
		err = checkForge(forge)
	}
	if err != nil {
		c.String(http.StatusUnprocessableEntity, err.Error())
		return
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
//	@Description	Its repos and users stay, without a forge to ask. Not deleted are the one set by the environment of the
//	@Description	server, the one the admin who asks signed in with, and the last one an admin can sign in with.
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
		c.String(http.StatusConflict, errForgeOfEnv)
		return
	}

	forgeChanges.Lock()
	defer forgeChanges.Unlock()

	forge, err := _store.ForgeGet(forgeID)
	if err != nil {
		handleDBError(c, err)
		return
	}

	if session.User(c).ForgeID == forgeID {
		c.String(http.StatusConflict, "you signed in with this forge: another admin, who signed in with another, may delete it")
		return
	}
	left, err := adminsLeft(_store, forgeID)
	if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	if !left {
		c.String(http.StatusConflict, "no admin of the server could sign in without this forge")
		return
	}

	if err = _store.ForgeDelete(forge); err != nil {
		c.String(http.StatusInternalServerError, "Error deleting forge. %s", err)
		return
	}
	server.Config.Services.Manager.ForgeChanged(forgeID)
	c.Status(http.StatusNoContent)
}

// adminsLeft tells whether an admin of the server can sign in without the forge.
func adminsLeft(_store store.Store, without int64) (bool, error) {
	all := &model.ListOptionsWithAll{All: true}
	forges, err := _store.ForgeList(all)
	if err != nil {
		return false, err
	}
	users, err := _store.GetUserList(all)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(users, func(user *model.User) bool {
		return user.Admin && user.ForgeID != without &&
			slices.ContainsFunc(forges, func(f *model.Forge) bool {
				hasClient := !setup.TakesClientSecret(f.Type) || (f.OAuthClientID != "" && f.OAuthClientSecret != "")
				return f.ID == user.ForgeID && hasClient && checkForge(f) == nil
			})
	}), nil
}

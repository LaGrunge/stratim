// Copyright 2018 Drone.IO Inc.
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
	"encoding/base32"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
	"github.com/tink-crypto/tink-go/v2/subtle/random"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const defaultForgeID = 1

// lastAdmin tells why a user stays an admin.
const lastAdmin = "%s is the only admin who has signed in: make somebody else who has an admin first"

// GetUsers
//
//	@Summary		List users
//	@Description	Returns all registered, active users in the system. Requires admin rights.
//	@Router			/users [get]
//	@Produce		json
//	@Success		200	{array}	User
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"				default(Bearer <personal access token>)
//	@Param			page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param			perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetUsers(c *gin.Context) {
	users, err := store.FromContext(c).GetUserList(session.Pagination(c).All())
	if err != nil {
		c.String(http.StatusInternalServerError, "Error getting user list. %s", err)
		return
	}
	admins := server.Config.Permissions.Admins
	for _, user := range users {
		user.AdminRevoked = admins.IsRevoked(user)
		user.AdminEnv = user.AdminRevoked || admins.IsAdmin(user)
	}
	c.JSON(http.StatusOK, users)
}

// GetUser
//
//	@Summary		Get a user
//	@Description	Returns a user with the specified login name. Requires admin rights.
//	@Router			/users/{login} [get]
//	@Produce		json
//	@Success		200	{object}	User
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			login			path	string	true	"the user's login name"
//	@Param			forge_id		query	string	true	"specify forge (else default will be used)"
//	@Param			forge_remote_id	query	string	false	"the user's id at the forge: found by it alone if given, else by the login"
func GetUser(c *gin.Context) {
	user, ok := userOfQuery(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, user)
}

// findUser finds the user of the forge by the ID there, and by the login only if none is
// given: a login may be another's by now.
func findUser(_store store.Store, forgeID int64, remoteID model.ForgeRemoteID, login string) (*model.User, error) {
	if remoteID.IsValid() {
		return _store.GetUserByRemoteID(forgeID, remoteID)
	}
	return _store.GetUserByLogin(forgeID, login)
}

// userOfQuery is the user the path and the query name; the request is answered if there
// is none.
func userOfQuery(c *gin.Context) (*model.User, bool) {
	forgeID, err := strconv.ParseInt(c.DefaultQuery("forge_id", fmt.Sprint(defaultForgeID)), 10, 64)
	if err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return nil, false
	}
	user, err := findUser(store.FromContext(c), forgeID, model.ForgeRemoteID(c.Query("forge_remote_id")), c.Param("login"))
	if err != nil {
		handleDBError(c, err)
		return nil, false
	}
	return user, true
}

// PatchUser
//
//	@Summary		Update a user
//	@Description	Changes the data of an existing user, only what is given. The only admin who has signed in
//	@Description	stays one: 409. Requires admin rights.
//	@Router			/users/{login} [patch]
//	@Produce		json
//	@Accept			json
//	@Success		200	{object}	User
//	@Tags			Users
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			login			path	string		true	"the user's login name"
//	@Param			user			body	UserPatch	true	"what to change"
func PatchUser(c *gin.Context) {
	_store := store.FromContext(c)

	in := &model.UserPatch{}
	err := c.Bind(in)
	if err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	if in.ForgeID < defaultForgeID {
		in.ForgeID = defaultForgeID
	}

	user, err := findUser(_store, in.ForgeID, in.ForgeRemoteID, c.Param("login"))
	if err != nil {
		handleDBError(c, err)
		return
	}

	var cols []string
	admins, was, revoked := server.Config.Permissions.Admins, *user, false
	if in.Admin != nil {
		user.Admin = *in.Admin
		cols = append(cols, "admin")
		// they would be an admin again at the next sign in
		if !user.Admin && admins.IsAdmin(user) {
			revoked = true
			admins.Revoke(&was)
		}
	}
	// TODO: disallow to change login, email, avatar if the user is using oauth
	for _, of := range []struct {
		col    string
		is, to *string
	}{{"login", &user.Login, in.Login}, {"email", &user.Email, in.Email}, {"avatar", &user.Avatar, in.Avatar}} {
		if of.to != nil {
			*of.is = *of.to
			cols = append(cols, of.col)
		}
	}
	if len(cols) == 0 {
		c.JSON(http.StatusOK, user)
		return
	}

	err = _store.UpdateUserCols(user, cols...)
	if err != nil && revoked {
		admins.Restore(&was)
	}
	switch {
	case errors.Is(err, types.ErrLastAdmin):
		c.String(http.StatusConflict, lastAdmin, user.Login)
		return
	case err != nil:
		c.AbortWithStatus(http.StatusConflict)
		return
	}
	if in.Admin != nil && *in.Admin {
		admins.Restore(&was)
	}
	if revoked {
		log.Warn().Str("user", was.Login).Msg("admin from WOODPECKER_ADMIN is revoked until the server restarts, also remove the user from WOODPECKER_ADMIN")
	}

	c.JSON(http.StatusOK, user)
}

// PostUser
//
//	@Summary		Create a user
//	@Description	Creates a new user account with the specified external login. Requires admin rights.
//	@Router			/users [post]
//	@Produce		json
//	@Success		200	{object}	User
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			user			body	User	true	"the user's data"
func PostUser(c *gin.Context) {
	in := &model.User{}
	err := c.Bind(in)
	if err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}

	if in.ForgeID < defaultForgeID {
		in.ForgeID = defaultForgeID
	}

	user := &model.User{
		Login:  in.Login,
		Email:  in.Email,
		Avatar: in.Avatar,
		Hash: base32.StdEncoding.EncodeToString(
			random.GetRandomBytes(32),
		),
		ForgeID: in.ForgeID,
		Admin:   in.Admin,
	}
	if err = user.Validate(); err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}
	err = store.FromContext(c).CreateUser(user)
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		c.String(http.StatusConflict, "There is a user %s of this forge here already.", in.Login)
		return
	}
	if err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, user)
}

// DeleteUser
//
//	@Summary		Delete a user
//	@Description	Deletes the given user, and the organization that is theirs alone with all of it. The only
//	@Description	admin who has signed in stays: 409. So does who has such an organization while pipelines of its
//	@Description	repos are not over. Requires admin rights.
//	@Router			/users/{login} [delete]
//	@Produce		plain
//	@Success		204
//	@Tags			Users
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			login			path	string	true	"the user's login name"
//	@Param			forge_id		query	string	true	"specify forge (else default will be used)"
//	@Param			forge_remote_id	query	string	false	"the user's id at the forge: found by it alone if given, else by the login"
func DeleteUser(c *gin.Context) {
	user, ok := userOfQuery(c)
	if !ok {
		return
	}
	err := deleteUser(c, user)
	// what was done of it is told first
	if _, part := errors.AsType[*deletedPart](err); !part && errors.Is(err, types.ErrLastAdmin) {
		c.String(http.StatusConflict, lastAdmin, user.Login)
		return
	}
	if err != nil {
		abortWithoutOrg(c, err, user.Login, "Their", "the user")
		return
	}
	c.Status(http.StatusNoContent)
}

func deleteUser(c *gin.Context, user *model.User) error {
	_store := store.FromContext(c)
	if user.Admin && user.ForgeRemoteID.IsValid() {
		// before the logs of the repos go; the store looks again as it deletes
		users, err := _store.GetUserList(&model.ListOptionsWithAll{All: true})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(users, func(u *model.User) bool { return u.Admin && u.ForgeRemoteID.IsValid() && u.ID != user.ID }) {
			return types.ErrLastAdmin
		}
	}
	org, err := _store.OrgLostWithUser(user)
	if err != nil {
		return err
	}
	if org == nil {
		return _store.DeleteUser(user, nil)
	}
	return withoutOrg(c, org, func(repoIDs []int64) error { return _store.DeleteUser(user, repoIDs) })
}

// DeleteUserToken
//
//	@Summary		Reset the tokens of a user
//	@Description	Gives the user a new secret, which ends their personal token and their sessions, and revokes all
//	@Description	their bot tokens. Requires admin rights and the session of a web browser.
//	@Router			/users/{login}/token [delete]
//	@Produce		plain
//	@Success		204
//	@Tags			Users
//	@Param			login			path	string	true	"the user's login name"
//	@Param			forge_id		query	string	true	"specify forge (else default will be used)"
//	@Param			forge_remote_id	query	string	false	"the user's id at the forge: found by it alone if given, else by the login"
func DeleteUserToken(c *gin.Context) {
	_store := store.FromContext(c)

	user, ok := userOfQuery(c)
	if !ok {
		return
	}
	if _, err := _store.UserResetSecret(user.ID, time.Now().Unix()); err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	c.Status(http.StatusNoContent)
}

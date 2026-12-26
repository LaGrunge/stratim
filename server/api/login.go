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
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog/log"
	"github.com/tink-crypto/tink-go/v2/subtle/random"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/webhook"
	"go.woodpecker-ci.org/woodpecker/v3/shared/httputil"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
	"go.woodpecker-ci.org/woodpecker/v3/shared/utils"
)

const (
	stateTokenDuration = time.Minute * 5
	perPage            = 50
	maxPage            = 10000
	// The parameter of a sign in that began again as its state had ended, which it does once.
	againParam = "again"
)

func HandleAuth(c *gin.Context) {
	// TODO: check if this is really needed
	c.Writer.Header().Del("Content-Type")

	// redirect when getting oauth error from forge to login page
	if err := c.Request.FormValue("error"); err != "" {
		why := url.Values{"error": {err}}
		for _, more := range []string{"error_description", "error_uri"} {
			if said := c.Request.FormValue(more); said != "" {
				why.Set(more, said)
			}
		}
		// the forge gives the state back with an error too
		var next string
		if state, _ := parseState(c.Request.FormValue("state")); state != nil {
			next = returnTo(state.Get(returnToParam))
		}
		toLogin(c, next, why)
		return
	}

	_store := store.FromContext(c)

	code := c.Request.FormValue("code")
	state := c.Request.FormValue("state")
	isCallback := code != "" && state != ""
	var forgeID int64
	var next string // where the login leads to

	if isCallback { // validate the state token
		stateToken, err := parseState(state)
		if stateToken != nil {
			next = returnTo(stateToken.Get(returnToParam))
		}
		if errors.Is(err, jwt.ErrTokenExpired) && stateToken != nil && stateToken.Get(againParam) == "" {
			// the forge was left open for longer: asked again it tells at once who it is
			log.Debug().Msg("the state of a sign in ended: it begins again")
			again := url.Values{"forge_id": {stateToken.Get("forge-id")}, returnToParam: {next}, againParam: {"true"}}
			c.Redirect(http.StatusSeeOther, server.Config.Server.RootPath+"/authorize?"+again.Encode())
			return
		}
		if err != nil {
			log.Error().Err(err).Msg("cannot verify state token")
			failSignIn(c, next, "invalid_state")
			return
		}

		_forgeID := stateToken.Get("forge-id")
		forgeID, err = strconv.ParseInt(_forgeID, 10, 64)
		if err != nil {
			log.Error().Err(err).Msg("forge-id of state token invalid")
			failSignIn(c, next, "invalid_state")
			return
		}
	} else { // only generate a state token if not a callback
		var err error

		if next = c.Request.FormValue(returnToParam); next != "" {
			next = returnTo(next)
		}
		_forgeID := c.Request.FormValue("forge_id")
		if _forgeID == "" {
			forgeID = 1 // fallback to main forge
		} else {
			forgeID, err = strconv.ParseInt(_forgeID, 10, 64)
			if err != nil {
				log.Error().Err(err).Msg("forge-id of state token invalid")
				failSignIn(c, next, "invalid_state")
				return
			}
		}

		jwtSecret := server.Config.Server.JWTSecret
		exp := time.Now().Add(stateTokenDuration).Unix()
		stateToken := token.New(token.OAuthStateToken)
		stateToken.Set("forge-id", strconv.FormatInt(forgeID, 10))
		if next != "" {
			stateToken.Set(returnToParam, next)
		}
		if c.Request.FormValue(againParam) != "" {
			stateToken.Set(againParam, "true")
		}
		state, err = stateToken.SignExpires(jwtSecret, exp)
		if err != nil {
			log.Error().Err(err).Msg("cannot create state token")
			failSignIn(c, next, "internal_error")
			return
		}
	}

	_forge, forgeAsSet, err := server.Config.Services.Manager.ForgeAsSet(forgeID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot get forge by id %d", forgeID)
		failSignIn(c, next, codeOfNoForge(err))
		return
	}

	userFromForge, redirectURL, err := _forge.Login(c, &forge_types.OAuthRequest{
		Code:  c.Request.FormValue("code"),
		State: state,
	})
	if err != nil {
		log.Error().Err(err).Msg("cannot authenticate user")
		failSignIn(c, next, "oauth_error")
		return
	}
	// The user is not authorized yet -> redirect
	if userFromForge == nil {
		http.Redirect(c.Writer, c.Request, redirectURL, http.StatusSeeOther)
		return
	}
	if !userFromForge.ForgeRemoteID.IsValid() {
		log.Error().Msgf("cannot sign in %s: the forge told no ID of the user", userFromForge.Login)
		failSignIn(c, next, "oauth_error")
		return
	}

	// if organization filter is enabled, we need to check if the user is a member of one
	// of the configured organizations
	forgeModel, err := _store.ForgeGet(forgeID)
	if err != nil {
		log.Error().Err(err).Msgf("cannot get forge by id %d", forgeID)
		failSignIn(c, next, codeOfNoForge(err))
		return
	}

	allowedOrgs := server.Config.Permissions.Orgs.With(forgeModel.Orgs)
	if allowedOrgs.IsConfigured {
		isMember := false
		for page := 1; page <= maxPage; page++ {
			teams, terr := _forge.Teams(c, userFromForge, &model.ListOptions{
				Page:    page,
				PerPage: perPage,
			})
			if errors.Is(terr, forge_types.ErrNotImplemented) {
				log.Debug().Msg("Could not fetch membership of user as forge adapter did not implement it")
			} else if terr != nil {
				log.Error().Err(terr).Msgf("cannot verify team membership for %s", userFromForge.Login)
				failSignIn(c, next, "internal_error")
				return
			}
			if allowedOrgs.IsMember(teams) {
				isMember = true
				break
			}
			// we don't want to walk through 10k page requests if there are no more teams
			if len(teams) < perPage {
				break
			}
		}
		if !isMember {
			failSignIn(c, next, "org_access_denied")
			return
		}
	}

	userFromForge.ForgeID = forgeID
	var user *model.User

	// the user is known by the ID on the forge alone
	user, err = _store.GetUserByRemoteID(forgeID, userFromForge.ForgeRemoteID)
	if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		log.Error().Err(err).Msgf("cannot get user %s", userFromForge.Login)
		failSignIn(c, next, "internal_error")
		return
	}
	// update user login (in case forge supports renaming)
	if err == nil && user.Login != userFromForge.Login {
		named, err := _store.GetUserByLogin(forgeID, userFromForge.Login)
		switch {
		case err == nil && named.ID != user.ID:
			refuseName(c, next, userFromForge.Login)
			return
		case err != nil && !errors.Is(err, types.ErrRecordNotExist):
			log.Error().Err(err).Msgf("cannot get user %s", userFromForge.Login)
			failSignIn(c, next, "internal_error")
			return
		}
		user.Login = userFromForge.Login
	}

	// by the name only one an admin made is found, who has no ID until this first sign in
	if user == nil || errors.Is(err, types.ErrRecordNotExist) {
		user, err = _store.GetUserByLogin(forgeID, userFromForge.Login)
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			log.Error().Err(err).Msgf("cannot get user %s", userFromForge.Login)
			failSignIn(c, next, "internal_error")
			return
		}
		if err == nil && user.ForgeRemoteID.IsValid() && user.ForgeRemoteID != userFromForge.ForgeRemoteID {
			refuseName(c, next, userFromForge.Login)
			return
		}
	}

	if user == nil || errors.Is(err, types.ErrRecordNotExist) {
		// if self-registration is disabled we should return a not authorized error
		if !server.Config.Permissions.Open && !server.Config.Permissions.Admins.IsAdmin(userFromForge) {
			log.Error().Msgf("cannot register %s. registration closed", userFromForge.Login)
			failSignIn(c, next, "registration_closed")
			return
		}

		user = &model.User{
			ForgeID:       forgeID,
			ForgeRemoteID: userFromForge.ForgeRemoteID,
			Login:         userFromForge.Login,
			Email:         userFromForge.Email,
			Avatar:        userFromForge.Avatar,
			Hash: base32.StdEncoding.EncodeToString(
				random.GetRandomBytes(32),
			),
		}
	}

	// the user as the forge told of them, who has the organization
	told := *user
	told.ForgeID, told.ForgeRemoteID, told.Login, told.AccessToken = forgeID, userFromForge.ForgeRemoteID, userFromForge.Login, userFromForge.AccessToken
	err = giveUserOrg(c, _store, _forge, &told)
	switch {
	case errors.Is(err, types.ErrOrgNameTaken), errors.Is(err, types.ErrInsertDuplicateDetected):
		refuseName(c, next, told.Login)
		return
	case errors.Is(err, errOwnerUnanswered):
		log.Error().Err(err).Msgf("cannot tell whose the organization %s is", told.Login)
		refuseSignIn(c, next, "forge_unanswered", told.Login, "The forge did not tell whether the organization "+told.Login+" here is yours. Try again later.")
		return
	case err != nil:
		log.Error().Err(err).Msgf("cannot get org for user %s", told.Login)
		failSignIn(c, next, "internal_error")
		return
	}
	user.OrgID = told.OrgID

	if user.ID == 0 {
		// insert the user into the database
		err := _store.CreateUser(user)
		if errors.Is(err, types.ErrInsertDuplicateDetected) {
			// they signed in twice at once
			user, err = _store.GetUserByRemoteID(forgeID, userFromForge.ForgeRemoteID)
		}
		if err != nil {
			log.Error().Err(err).Msgf("cannot insert %s", userFromForge.Login)
			failSignIn(c, next, "internal_error")
			return
		}
	}

	// update the user meta data and authorization data.
	user.AccessToken = userFromForge.AccessToken
	user.RefreshToken = userFromForge.RefreshToken
	user.Expiry = userFromForge.Expiry
	user.Email = userFromForge.Email
	user.Avatar = userFromForge.Avatar
	user.ForgeID = forgeID
	user.ForgeRemoteID = userFromForge.ForgeRemoteID
	user.Login = userFromForge.Login
	user.Admin = user.Admin || server.Config.Permissions.Admins.IsAdmin(userFromForge)

	// only the columns of the sign in: the secret of the user may have been
	// reset since the user was read
	if err := _store.UserSignIn(user, forgeAsSet, userSignInCols...); errors.Is(err, types.ErrInsertDuplicateDetected) {
		refuseName(c, next, user.Login)
		return
	} else if errors.Is(err, types.ErrForgeTokensOver) {
		log.Error().Err(err).Msgf("cannot sign in %s: the forge was changed meanwhile", user.Login)
		refuseSignIn(c, next, "forge_changed", user.Login, "An administrator has changed the settings of the forge meanwhile. Sign in again.")
		return
	} else if err != nil {
		log.Error().Err(err).Msgf("cannot update user %s", user.Login)
		failSignIn(c, next, "internal_error")
		return
	}

	exp := time.Now().Add(server.Config.Server.SessionExpires).Unix()
	_token := token.New(token.SessToken)
	_token.Set("user-id", strconv.FormatInt(user.ID, 10))
	tokenString, err := _token.SignExpires(user.Hash, exp)
	if err != nil {
		log.Error().Msgf("cannot create token for user %s", user.Login)
		failSignIn(c, next, "internal_error")
		return
	}

	var noStoredRepositories bool
	if repos, err := _store.RepoList(user, false, false, &model.RepoFilter{}); err != nil {
		log.Error().Err(err).Msgf("Could not list stored repositories for user %s", user.Login)
		failSignIn(c, next, "internal_error")
		return
	} else {
		noStoredRepositories = len(repos) == 0
	}

	if !server.Config.Server.AsyncRepositoryUpdate || noStoredRepositories {
		if err := updateRepoPermissions(c, user, _store, _forge, forgeID); err != nil {
			if err != nil {
				log.Error().Err(err).Msgf("cannot update repo permissions for user %s", user.Login)
			}
			failSignIn(c, next, "internal_error")
			return
		}
	} else {
		go func() {
			if err := updateRepoPermissions(c, user, _store, _forge, forgeID); err != nil {
				log.Error().Err(err).Msgf("could not update repo permissions for user %s in background", user.Login)
			}
		}()
	}

	httputil.SetCookie(c.Writer, c.Request, "user_sess", tokenString)
	c.Redirect(http.StatusSeeOther, returnTo(next))
}

// parseState gives the state of a sign in. One of ours that ended is given too, with
// jwt.ErrTokenExpired: that is told only once the signature is found right.
func parseState(state string) (*token.Token, error) {
	var read *token.Token
	parsed, err := token.Parse([]token.Type{token.OAuthStateToken}, state, func(t *token.Token) (string, error) {
		read = t
		return server.Config.Server.JWTSecret, nil
	})
	if errors.Is(err, jwt.ErrTokenExpired) && read.Type == token.OAuthStateToken {
		return read, err
	}
	return parsed, err
}

// toLogin leads to the page of the login, which tells why there was none and leads on to
// where this one was to. The codes of the errors are told in web-next/src/lib/model/login.ts.
func toLogin(c *gin.Context, next string, why url.Values) {
	if next != "" && next != returnTo("") {
		why.Set(returnToParam, next)
	}
	c.Redirect(http.StatusSeeOther, server.Config.Server.RootPath+"/login?"+why.Encode())
}

// codeOfNoForge is the code of a forge that cannot be read: one that is gone was deleted meanwhile.
func codeOfNoForge(err error) string {
	if errors.Is(err, types.ErrRecordNotExist) {
		return "forge_changed"
	}
	return "internal_error"
}

func failSignIn(c *gin.Context, next, code string) {
	toLogin(c, next, url.Values{"error": {code}})
}

// refuseName tells who signs in that their name is of another here. Nothing was changed.
func refuseName(c *gin.Context, next, login string) {
	log.Error().Msgf("cannot sign in %s: the name is of another user or organization here", login)
	refuseSignIn(c, next, "name_taken", login, "The name "+login+" is of another user or organization here, who had it on the forge before. An administrator of the server is to settle whose it is.")
}

// refuseSignIn tells it in words too, for the old UI, which does not know the codes.
func refuseSignIn(c *gin.Context, next, code, login, why string) {
	toLogin(c, next, url.Values{"error": {code}, "login": {login}, "error_description": {why}})
}

// errOwnerUnanswered is that the forge gave no answer to whose an organization is.
var errOwnerUnanswered = errors.New("no answer to whose the organization is")

// giveUserOrg gives the user, whom the forge just told of, their organization, with their
// login. ErrOrgNameTaken when that is the name of another's.
func giveUserOrg(c *gin.Context, _store store.Store, _forge forge.Forge, user *model.User) error {
	org, err := _store.OrgOfUser(user)
	if errors.Is(err, types.ErrOrgNameTaken) {
		org, err = provenUserOrg(c, _store, _forge, user)
	}
	if err == nil {
		user.OrgID = org.ID
	}
	return err
}

// provenUserOrg is the organization of the user when there is one with their login that
// the store cannot tell to be theirs: that, once the forge tells it. When they have
// another too each keeps its name.
func provenUserOrg(c *gin.Context, _store store.Store, _forge forge.Forge, user *model.User) (*model.Org, error) {
	named, err := _store.OrgFindByName(user.Login, user.ForgeID)
	if err != nil {
		return nil, err
	}
	switch {
	case !user.ForgeRemoteID.IsValid():
		return nil, types.ErrOrgNameTaken
	case named.ForgeRemoteID == user.ForgeRemoteID:
		return _store.OrgOfUser(user) // another sign-in of theirs has told it meanwhile
	case named.ForgeRemoteID.IsValid():
		return nil, types.ErrOrgNameTaken
	}
	if err := webhook.OwnsOrg(c, _store, _forge, user, named); err != nil {
		if _, ok := errors.AsType[*webhook.OwnerRefused](err); ok {
			return nil, types.ErrOrgNameTaken
		}
		return nil, fmt.Errorf("%w: %w", errOwnerUnanswered, err)
	}
	own, err := _store.OrgOfOwner(user.ForgeID, user.ForgeRemoteID)
	if !errors.Is(err, types.ErrRecordNotExist) {
		return own, err
	}
	if err := _store.OrgSetRemoteID(named.ID, user.ForgeRemoteID); err != nil {
		return nil, err
	}
	return _store.OrgOfUser(user)
}

// updateRepoPermissions stores what the forge tells of all repos of the user, as of
// when it was asked: what it told since of one stays.
func updateRepoPermissions(c *gin.Context, user *model.User, _store store.Store, _forge forge.Forge, forgeID int64) error {
	start := time.Now()
	repos, err := utils.Paginate(func(page int) ([]*model.Repo, error) {
		return _forge.Repos(c, user, &model.ListOptions{
			Page:    page,
			PerPage: perPage,
		})
	}, maxPage)
	if err != nil {
		return err
	}

	var repoIDs []int64

	for _, forgeRepo := range repos {
		// make sure forgeID is set
		forgeRepo.ForgeID = forgeID

		dbRepo, err := _store.GetRepoForgeID(forgeID, forgeRepo.ForgeRemoteID)
		if err != nil && errors.Is(err, types.ErrRecordNotExist) {
			continue
		}
		if err != nil {
			return err
		}

		log.Debug().Msgf("synced user permission for user %s and repo %s", user.Login, dbRepo.FullName)
		perm := forgeRepo.Perm
		perm.RepoID = dbRepo.ID
		perm.UserID = user.ID
		perm.Synced = start.Unix()
		if err := _store.PermUpsert(perm); err != nil {
			return err
		}

		repoIDs = append(repoIDs, dbRepo.ID)
	}

	if err := _store.PermPrune(user.ID, repoIDs, start.Unix()); err != nil {
		return err
	}

	log.Debug().Msgf("update repo permissions for user %s in %dms", user.Login, time.Since(start).Milliseconds())
	return nil
}

func GetLogout(c *gin.Context) {
	httputil.DelCookie(c.Writer, c.Request, "user_sess")
	httputil.DelCookie(c.Writer, c.Request, "user_last")
	c.Redirect(http.StatusSeeOther, server.Config.Server.RootPath+"/login?signed_out=true")
}

// userSignInCols are the columns of a user that a sign in updates.
var userSignInCols = []string{
	"access_token", "refresh_token", "expiry", "email", "avatar",
	"forge_id", "forge_remote_id", "login", "admin", "org_id",
}

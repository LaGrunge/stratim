// Copyright 2022 Woodpecker Authors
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
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
	"github.com/tink-crypto/tink-go/v2/subtle/random"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/server/webhook"
)

// abortFollow answers that the place of a repo on its forge cannot be taken over.
func abortFollow(c *gin.Context, err error) {
	if refused, ok := errors.AsType[*webhook.OwnerRefused](err); ok {
		c.String(http.StatusConflict, refused.Reason)
		return
	}
	log.Error().Err(err).Msg("cannot take over the place of a repo on its forge")
	c.String(http.StatusInternalServerError, "Could not take over the owner and the name of the repository from the forge.")
}

// forgeRefusal is the answer why the forge did not do what the user asked for; login is
// whose access the server used.
func forgeRefusal(err error, login string) (status int, reason string) {
	log.Error().Err(err).Str("user", login).Msg("the forge did not do what was asked for a repo")
	switch {
	case errors.Is(err, forge_types.ErrRateLimited):
		return http.StatusConflict, "The forge takes no more calls of " + login + " for now. Try again later."
	case errors.Is(err, forge_types.ErrRepoNotFound):
		return http.StatusConflict, "The forge has no such repository, or does not show it to " + login + "."
	case errors.Is(err, forge_types.ErrRepoDenied), errors.Is(err, forge_types.ErrTokenRefused):
		return http.StatusConflict, "The forge refused the access of " + login + ", who is to sign in here again."
	}
	return http.StatusInternalServerError, "The forge did not answer as it should, or does not let " + login + " change the webhooks of the repository."
}

// abortForge answers with the forgeRefusal.
func abortForge(c *gin.Context, err error, login string) {
	status, reason := forgeRefusal(err, login)
	c.String(status, reason)
	c.Abort()
}

// forgeFailed is an error of the forge, with the login whose access the server used.
type forgeFailed struct {
	error
	login string
}

func (e *forgeFailed) Unwrap() error { return e.error }

// lockedTimeout is how long the forge is waited for while a repo is locked, all calls
// together.
const lockedTimeout = time.Minute

// lockRepo holds the repo as webhook.LockRepo does, and reads it again. The forge is to
// be asked with the context until unlock.
func lockRepo(c *gin.Context, _store store.Store, repo *model.Repo) (ctx context.Context, unlock func(), err error) {
	release := webhook.LockRepo(repo.ID)
	now, err := _store.GetRepo(repo.ID)
	if err != nil {
		release()
		return nil, nil, err
	}
	now.Perm = repo.Perm
	*repo = *now
	ctx, cancel := context.WithTimeout(c, lockedTimeout)
	return ctx, func() { cancel(); release() }, nil
}

// nameTakenMsg is told of a repo that is new while another has its name.
const nameTakenMsg = "Another repository has this name in Stratim. If that one is gone from the forge, delete it here, then turn this one on."

// PostRepo
//
//	@Summary	Activate a repository
//	@Router		/repos [post]
//	@Produce	json
//	@Success	200	{object}	Repo
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		forge_remote_id	query	string	true	"the id of a repository at the forge"
func PostRepo(c *gin.Context) {
	_store := store.FromContext(c)
	user := session.User(c)
	_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from user")
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	forge.Refresh(c, _forge, _store, user)

	forgeRemoteID := model.ForgeRemoteID(c.Query("forge_remote_id"))
	if !forgeRemoteID.IsValid() {
		c.String(http.StatusBadRequest, "No forge_remote_id provided")
		return
	}

	repo, err := _store.GetRepoForgeID(user.ForgeID, forgeRemoteID)
	ctx := context.Context(c)
	if err == nil {
		var locked context.Context
		var unlock func()
		if locked, unlock, err = lockRepo(c, _store, repo); err == nil {
			ctx = locked
			defer unlock()
		}
	}
	enabledOnce := err == nil // if there's no error, the repo was found and enabled once already
	if enabledOnce && repo.IsActive {
		c.String(http.StatusConflict, "Repository is already active.")
		return
	} else if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
		msg := "could not get repo by remote id from store."
		log.Error().Err(err).Msg(msg)
		c.String(http.StatusInternalServerError, msg)
		return
	}

	asked := time.Now()
	from, err := _forge.Repo(ctx, user, forgeRemoteID, "", "")
	if err != nil {
		c.String(http.StatusInternalServerError, "Could not fetch repository from forge.")
		return
	}
	if !from.Perm.Admin {
		c.String(http.StatusForbidden, "User has to be a admin of this repository")
		return
	}
	if !server.Config.Permissions.OwnersAllowlist.IsAllowed(from) {
		c.String(http.StatusForbidden, "Repo owner is not allowed")
		return
	}

	from.ForgeID = user.ForgeID
	if enabledOnce {
		if err := webhook.Follow(ctx, _store, _forge, user, repo, from, changedBy(c)); err != nil {
			abortFollow(c, err)
			return
		}
		repo.Update(from)
	} else {
		// before a webhook is made of it on the forge
		if named, err := _store.RepoFindMany(nil, []string{from.FullName}); err != nil {
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		} else if len(named) > 0 {
			c.String(http.StatusConflict, nameTakenMsg)
			return
		}
		org, err := webhook.OrgOfNew(ctx, _store, _forge, user, from)
		if err != nil {
			abortFollow(c, err)
			return
		}
		repo = from
		repo.OrgID = org.ID
	}
	repo.IsActive = true
	repo.UserID = user.ID

	if repo.WebhookSecret == "" {
		repo.WebhookSecret = base32.StdEncoding.EncodeToString(
			random.GetRandomBytes(32),
		)
	}

	hookURL, err := webhook.HookURL(repo, server.Config.Server.WebhookHost)
	if err != nil {
		msg := "could not generate new jwt token."
		log.Error().Err(err).Msg(msg)
		c.String(http.StatusInternalServerError, msg)
		return
	}

	err = _forge.Activate(ctx, user, repo, hookURL)
	if err != nil {
		msg := "could not create webhook in forge."
		log.Error().Err(err).Msg(msg)
		c.String(http.StatusInternalServerError, msg)
		return
	}

	if enabledOnce {
		if err := scheduleOverdueCrons(_store, repo, time.Now()); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot schedule the crons of a repo enabled again")
		}
		err = _store.UpdateRepo(repo)
	} else {
		err = _store.CreateRepo(repo)
	}
	if err != nil {
		if errors.Is(err, types.ErrInsertDuplicateDetected) {
			c.String(http.StatusConflict, nameTakenMsg)
			return
		}
		msg := "could not create/update repo in store."
		log.Error().Err(err).Msg(msg)
		c.String(http.StatusInternalServerError, msg)
		return
	}

	webhook.Connected(_store, _forge, repo)

	repo.Perm = from.Perm
	repo.Perm.Synced = asked.Unix()
	repo.Perm.UserID = user.ID
	repo.Perm.RepoID = repo.ID
	err = _store.PermUpsert(repo.Perm)
	if err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}

	answerRepo(c, repo)
}

// PatchRepo
//
//	@Summary		Update a repository
//	@Description	Send only the fields to change: each that is sent is set for the repository, though it held already.
//	@Router			/repos/{repo_id} [patch]
//	@Produce		json
//	@Success		200	{object}	Repo
//	@Tags			Repositories
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int			true	"the repository id"
//	@Param			repo			body	RepoPatch	true	"the repository's information"
func PatchRepo(c *gin.Context) {
	repo := session.Repo(c)

	in := new(model.RepoPatch)
	if err := c.Bind(in); err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	// only an admin of the repo comes here
	_, after, err := changeSettings(c, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName, &SettingsChange{Settings: in.Changes()})
	if refused, ok := errors.AsType[*view.Error](err); ok {
		msg := refused.Msg
		if refused.Kind == view.Forbidden {
			msg += ". Send only the fields to change"
		}
		c.String(apiv2.StatusOf(refused.Kind), msg)
		return
	}
	if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	c.JSON(http.StatusOK, model.NewAPIRepo(repo, model.ResolveSettings(after), settingRight(session.User(c), true)))
}

// ChownRepo
//
//	@Summary	Change a repository's owner to the currently authenticated user
//	@Router		/repos/{repo_id}/chown [post]
//	@Produce	json
//	@Success	200	{object}	Repo
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
func ChownRepo(c *gin.Context) {
	repo := session.Repo(c)
	user := session.User(c)

	err := handOver(c, repo, user)
	if refused, ok := errors.AsType[*view.Error](err); ok {
		status := apiv2.StatusOf(refused.Kind)
		if refused.Kind == view.Unavailable {
			// a 503 without the body of API v2 is one of a proxy
			status = http.StatusInternalServerError
		}
		c.String(status, refused.Msg)
		return
	}
	if err != nil {
		handleDBError(c, err)
		return
	}
	answerRepo(c, repo)
}

// handOver has the server use the access of the user to the forge for the repo from now
// on. They administer the repo there: the forge is asked with their access. What they may
// do is kept as it told. An error for the user is a *view.Error.
func handOver(c *gin.Context, repo *model.Repo, user *model.User) error {
	_store := store.FromContext(c)
	switch {
	case user.ForgeID != repo.ForgeID:
		return view.Errorf(view.Conflict, "%s is of another forge than %s", user.Login, repo.FullName)
	case user.AccessToken == "":
		return view.Errorf(view.Conflict, "%s has not signed in here yet: the server has no access of theirs to the forge", user.Login)
	}
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		return err
	}
	ctx, unlock, err := lockRepo(c, _store, repo)
	if err != nil {
		return notFoundOr(err)
	}
	defer unlock()

	forge.Refresh(ctx, _forge, _store, user)
	asked := time.Now()
	told, err := _forge.Repo(ctx, user, repo.ForgeRemoteID, repo.Owner, repo.Name)
	if err != nil {
		log.Warn().Err(err).Str("repo", repo.FullName).Str("user", user.Login).Msg("the forge does not tell what a user may do on a repo to be theirs")
	}
	switch {
	case errors.Is(err, forge_types.ErrRateLimited):
		return awayError("the forge takes no more calls of %s for now", user.Login)
	case errors.Is(err, forge_types.ErrTokenRefused):
		return view.Errorf(view.Conflict, "the forge refuses the access of %s: they are to sign in here again", user.Login)
	case errors.Is(err, forge_types.ErrRepoNotFound), errors.Is(err, forge_types.ErrRepoDenied):
		return view.Errorf(view.Conflict, "the forge does not show %s to %s", repo.FullName, user.Login)
	case err != nil:
		return awayError("the forge does not tell now what %s may do on %s", user.Login, repo.FullName)
	case repo.ForgeRemoteID.IsValid() && told.ForgeRemoteID != repo.ForgeRemoteID:
		return view.Errorf(view.Conflict, "the forge has another repository under the name %s", repo.FullName)
	case told.Perm == nil || !told.Perm.Admin:
		return view.Errorf(view.Conflict, "%s does not administer %s on the forge", user.Login, repo.FullName)
	}

	if repo.UserID != user.ID {
		if err := _store.RepoActsAs(repo.ID, user.ID, changedBy(c)); err != nil {
			return err
		}
		repo.UserID = user.ID
	}
	perm := *told.Perm
	perm.UserID, perm.RepoID, perm.Synced = user.ID, repo.ID, asked.Unix()
	if err := _store.PermUpsert(&perm); err != nil {
		// it is read from the forge again as they come
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot keep what the new user of a repo may do there")
	}
	return nil
}

// LookupRepo
//
//	@Summary	Lookup a repository by full name
//	@Router		/repos/lookup/{repo_full_name} [get]
//	@Produce	json
//	@Success	200	{object}	Repo
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_full_name	path	string	true	"the repository full name / slug"
func LookupRepo(c *gin.Context) {
	answerRepo(c, session.Repo(c))
}

// GetRepo
//
//	@Summary	Get a repository
//	@Router		/repos/{repo_id} [get]
//	@Produce	json
//	@Success	200	{object}	Repo
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
func GetRepo(c *gin.Context) {
	answerRepo(c, session.Repo(c))
}

// GetRepoPermissions
//
//	@Summary		Check current authenticated users access to the repository
//	@Description	The repository permission, according to the used access token.
//	@Router			/repos/{repo_id}/permissions [get]
//	@Produce		json
//	@Success		200	{object}	Perm
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the repository id"
func GetRepoPermissions(c *gin.Context) {
	perm := session.Perm(c)
	c.JSON(http.StatusOK, perm)
}

// GetRepoBranches
//
//	@Summary	Get branches of a repository
//	@Router		/repos/{repo_id}/branches [get]
//	@Produce	json
//	@Success	200	{array}	string
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param		perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetRepoBranches(c *gin.Context) {
	_store := store.FromContext(c)
	repo := session.Repo(c)
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from repo")
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	repoUser, err := pipeline.RepoUser(_store, repo)
	if err != nil {
		handleDBError(c, err)
		return
	}

	forge.Refresh(c, _forge, _store, repoUser)

	branches, err := _forge.Branches(c, repoUser, repo, session.Pagination(c))
	if errors.Is(err, forge_types.ErrNotImplemented) {
		log.Debug().Msg("Could not fetch repo branch list as forge adapter did not implement it")
	} else if err != nil {
		log.Error().Err(err).Msg("failed to load branches")
		c.String(http.StatusInternalServerError, "failed to load branches: %s", err)
		return
	}

	c.JSON(http.StatusOK, branches)
}

// GetRepoPullRequests
//
//	@Summary	List active pull requests of a repository
//	@Router		/repos/{repo_id}/pull_requests [get]
//	@Produce	json
//	@Success	200	{array}	PullRequest
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param		perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetRepoPullRequests(c *gin.Context) {
	_store := store.FromContext(c)
	repo := session.Repo(c)
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from repo")
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	repoUser, err := pipeline.RepoUser(_store, repo)
	if err != nil {
		handleDBError(c, err)
		return
	}

	forge.Refresh(c, _forge, _store, repoUser)

	prs, err := _forge.PullRequests(c, repoUser, repo, session.Pagination(c))
	if errors.Is(err, forge_types.ErrNotImplemented) {
		log.Debug().Msg("Could not fetch repo pull-request list as forge adapter did not implement it")
	} else if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	c.JSON(http.StatusOK, prs)
}

// DeleteRepo
//
//	@Summary	Delete a repository
//	@Router		/repos/{repo_id} [delete]
//	@Produce	json
//	@Success	200	{object}	Repo
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
func DeleteRepo(c *gin.Context) {
	remove, _ := strconv.ParseBool(c.Query("remove"))
	_store := store.FromContext(c)
	repo := session.Repo(c)
	user := session.User(c)
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	// there is no webhook to delete on a forge that was deleted here
	noForge := errors.Is(err, types.ErrRecordNotExist)
	if err != nil && !noForge {
		log.Error().Err(err).Msg("Cannot get forge from repo")
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	if !noForge {
		forge.Refresh(c, _forge, _store, user)
	}

	ctx, unlock, err := lockRepo(c, _store, repo)
	if err != nil {
		handleDBError(c, err)
		return
	}
	defer unlock()
	if err := refuseUnfinished(_store, repo.ID); err != nil {
		abortUnfinished(c, err)
		return
	}
	// off here first: what comes meanwhile finds it so
	was := *repo
	repo.IsActive = false
	if err := _store.UpdateRepo(repo); err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	// one may have begun before that
	if err := refuseUnfinished(_store, repo.ID); err != nil {
		if err := _store.UpdateRepo(&was); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot turn a repo on again whose pipelines have not finished")
		}
		abortUnfinished(c, err)
		return
	}

	var left error
	if !noForge {
		left = _forge.Deactivate(ctx, user, repo, server.Config.Server.WebhookHost)
	}
	if err := left; err != nil {
		log.Error().Err(err).Msgf("could not deactivate repo [%d] on forge", repo.ID)

		// in case we want to delete the repo on our side we should not worry to much on the forge side
		// also if we get signalized that the repo on the forge is gone we can just ignore that
		if errors.Is(err, forge_types.ErrRepoNotFound) || remove {
			log.Debug().Msg("ignore deactivating repo on forge")
			repo.WebhookLeft = !errors.Is(err, forge_types.ErrRepoNotFound)
		} else {
			if err := _store.UpdateRepo(&was); err != nil {
				log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot turn a repo on again whose webhook is still there")
			}
			abortForge(c, err, user.Login)
			return
		}
	}

	if remove {
		if err := deleteStoredRepoLogs(c, _store, repo); err != nil {
			deletedInPart(c, repo.FullName, "It is turned off", "it", err, "the store of the logs failed")
			return
		}

		if err := _store.DeleteRepo(repo); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			deletedInPart(c, repo.FullName, "It is turned off", "it", err, "the database failed")
			return
		}
	} else if err := _store.CronsOweNone(repo); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot drop the runs the crons of a disabled repo owe")
	}

	answerRepo(c, repo)
}

// refuseUnfinished is a conflict in words while pipelines of the repos are not over: they
// report with the access that goes with the repo. Its caller holds the repos, see lockRepo.
func refuseUnfinished(_store store.Store, repoIDs ...int64) error {
	left, err := _store.PipelinesUnfinished(repoIDs...)
	switch {
	case err != nil:
		return err
	case len(left) == 1:
		return view.Errorf(view.Conflict, "1 pipeline has not finished: cancel it first, or wait for it")
	case len(left) > 1:
		return view.Errorf(view.Conflict, "%d pipelines have not finished: cancel them first, or wait for them", len(left))
	}
	return nil
}

// abortUnfinished answers with what refuseUnfinished tells.
func abortUnfinished(c *gin.Context, err error) {
	if refused, ok := errors.AsType[*view.Error](err); ok {
		c.String(http.StatusConflict, refused.Msg)
		c.Abort()
		return
	}
	_ = c.AbortWithError(http.StatusInternalServerError, err)
}

// deletedInPart answers that not all of the one of the name is deleted, and what happened;
// off tells what is turned off already, and again what is to be deleted once more.
func deletedInPart(c *gin.Context, name, off, again string, err error, what string) {
	log.Error().Err(err).Str("name", name).Msg("a repo, an organization or a user is deleted only in part")
	c.String(http.StatusInternalServerError, "%s, and deleted only in part: %s. Delete %s once more.", off, what, again)
	c.Abort()
}

// deleteStoredRepoLogs deletes the logs of every step of a repo from the log store,
// see deleteStoredLogs.
func deleteStoredRepoLogs(ctx context.Context, _store store.Store, repo *model.Repo) error {
	const perPage = 50
	opts := &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: perPage}}
	for {
		pipelines, err := _store.GetPipelineList(repo, opts, nil)
		if err != nil {
			return err
		}

		for _, pipeline := range pipelines {
			if err := deleteStoredLogs(ctx, _store, pipeline.ID); err != nil {
				return err
			}
		}

		if len(pipelines) < perPage {
			return nil
		}
		opts.Page++
	}
}

// RepairRepo
//
//	@Summary	Repair a repository
//	@Router		/repos/{repo_id}/repair [post]
//	@Produce	plain
//	@Success	204
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
func RepairRepo(c *gin.Context) {
	repo := session.Repo(c)
	err := repairRepo(c, repo, true)
	if err != nil {
		log.Error().Err(err).Msgf("repair repo '%s' failed", repo.FullName)
		if _, ok := errors.AsType[*webhook.OwnerRefused](err); ok {
			abortFollow(c, err)
			return
		}
		if failed, ok := errors.AsType[*forgeFailed](err); ok {
			abortForge(c, failed.error, failed.login)
			return
		}
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// MoveRepo
//
//	@Summary	Move a repository to a new owner
//	@Router		/repos/{repo_id}/move [post]
//	@Produce	plain
//	@Success	204
//	@Tags		Repositories
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		repo_id			path	int		true	"the repository id"
//	@Param		to				query	string	true	"the username to move the repository to"
func MoveRepo(c *gin.Context) {
	_store := store.FromContext(c)
	repo := session.Repo(c)
	user := session.User(c)
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from repo")
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	forge.Refresh(c, _forge, _store, user)

	to, exists := c.GetQuery("to")
	if !exists {
		c.String(http.StatusBadRequest, "to: give the owner and the name of the repository on the forge")
		return
	}

	owner, name, errParse := model.ParseRepo(to)
	if errParse != nil {
		c.String(http.StatusBadRequest, "to: want an owner and a name, as owner/name")
		return
	}

	ctx, unlock, err := lockRepo(c, _store, repo)
	if err != nil {
		handleDBError(c, err)
		return
	}
	defer unlock()

	asked := time.Now()
	from, err := _forge.Repo(ctx, user, "", owner, name)
	if err != nil {
		abortForge(c, err, user.Login)
		return
	}
	from.ForgeID = repo.ForgeID
	if !from.Perm.Admin {
		c.String(http.StatusForbidden, "You need to administer %s on the forge.", from.FullName)
		return
	}

	if repo.ForgeRemoteID.IsValid() && from.ForgeRemoteID != repo.ForgeRemoteID {
		c.String(http.StatusConflict, "%s is another repository on the forge, not this one under a new name.", from.FullName)
		return
	}

	was := repo.ForgeRemoteID
	if err := webhook.Follow(ctx, _store, _forge, user, repo, from, changedBy(c)); err != nil {
		abortFollow(c, err)
		return
	}
	repo.Update(from)

	errStore := _store.UpdateRepo(repo)
	if errStore != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, errStore)
		return
	}
	pullsMoved(repo, was)
	repo.Perm = from.Perm
	repo.Perm.Synced = asked.Unix()
	repo.Perm.UserID = user.ID
	repo.Perm.RepoID = repo.ID
	errStore = _store.PermUpsert(repo.Perm)
	if errStore != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, errStore)
		return
	}

	host := server.Config.Server.WebhookHost
	hookURL, err := webhook.HookURL(repo, host)
	if err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}

	if err := _forge.Deactivate(ctx, user, repo, host); err != nil {
		log.Trace().Err(err).Msgf("deactivate repo '%s' for move to activate later, got an error", strconv.FormatInt(repo.ID, 10))
	}
	if err := _forge.Activate(ctx, user, repo, hookURL); err != nil {
		webhook.NotConnected(_store, _forge, repo)
		status, reason := forgeRefusal(err, user.Login)
		c.String(status, "The repository is called %s here now, but it is not connected to the forge. %s", repo.FullName, reason)
		c.Abort()
		return
	}
	webhook.Connected(_store, _forge, repo)
	c.Status(http.StatusNoContent)
}

// GetAllRepos
//
//	@Summary		List all repositories on the server
//	@Description	Returns a list of all repositories. Requires admin rights.
//	@Router			/repos [get]
//	@Produce		json
//	@Success		200	{array}	Repo
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			active			query	bool	false	"only list active repos"
//	@Param			page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param			perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetAllRepos(c *gin.Context) {
	_store := store.FromContext(c)

	active, _ := strconv.ParseBool(c.Query("active"))

	repos, err := _store.RepoListAll(active, session.Pagination(c).All())
	if err != nil {
		c.String(http.StatusInternalServerError, "Error fetching repository list. %s", err)
		return
	}

	answerRepos(c, repos)
}

// RepairAllRepos
//
//	@Summary		Repair all repositories on the server
//	@Description	Executes a repair process on all repositories. Requires admin rights.
//	@Router			/repos/repair [post]
//	@Produce		plain
//	@Success		204
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func RepairAllRepos(c *gin.Context) {
	_store := store.FromContext(c)

	repos, err := _store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	if err != nil {
		c.String(http.StatusInternalServerError, "Error fetching repository list. %s", err)
		return
	}

	failedRepos := make([]int64, 0)
	for _, r := range repos {
		// updatePermissions is false as RepoListAll does not load permissions
		updatePermissions := false
		err := repairRepo(c, r, updatePermissions)
		if err != nil {
			failedRepos = append(failedRepos, r.ID)
			_ = c.Error(err)
			log.Error().Err(err).Msgf("failed to repair repo '%s'", r.FullName)
		}
	}

	if len(failedRepos) > 0 {
		c.JSON(http.StatusInternalServerError, map[string]any{
			"error":        "failed to repair some repos",
			"failed_repos": failedRepos,
		})
	} else {
		c.Status(http.StatusNoContent)
	}
}

func repairRepo(c *gin.Context, repo *model.Repo, updatePermissions bool) error {
	_store := store.FromContext(c)
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from repo")
		return err
	}

	ctx, unlock, err := lockRepo(c, _store, repo)
	if err != nil {
		return err
	}
	defer unlock()

	repoUser, err := repairRepoUser(c, repo, _store)
	if err != nil {
		log.Error().Err(err).Msgf("cannot assign user to repo '%s'", repo.FullName)
		return err
	}

	// refresh user token if necessary
	forge.Refresh(ctx, _forge, _store, repoUser)

	asked := time.Now()
	from, err := _forge.Repo(ctx, repoUser, repo.ForgeRemoteID, repo.Owner, repo.Name)
	if err != nil {
		// If we have valid ForgeRemoteID and can not find the repo,
		// we assume the repo was deleted and try to get a new one if it was re-created.
		if errors.Is(err, forge_types.ErrRepoNotFound) && repo.ForgeRemoteID.IsValid() {
			from, err = _forge.Repo(ctx, repoUser, "", repo.Owner, repo.Name)
			if err == nil {
				log.Debug().Str("repoFullName", repo.FullName).
					Str("old ForgeRemoteID", string(repo.ForgeRemoteID)).Str("new ForgeRemoteID", string(from.ForgeRemoteID)).
					Msgf("RepoRepair detected remote repo ID change and updated it")
			}
		}
	}
	if err != nil {
		log.Error().Err(err).Msgf("get repo '%s/%s' from forge", repo.Owner, repo.Name)
		return &forgeFailed{fmt.Errorf("fetching repo from forge: %w", err), repoUser.Login}
	}

	from.ForgeID = repo.ForgeID

	was := repo.ForgeRemoteID
	if err := webhook.Follow(ctx, _store, _forge, repoUser, repo, from, changedBy(c)); err != nil {
		return err
	}
	repo.Update(from)

	if updatePermissions {
		repo.Perm = from.Perm
		repo.Perm.Synced = asked.Unix()
		repo.Perm.UserID = repoUser.ID
		repo.Perm.RepoID = repo.ID
		if err := _store.PermUpsert(repo.Perm); err != nil {
			return err
		}
	}

	repo.WebhookSecret = base32.StdEncoding.EncodeToString(random.GetRandomBytes(32))

	host := server.Config.Server.WebhookHost
	hookURL, err := webhook.HookURL(repo, host)
	if err != nil {
		return err
	}

	// Persist revocation before replacing the remote webhook, even if activation fails.
	if err := _store.UpdateRepo(repo); err != nil {
		return err
	}
	pullsMoved(repo, was)

	// remove webhook (deactivate) and recreate it (activate)
	if err := _forge.Deactivate(ctx, repoUser, repo, host); err != nil {
		log.Debug().Err(err).Msgf("deactivate repo '%s' to repair failed", repo.FullName)
	}

	if err := _forge.Activate(ctx, repoUser, repo, hookURL); err != nil {
		webhook.NotConnected(_store, _forge, repo)
		return &forgeFailed{err, repoUser.Login}
	}
	webhook.Connected(_store, _forge, repo)
	return nil
}

// pullsMoved has the pull requests of the repo read at once if it is of
// another repo of its forge than was: those of that one are forgotten.
func pullsMoved(repo *model.Repo, was model.ForgeRemoteID) {
	if reader := server.Config.Services.Pulls; reader != nil && repo.IsActive && repo.ForgeRemoteID != was {
		reader.Moved(repo.ID)
	}
}

func repairRepoUser(c *gin.Context, repo *model.Repo, _store store.Store) (*model.User, error) {
	repoUser, err := pipeline.RepoUser(_store, repo)
	if err != nil {
		if errors.Is(err, types.ErrRecordNotExist) {
			oldUserID := repo.UserID
			sessionUser := session.User(c)
			repo.UserID = sessionUser.ID
			err = _store.UpdateRepo(repo)
			if err != nil {
				return nil, err
			}
			log.Debug().Msgf("Could not find repo user with ID %d during repo repair, set to repair request user with ID %d", oldUserID, sessionUser.ID)
			return sessionUser, nil
		}
		return nil, err
	}

	return repoUser, nil
}

// apiRepos are the repos as API v1 tells of them, with those of their settings the
// user may see. The settings, and the rights, are read at once. One that is only on the
// forge has none of its own. Where the permission of the user is too old, the settings
// for admins are absent: a list asks no forge, reading the one repo does, and with that
// the lists have them again.
func apiRepos(c *gin.Context, repos ...*model.Repo) ([]*model.APIRepo, error) {
	var ids []int64
	for _, repo := range repos {
		if repo.ID != 0 {
			ids = append(ids, repo.ID)
		}
	}
	settings, err := store.FromContext(c).RepoSettings(ids...)
	if err != nil {
		return nil, err
	}
	rights := v2Access(c).SettingRights(repos)
	all := make([]*model.APIRepo, len(repos))
	for i, repo := range repos {
		is, ok := settings[repo.ID]
		if !ok {
			is = model.ResolveSettings(server.Config.Pipeline.Settings.Below(nil, repo))
		}
		all[i] = model.NewAPIRepo(repo, is, rights[i])
	}
	return all, nil
}

func answerRepo(c *gin.Context, repo *model.Repo) {
	repos, err := apiRepos(c, repo)
	if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, repos[0])
}

func answerRepos(c *gin.Context, repos []*model.Repo) {
	all, err := apiRepos(c, repos...)
	if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, all)
}

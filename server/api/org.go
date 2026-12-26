// Copyright 2022 Woodpecker Authors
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
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// GetOrgs
//
//	@Summary		List organizations
//	@Description	Returns all registered orgs in the system. Requires admin rights.
//	@Router			/orgs [get]
//	@Produce		json
//	@Success		200	{array}	Org
//	@Tags			Orgs
//	@Param			Authorization	header	string	true	"Insert your personal access token"				default(Bearer <personal access token>)
//	@Param			page			query	int		false	"for response pagination, page offset number"	default(1)
//	@Param			perPage			query	int		false	"for response pagination, max items per page"	default(50)
func GetOrgs(c *gin.Context) {
	orgs, err := store.FromContext(c).OrgList(session.Pagination(c).All())
	if err != nil {
		c.String(http.StatusInternalServerError, "Error getting user list. %s", err)
		return
	}
	c.JSON(http.StatusOK, orgs)
}

// GetOrg
//
//	@Summary	Get an organization
//	@Router		/orgs/{org_id} [get]
//	@Produce	json
//	@Success	200	{array}	Org
//	@Tags		Organization
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		org_id			path	string	true	"the organization's id"
func GetOrg(c *gin.Context) {
	org := session.Org(c)
	c.JSON(http.StatusOK, org)
}

// GetOrgPermissions
//
//	@Summary	Get the permissions of the currently authenticated user for the given organization
//	@Router		/orgs/{org_id}/permissions [get]
//	@Produce	json
//	@Success	200	{array}	OrgPerm
//	@Tags		Organization permissions
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		org_id			path	string	true	"the organization's id"
func GetOrgPermissions(c *gin.Context) {
	user := session.User(c)
	org := session.Org(c)

	if user == nil {
		c.JSON(http.StatusOK, &model.OrgPerm{})
		return
	}

	_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from user")
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	if (org.IsUser && perm.OwnOrg(user, org)) || (user.Admin && !org.IsUser) {
		c.JSON(http.StatusOK, &model.OrgPerm{
			Member: true,
			Admin:  true,
		})
		return
	} else if org.IsUser {
		c.JSON(http.StatusOK, &model.OrgPerm{})
		return
	}

	// orgs of other forges can share a name with orgs of the user's forge,
	// so a membership looked up on the user's forge proves nothing about them
	if org.ForgeID != user.ForgeID {
		c.JSON(http.StatusOK, &model.OrgPerm{})
		return
	}

	perm, err := server.Config.Services.Membership.Get(c, _forge, user, org.Name)
	if err != nil {
		c.String(http.StatusInternalServerError, "Error getting membership for %d. %s", org.ID, err)
		return
	}

	c.JSON(http.StatusOK, perm)
}

// LookupOrg
//
//	@Summary	Lookup an organization by full name
//	@Router		/orgs/lookup/{org_full_name} [get]
//	@Produce	json
//	@Success	200	{object}	Org
//	@Tags		Orgs
//	@Param		Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		org_full_name	path	string	true	"the organizations full name / slug"
//	@Param		forge_id		query	int		false	"the forge it is of: another than one's own for admins of the server alone, none for a guest"
func LookupOrg(c *gin.Context) {
	_store := store.FromContext(c)
	user := session.User(c)
	orgFullName := strings.TrimLeft(c.Param("org_full_name"), "/")

	var forgeID int64
	if asked := c.Query("forge_id"); asked != "" {
		id, err := strconv.ParseInt(asked, 10, 64)
		if err != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		forgeID = id
	}
	if forgeID != 0 && (user == nil || !user.Admin && forgeID != user.ForgeID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if user != nil && forgeID == 0 {
		forgeID = user.ForgeID
	}

	var org *model.Org
	var err error
	if forgeID == 0 {
		org, err = _store.OrgLookup(orgFullName)
		if err != nil {
			if err.Error() == "found more than one org with this name" {
				_ = c.AbortWithError(http.StatusBadRequest, err)
				return
			}
			handleDBError(c, err)
			return
		}
	} else {
		org, err = _store.OrgFindByName(orgFullName, forgeID)
		if err != nil {
			handleDBError(c, err)
			return
		}
	}

	// don't leak private org infos
	if org.Private {
		if user == nil {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		if !user.Admin && org.Name != user.Login {
			c.AbortWithStatus(http.StatusNotFound)
			return
		} else if !user.Admin {
			// a guest has no forge: only a user is asked about
			_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
			if err != nil {
				log.Error().Err(err).Msg("Cannot get forge from user")
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
			perm, err := server.Config.Services.Membership.Get(c, _forge, user, org.Name)
			if err != nil {
				log.Error().Err(err).Msg("failed to check membership")
				c.Status(http.StatusInternalServerError)
				return
			}

			if perm == nil || !perm.Member {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
		}
	}

	c.JSON(http.StatusOK, org)
}

// PatchOrg
//
//	@Summary	Update an organization
//	@Router		/orgs/{org_id} [patch]
//	@Produce	json
//	@Success	200	{object}	Org
//	@Tags		Organization
//	@Param		Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param		org_id			path	string		true	"the organization's id"
//	@Param		org				body	OrgPatch	true	"the org's updated data"
func PatchOrg(c *gin.Context) {
	_store := store.FromContext(c)
	org := session.Org(c)

	in := new(model.OrgPatch)
	if err := c.Bind(in); err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	if in.RequireOrgAgents != nil {
		org.RequireOrgAgents = *in.RequireOrgAgents
		if err := _store.OrgUpdate(org, "require_org_agents"); err != nil {
			handleDBError(c, err)
			return
		}
	}

	c.JSON(http.StatusOK, org)
}

// DeleteOrg
//
//	@Summary		Delete an organization
//	@Description	Deletes the given org with its repos, their pipelines and logs, and its secrets, registries
//	@Description	and agents. Requires admin rights. 409 with how many while pipelines of its repos are not
//	@Description	over.
//	@Router			/orgs/{org_id} [delete]
//	@Produce		plain
//	@Success		204
//	@Tags			Orgs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	string	true	"the org's id"
func DeleteOrg(c *gin.Context) {
	_store := store.FromContext(c)
	org := session.Org(c)

	if err := withoutOrg(c, org, func(repoIDs []int64) error { return _store.OrgDelete(org.ID, repoIDs) }); err != nil {
		abortWithoutOrg(c, err, org.Name, "Its", "it")
		return
	}

	c.Status(http.StatusNoContent)
}

// deletedPart is why not all was deleted: what failed after the repos were turned off.
type deletedPart struct {
	what string
	error
}

func (e *deletedPart) Unwrap() error { return e.error }

// withoutOrg has deletes delete the organization with those repos in the store, and all of
// it that is not there: before, the logs of its repos, which are turned off; after, the
// work of its agents.
// Nothing is touched while a pipeline of them is not over, see refuseUnfinished. The error
// is a *deletedPart once something is.
func withoutOrg(c *gin.Context, org *model.Org, deletes func(repoIDs []int64) error) error {
	_store := store.FromContext(c)
	repos, unlock, err := lockReposOf(c, _store, org)
	if err != nil {
		return err
	}
	defer unlock()
	agents, err := _store.AgentListForOrg(org.ID, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return err
	}
	if err := turnOffFinished(_store, repos); err != nil {
		return err
	}

	part := func(what string, err error) error {
		if len(repos) == 0 || errors.Is(err, types.ErrRecordNotExist) {
			return err
		}
		return &deletedPart{what, err}
	}
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		if err := deleteStoredRepoLogs(c, _store, repo); err != nil {
			return part("the store of the logs failed", err)
		}
		ids = append(ids, repo.ID)
	}
	switch err := deletes(ids); {
	case errors.Is(err, types.ErrOrgReposChanged):
		return part("another repository came meanwhile", err)
	case errors.Is(err, types.ErrLastAdmin):
		return part("no other admin has signed in", err)
	case err != nil:
		return part("the database failed", err)
	}
	for _, agent := range agents {
		server.Config.Services.Scheduler.KickAgentWorkers(agent.ID)
	}
	return nil
}

// lockReposOf holds all repos of the organization, see lockRepo, and gives them as they are
// then. One that is of another organization by then is left out. It is a conflict when the
// organization has another one by the time all are held.
func lockReposOf(c *gin.Context, _store store.Store, org *model.Org) (held []*model.Repo, unlock func(), err error) {
	var unlocks []func()
	unlockAll := func() {
		for _, unlock := range unlocks {
			unlock()
		}
	}
	defer func() {
		if err != nil {
			unlockAll()
		}
	}()

	all := &model.ListOptionsWithAll{All: true}
	listed, err := _store.OrgRepoList(org, all)
	if err != nil {
		return nil, nil, err
	}
	// by the ID: two that hold many never wait for each other
	slices.SortFunc(listed, func(a, b *model.Repo) int { return cmp.Compare(a.ID, b.ID) })
	ids := make(map[int64]bool, len(listed))
	for _, repo := range listed {
		_, release, err := lockRepo(c, _store, repo)
		if errors.Is(err, types.ErrRecordNotExist) {
			continue // deleted meanwhile
		}
		if err != nil {
			return nil, nil, err
		}
		if repo.OrgID != org.ID {
			release()
			continue
		}
		unlocks = append(unlocks, release)
		held, ids[repo.ID] = append(held, repo), true
	}

	now, err := _store.OrgRepoList(org, all)
	if err != nil {
		return nil, nil, err
	}
	if slices.ContainsFunc(now, func(repo *model.Repo) bool { return !ids[repo.ID] }) {
		return nil, nil, types.ErrOrgReposChanged
	}
	return held, unlockAll, nil
}

// turnOffFinished turns off the repos, which are held, when no pipeline of them is
// unfinished; else all stay as they are.
func turnOffFinished(_store store.Store, repos []*model.Repo) (err error) {
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		ids = append(ids, repo.ID)
	}
	if err := refuseUnfinished(_store, ids...); err != nil {
		return err
	}
	var off []*model.Repo
	defer func() {
		if err == nil {
			return
		}
		for _, repo := range off {
			repo.IsActive = true
			if err := _store.UpdateRepo(repo); err != nil {
				log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot turn a repo on again that is not deleted")
			}
		}
	}()
	for _, repo := range repos {
		if !repo.IsActive {
			continue
		}
		repo.IsActive = false
		off = append(off, repo)
		if err := _store.UpdateRepo(repo); err != nil {
			return err
		}
	}
	// one may have begun before that
	return refuseUnfinished(_store, ids...)
}

// abortWithoutOrg answers with the error of withoutOrg; whose repos were turned off, and
// what is to be deleted once more.
func abortWithoutOrg(c *gin.Context, err error, name, whose, again string) {
	if part, ok := errors.AsType[*deletedPart](err); ok {
		deletedInPart(c, name, whose+" repositories are turned off", again, part, part.what)
		return
	}
	if errors.Is(err, types.ErrOrgReposChanged) {
		c.String(http.StatusConflict, "The repositories changed meanwhile: try again.")
		c.Abort()
		return
	}
	if _, refused := errors.AsType[*view.Error](err); refused {
		abortUnfinished(c, err)
		return
	}
	handleDBError(c, err)
}

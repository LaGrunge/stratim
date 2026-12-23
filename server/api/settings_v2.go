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
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// maxSettingsBody is the longest body of a change of settings.
const maxSettingsBody = 64 << 10

// Who may read settings, and who may change them: of a repo whoever may read it,
// and its admins; of an organization its members, and its admins; of the server
// every user, and the admins of the server. A bot token reads those of its repos,
// and changes none: only the read of a repo's is open to it, see the router.

// RepoSettingsV2 tells the settings of a repo.
//
//	@Summary		Settings of a repo
//	@Description	The settings that hold for a repo, each with its value, the level it comes from (repo, org, server, or
//	@Description	default when none sets it) and what the repo sets itself. Whoever may read the repo may read them.
//	@Router			/v2/repos/{repo_id}/settings [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func RepoSettingsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := settingsID(c, "repo_id")
		if !ok {
			return
		}
		settings, err := views.RepoSettings(v2Access(c), strconv.FormatInt(id, 10))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		session.SetBotAuditRepo(c, id)
		writeSettings(c, settings)
	}
}

// PatchRepoSettingsV2 changes the settings of a repo itself.
//
//	@Summary		Change the settings of a repo
//	@Description	Sets the settings given for the repo, null has one inherited again; those not given stay. What its open
//	@Description	pull requests wait for is told anew within moments, by pr.updated events. For admins of the repo, not with
//	@Description	a bot token. A setting there is not, or a value it cannot have, is refused, and nothing is changed.
//	@Router			/v2/repos/{repo_id}/settings [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int				true	"the id of the repo"
//	@Param			settings		body	SettingsPatch	true	"the settings to change"
func PatchRepoSettingsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := settingsID(c, "repo_id")
		if !ok {
			return
		}
		access := v2Access(c)
		repo, err := access.FindRepo(strconv.FormatInt(id, 10))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		perm, err := session.PrincipalOf(c).Perm(c, access.Store(), session.RepoForge(repo), repo, time.Now())
		if err != nil {
			writeV2Error(c, err)
			return
		}
		if !perm.Admin {
			abortV2f(c, view.Forbidden, "only an admin of the repo changes its settings")
			return
		}
		if !patchSettings(c, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName) {
			return
		}
		settings, err := views.RepoSettings(access, strconv.FormatInt(id, 10))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		writeSettings(c, settings)
	}
}

// OrgSettingsV2 tells the settings of an organization.
//
//	@Summary		Settings of an organization
//	@Description	The settings that hold for the repos of the organization that set none themselves, as those of a repo are
//	@Description	told. For its members.
//	@Router			/v2/orgs/{org_id}/settings [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
func OrgSettingsV2(c *gin.Context) {
	if org, _ := settingsOrg(c); org != nil {
		answerSettings(c, model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}, org.Name)
	}
}

// PatchOrgSettingsV2 changes the settings of an organization.
//
//	@Summary		Change the settings of an organization
//	@Description	As those of a repo are changed, for all repos of the organization that do not set them themselves. For
//	@Description	admins of the organization, not with a bot token.
//	@Router			/v2/orgs/{org_id}/settings [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int				true	"the id of the organization"
//	@Param			settings		body	SettingsPatch	true	"the settings to change"
func PatchOrgSettingsV2(c *gin.Context) {
	org, perm := settingsOrg(c)
	if org == nil {
		return
	}
	if !perm.Admin {
		abortV2f(c, view.Forbidden, "only an admin of the organization changes its settings")
		return
	}
	of := model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}
	if patchSettings(c, of, org.Name) {
		answerSettings(c, of, org.Name)
	}
}

// ServerSettingsV2 tells the settings of the server.
//
//	@Summary		Settings of the server
//	@Description	The settings that hold for the repos that neither set them themselves nor by their organization, as those of
//	@Description	a repo are told. For every user.
//	@Router			/v2/settings [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		401	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func ServerSettingsV2(c *gin.Context) {
	answerSettings(c, model.SettingsOf{Level: model.SettingsServer}, "")
}

// PatchServerSettingsV2 changes the settings of the server.
//
//	@Summary		Change the settings of the server
//	@Description	As those of a repo are changed, for all repos that neither set them themselves nor by their organization.
//	@Description	For admins of the server, not with a bot token.
//	@Router			/v2/settings [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.SettingsView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			settings		body	SettingsPatch	true	"the settings to change"
func PatchServerSettingsV2(c *gin.Context) {
	if !session.User(c).Admin {
		abortV2f(c, view.Forbidden, "only an admin of the server changes its settings")
		return
	}
	of := model.SettingsOf{Level: model.SettingsServer}
	if patchSettings(c, of, "") {
		answerSettings(c, of, "")
	}
}

// SettingsPatch are the settings to change: one left out stays, null has it
// inherited again.
type SettingsPatch struct {
	// ReviewBeforeMerge is required, not_required or null.
	ReviewBeforeMerge *string `extensions:"x-nullable" json:"review_before_merge,omitempty"`
} //	@name	SettingsPatch

func settingsID(c *gin.Context, param string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		abortV2f(c, view.Invalid, "%s: want an id", param)
		return 0, false
	}
	return id, true
}

// settingsOrg is the organization of the request, and what its user may do there.
// One they are no member of is as one there is not: nil, and the request answered.
func settingsOrg(c *gin.Context) (*model.Org, *model.OrgPerm) {
	id, ok := settingsID(c, "org_id")
	if !ok {
		return nil, nil
	}
	org, err := store.FromContext(c).OrgGet(id)
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return nil, nil
	}
	perm, err := session.OrgPerm(c, session.User(c), org)
	if err != nil {
		writeV2Error(c, err)
		return nil, nil
	}
	if !perm.Member && !perm.Admin {
		writeV2Error(c, errNotFound)
		return nil, nil
	}
	return org, perm
}

// patchSettings writes the settings of the body and has the pull requests they
// hold of judged again; false once the request is answered with why not.
func patchSettings(c *gin.Context, of model.SettingsOf, name string) bool {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxSettingsBody))
	if err != nil {
		abortV2f(c, view.Invalid, "body: %s", err)
		return false
	}
	var patch model.SettingsPatch
	if err := json.Unmarshal(body, &patch); err != nil || patch == nil {
		abortV2f(c, view.Invalid, "body: want a JSON object of settings")
		return false
	}
	if err := patch.Validate(of.Level); err != nil {
		abortV2f(c, view.Invalid, "%s", err)
		return false
	}
	if len(patch) == 0 {
		return true
	}
	if err := store.FromContext(c).SettingsPatch(of, patch); err != nil {
		writeV2Error(c, notFoundOr(err))
		return false
	}
	log.Info().Str("user", session.User(c).Login).Str("level", string(of.Level)).Int64("id", of.ID).Str("name", name).
		Interface("settings", patch).Msg("settings changed")
	if patch.Judges() {
		judgePulls(of)
	}
	return true
}

// judgePulls has the open pull requests judged again that the settings hold of.
// One that is not queued is judged as the list of its repo is next read.
func judgePulls(of model.SettingsOf) {
	reader := server.Config.Services.Pulls
	if reader == nil {
		return
	}
	if err := reader.Judge(of); err != nil {
		log.Error().Err(err).Str("level", string(of.Level)).Int64("id", of.ID).
			Msg("cannot have the pull requests judged by the settings at once: they are as their list is next read")
	}
}

func answerSettings(c *gin.Context, of model.SettingsOf, name string) {
	levels, err := store.FromContext(c).Settings(of)
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return
	}
	writeSettings(c, view.NewSettingsView(of.ID, name, levels))
}

func writeSettings(c *gin.Context, settings *view.SettingsView) {
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, settings)
}

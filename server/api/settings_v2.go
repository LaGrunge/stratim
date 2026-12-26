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
	"errors"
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

// Who may read settings, and who may change them: of a repo whoever may read it, and
// its admins; of an organization its members, and its admins. A bot token reads those of
// its repos, and with the scope settings changes some of them, see mayChangeSettings.
// Which of them each sees and changes is told by the registry (model.SettingSpec).

// RepoSettingsV2 tells the settings of a repo.
//
//	@Summary		Settings of a repo
//	@Description	The settings that hold for a repo, by the keys of /v2/settings/schema, each with its value, the level it
//	@Description	comes from (repo, org, or default when none sets it), what the repo sets itself and what it inherits.
//	@Description	Whoever may read the repo may read them, but those of the sections access and extensions: its admins.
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

// SettingsSchemaV2 tells the settings there are.
//
//	@Summary		The settings there are
//	@Description	Each setting of repos and organizations with its key, type, levels, default and words to search it by,
//	@Description	and all sections of the settings of a repo, an organization, the user (you) and the server, those that are
//	@Description	lists too, as secrets. Each level tells who sees and who changes it there: whether that is the user follows
//	@Description	from their rights, as /v2/repos and /v2/orgs tell them.
//	@Description	The same for everybody, and no values. With If-None-Match and the ETag of a schema that did not change, 304.
//	@Router			/v2/settings/schema [get]
//	@Produce		json
//	@Success		200	{object}	model.SettingsSchema
//	@Success		304
//	@Failure		401	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func SettingsSchemaV2(views *view.Service) gin.HandlerFunc {
	etag := view.ETagOf(views.SettingsSchema)
	return func(c *gin.Context) { writeTagged(c, views.SettingsSchema, etag) }
}

const (
	settingsHistoryDefault = 50
	settingsHistoryMax     = 100
)

// settingsHistoryQuery reads which entries of the journal a request asks for.
func settingsHistoryQuery(c *gin.Context) (view.SettingsHistoryQuery, error) {
	q := view.SettingsHistoryQuery{Key: c.Query("key"), By: c.Query("by")}
	var err error
	if q.Limit, err = queryLimit(c, settingsHistoryDefault, settingsHistoryMax); err != nil {
		return q, err
	}
	if cursor := c.Query("cursor"); cursor != "" {
		if q.Before, err = strconv.ParseInt(cursor, 10, 64); err != nil || q.Before <= 0 {
			return q, errBadCursor
		}
	}
	return q, nil
}

// RepoSettingsHistoryV2 tells who changed the settings of a repo.
//
//	@Summary		Who changed the settings of a repo
//	@Description	The changes of its settings, secrets, registries and crons, the newest first, a page at a time: next_cursor
//	@Description	asks for the next page. Those of the settings of its organization are told too, overridden where the repo
//	@Description	sets its own. Told are those of what the user may see. Of a secret, a password or a variable it is told that
//	@Description	it is new, never the value; of the address of a service the host alone. A cron of the config is changed
//	@Description	there: only that it was turned on or off is told. Of the logs of steps, admins of the repo are told which
//	@Description	somebody deleted.
//	@Router			/v2/repos/{repo_id}/settings/history [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsHistory
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
//	@Param			key				query	string	false	"a setting, a section for all that is of it, as builds, secrets or repository, or logs or forge"
//	@Param			by				query	string	false	"the login of who changed it"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"changes on a page, 1 to 100"	default(50)
func RepoSettingsHistoryV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := settingsID(c, "repo_id")
		if !ok {
			return
		}
		q, err := settingsHistoryQuery(c)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		history, repo, err := views.RepoSettingsHistory(v2Access(c), strconv.FormatInt(id, 10), q)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		session.SetBotAuditRepo(c, repo.ID)
		noStore(c)
		c.JSON(http.StatusOK, history)
	}
}

// OrgSettingsHistoryV2 tells who changed the settings of an organization.
//
//	@Summary		Who changed the settings of an organization
//	@Description	The changes of its settings, secrets and registries, as those of a repo are told. For its members.
//	@Router			/v2/orgs/{org_id}/settings/history [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsHistory
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
//	@Param			key				query	string	false	"a setting, or a section for all that is of it, as builds or secrets"
//	@Param			by				query	string	false	"the login of who changed it"
//	@Param			cursor			query	string	false	"the next_cursor of the page before"
//	@Param			limit			query	int		false	"changes on a page, 1 to 100"	default(50)
func OrgSettingsHistoryV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		q, err := settingsHistoryQuery(c)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		org, perm := settingsOrg(c)
		if org == nil {
			return
		}
		history, err := views.OrgSettingsHistory(store.FromContext(c), org.ID, settingRight(session.User(c), perm.Admin), q)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		noStore(c)
		c.JSON(http.StatusOK, history)
	}
}

// OrgSettingsOverridesV2 tells which repos of an organization set their own.
//
//	@Summary		Which repos of an organization set their own
//	@Description	By key the settings of the organization, each with how many active repos there are and those that set it
//	@Description	themselves, with what they set and who changed it last. Told are the repos, and of each the settings, that
//	@Description	the user may see. A setting that is changed entry by entry is left out. For the members of the organization.
//	@Router			/v2/orgs/{org_id}/settings/overrides [get]
//	@Produce		json
//	@Success		200	{object}	view.SettingsOverrides
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
func OrgSettingsOverridesV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, _ := settingsOrg(c)
		if org == nil {
			return
		}
		overrides, err := views.SettingsOverrides(v2Access(c), org)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		noStore(c)
		c.JSON(http.StatusOK, overrides)
	}
}

// tellLastChanges tells of each setting who changed it last. The settings are told without
// that when it cannot be read: they were read, or written, already.
func tellLastChanges(c *gin.Context, v *view.SettingsView, levels []model.LevelSettings) {
	if err := v.TellLastChanges(store.FromContext(c), levels); err != nil {
		log.Error().Err(err).Str("level", v.Level).Int64("id", v.ID).Msg("cannot read who changed the settings last")
	}
}

// PatchRepoSettingsV2 changes the settings of a repo itself.
//
//	@Summary		Change the settings of a repo
//	@Description	Sets the settings given for the repo, null has one inherited again; those not given stay. What its open
//	@Description	pull requests wait for is told anew within moments, by pr.updated events. For admins of the repo, some only
//	@Description	for those of the server; with the settings scope a bot token of an admin changes those whose token the
//	@Description	schema tells. A setting there is not, or a value it cannot have, is
//	@Description	refused, and nothing is changed. With the version of the settings read before, a change is refused once
//	@Description	somebody else changed some meanwhile: 409, with the settings as they are now. With dry_run all is told as
//	@Description	it would be, but the version, which is the one that holds, and nothing is written.
//	@Router			/v2/repos/{repo_id}/settings [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.SettingsChanged
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int				true	"the id of the repo"
//	@Param			settings		body	SettingsChange	true	"the settings to change"
func PatchRepoSettingsV2(c *gin.Context) {
	id, ok := settingsID(c, "repo_id")
	if !ok {
		return
	}
	repo, err := settingsRepo(c, strconv.FormatInt(id, 10))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	patchSettings(c, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName)
}

// settingsRepo is the repo, by id or full name, for one who is to change its settings:
// its forge is asked when what it told of them is old.
func settingsRepo(c *gin.Context, ref string) (*model.Repo, error) {
	if err := mayChangeSettings(c); err != nil {
		return nil, err
	}
	access := v2Access(c)
	repo, err := access.FindRepo(ref)
	if err != nil {
		return nil, err
	}
	perm, err := session.PrincipalOf(c).Perm(c, access.Store(), session.RepoForge(repo), repo, time.Now())
	switch {
	case err != nil:
		return nil, err
	case !perm.Admin && session.PermNeedsSync(session.User(c), repo, perm, time.Now()):
		return nil, awayError("only an admin of the repo changes its settings, and its forge does not tell now whether %s", whose(c, "you are one", "the owner of the bot token is one"))
	case !perm.Admin:
		return nil, view.Errorf(view.Forbidden, "only an admin of the repo changes its settings%s", whose(c, "", ", and the owner of the bot token is none"))
	}
	session.SetBotAuditRepo(c, repo.ID)
	return repo, nil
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
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
func OrgSettingsV2(c *gin.Context) {
	org, perm := settingsOrg(c)
	if org == nil {
		return
	}
	levels, err := store.FromContext(c).Settings(model.SettingsOf{Level: model.SettingsOrg, ID: org.ID})
	if err != nil {
		writeV2Error(c, notFoundOr(err))
		return
	}
	settings := view.NewSettingsView(levels, view.SettingsPerson(settingRight(session.User(c), perm.Admin)))
	tellLastChanges(c, settings, levels)
	writeSettings(c, settings)
}

// PatchOrgSettingsV2 changes the settings of an organization.
//
//	@Summary		Change the settings of an organization
//	@Description	As those of a repo are changed, for all repos of the organization that do not set them themselves. For
//	@Description	admins of the organization, not with a bot token.
//	@Router			/v2/orgs/{org_id}/settings [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.SettingsChanged
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Settings
//	@Param			Authorization	header	string			true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int				true	"the id of the organization"
//	@Param			settings		body	SettingsChange	true	"the settings to change"
func PatchOrgSettingsV2(c *gin.Context) {
	org, perm := settingsOrg(c)
	if org == nil {
		return
	}
	if !perm.Admin {
		abortV2f(c, view.Forbidden, "only an admin of the organization changes its settings")
		return
	}
	patchSettings(c, model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}, org.Name)
}

// SettingsChange is a change of the settings of a level.
type SettingsChange struct {
	// Settings are those to change, by key, each a value of the type the schema
	// tells: one left out stays, null has it inherited again. Of a map each entry is
	// changed so, by its key; null for all has all inherited.
	Settings model.SettingsPatch `json:"settings" swaggertype:"object"`
	// Version is that of the settings the change is made for; without it the change
	// is made whatever there is.
	Version string `json:"version,omitempty"`
	// DryRun has all told as it would be, and nothing written.
	DryRun bool `json:"dry_run,omitempty"`
} //	@name	SettingsChange

// settingRight is what an admin of a level, or somebody who is none, is to its
// settings.
func settingRight(user *model.User, admin bool) model.SettingRight {
	return view.SettingRightOf(user, view.RepoRights{Admin: admin})
}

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
		log.Warn().Err(err).Int64("org", org.ID).Msg("the forge does not tell what a user may do in an organization")
		writeV2Error(c, awayError("the forge does not tell now what you may do in the organization"))
		return nil, nil
	}
	if !perm.Member && !perm.Admin {
		writeV2Error(c, errNotFound)
		return nil, nil
	}
	return org, perm
}

// patchSettings changes the settings of the level as the body tells, for an admin of
// it, and answers with what became of them.
func patchSettings(c *gin.Context, of model.SettingsOf, name string) {
	var change SettingsChange
	if err := strictBody(c, &change); err != nil {
		writeV2Error(c, err)
		return
	}
	changed, err := setSettings(c, of, name, &change)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	noStore(c)
	c.JSON(http.StatusOK, changed)
}

// setSettings changes the settings of the level, for an admin of it, and tells what
// became of them, or those that hold now if somebody else was faster.
func setSettings(c *gin.Context, of model.SettingsOf, name string, change *SettingsChange) (*view.SettingsChanged, error) {
	if change.Settings == nil {
		return nil, view.InvalidError("settings: want an object of the settings to change")
	}
	who := v2Access(c).SettingsAdmin()
	before, after, err := changeSettings(c, of, name, change)
	if stale, ok := errors.AsType[*model.SettingsStale](err); ok {
		now := view.NewSettingsView(stale.Now, who)
		tellLastChanges(c, now, stale.Now)
		return nil, &view.Error{
			Kind: view.Conflict, Msg: "somebody changed the settings meanwhile, and nothing was written: look at those that hold now, and send the change again with their version",
			Settings: now,
		}
	}
	if err != nil {
		return nil, notFoundOr(err)
	}
	changed := view.NewSettingsChanged(before, after, who, change.DryRun)
	if !change.DryRun { // of what was only tried nobody is the one who changed it
		tellLastChanges(c, &changed.SettingsView, after)
	}
	return changed, nil
}

// changeSettings writes the change, by an admin of the level, and has the pull
// requests judged again that it is of. It gives the levels before and after it.
func changeSettings(c *gin.Context, of model.SettingsOf, name string, change *SettingsChange) (before, after []model.LevelSettings, err error) {
	user := session.User(c)
	if session.Bot(c) != nil {
		if of.Level != model.SettingsRepo {
			return nil, nil, view.Errorf(view.Forbidden, "a bot token changes the settings of repos only: ask an admin of the %s", of.Level)
		}
		if err := change.Settings.ForToken(); err != nil {
			return nil, nil, view.Errorf(view.Forbidden, "%s", err)
		}
	}
	switch err := change.Settings.Validate(of.Level, v2Access(c).SettingsAdmin().Changes, &server.Config.Pipeline.Settings); {
	case errors.Is(err, model.ErrSettingRight):
		return nil, nil, view.Errorf(view.Forbidden, "%s", err)
	case err != nil:
		return nil, nil, view.InvalidError("%s", err)
	}
	before, after, err = store.FromContext(c).SettingsPatch(of, change.Settings, change.Version, change.DryRun, changedBy(c))
	if refused, ok := errors.AsType[*model.SettingError](err); ok {
		return nil, nil, view.InvalidError("%s", refused)
	}
	if err != nil || change.DryRun || before[0].Version == after[0].Version {
		return before, after, err
	}
	log.Info().Str("user", user.Login).Str("level", string(of.Level)).Int64("id", of.ID).Str("name", name).
		Interface("settings", change.Settings.Told()).Msg("settings changed")
	if change.Settings.Judges() {
		judgePulls(of)
	}
	return before, after, nil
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

func writeSettings(c *gin.Context, settings *view.SettingsView) {
	noStore(c)
	c.JSON(http.StatusOK, settings)
}

func noStore(c *gin.Context) { c.Header("Cache-Control", "private, no-store") }

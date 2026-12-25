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
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	cron_scheduler "go.woodpecker-ci.org/woodpecker/v3/server/cron"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline/line"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// A preview tells the next cronPreviewRuns runs.
	cronPreviewRuns = 5
)

// CronRequest is a cron to make, or what to change of one: what is left out
// stays as it is.
type CronRequest struct {
	Name *string `json:"name,omitempty"`
	// Schedule is a cron expression, or @daily, @every 5m and the like.
	Schedule *string `json:"schedule,omitempty"`
	// Timezone is read as UTC when it is empty.
	Timezone *string `json:"timezone,omitempty"`
	// Branch is the default one of the repo when it is empty.
	Branch *string `json:"branch,omitempty"`
	// Workflow, by its name or file, is the only one that runs, with those it
	// depends on, whatever their when says of what starts them. Empty, all run
	// whose when lets the cron.
	Workflow *string `json:"workflow,omitempty"`
	// Variables are changed by name: a value is set, null removes the variable, and
	// one that is not named stays.
	Variables map[string]*string `extensions:"x-nullable-values" json:"variables,omitempty"`
	Enabled   *bool              `json:"enabled,omitempty"`
} //	@name	CronRequest

func (r *CronRequest) patch() *model.CronPatch {
	return &model.CronPatch{
		Name: r.Name, Schedule: r.Schedule, Timezone: r.Timezone, Branch: r.Branch,
		Workflow: r.Workflow, Variables: r.Variables, Enabled: r.Enabled,
	}
}

// CronPreviewRequest is a cron, or a change of one, to be told of.
type CronPreviewRequest struct {
	CronRequest
	// ID is the cron that would be changed, 0 for a new one.
	ID int64 `json:"id,omitempty"`
	// ScheduleOnly tells the next runs alone, and asks the forge nothing.
	ScheduleOnly bool `json:"schedule_only,omitempty"`
} //	@name	CronPreviewRequest

// CronsV2
//
//	@Summary		Crons of a repo
//	@Description	The crons of a repo as they are set up, by name. How their runs went is told by /v2/heads. Needs push
//	@Description	access to the repo; a bot token that only reads is told the names of the variables, not their values.
//	@Router			/v2/repos/{repo_id}/crons [get]
//	@Produce		json
//	@Success		200	{object}	view.CronList
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Repository cron jobs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func CronsV2(c *gin.Context) {
	list, err := cronsOf(c, c.Param("repo_id"))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// CreateCronV2
//
//	@Summary		Make a cron
//	@Description	Makes a cron, turned on unless told otherwise. It needs a name and a schedule. Needs push access to the
//	@Description	repo, and the settings scope of a bot token. What it would start is told by /v2/repos/{repo_id}/crons/preview.
//	@Router			/v2/repos/{repo_id}/crons [post]
//	@Accept			json
//	@Produce		json
//	@Success		201	{object}	view.CronView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Repository cron jobs
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int			true	"the id of the repo"
//	@Param			cron			body	CronRequest	true	"the cron"
func CreateCronV2(c *gin.Context) {
	repo, err := cronRepoToChange(c, c.Param("repo_id"))
	if err != nil {
		writeV2Error(c, err)
		return
	}
	var req CronRequest
	if err := strictBody(c, &req); err != nil {
		writeV2Error(c, err)
		return
	}
	cron, err := createCron(c, repo, req.patch())
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusCreated, view.NewCronView(repo, cron, v2Access(c).TellsValues(), time.Now()))
}

// PatchCronV2
//
//	@Summary		Change a cron
//	@Description	Changes what is given of a cron, and leaves the rest. An empty branch has it run on the default one again,
//	@Description	an empty workflow on all. Of the variables those named are set, or removed by null, and the others stay.
//	@Description	A cron of the config can only be turned on and off: 409. Needs push access to
//	@Description	the repo, and the settings scope of a bot token.
//	@Router			/v2/repos/{repo_id}/crons/{cron_id} [patch]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.CronView
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Repository cron jobs
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int			true	"the id of the repo"
//	@Param			cron_id			path	int			true	"the id of the cron"
//	@Param			cron			body	CronRequest	true	"what to change"
func PatchCronV2(c *gin.Context) {
	repo, id, err := cronToChange(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	var req CronRequest
	if err := strictBody(c, &req); err != nil {
		writeV2Error(c, err)
		return
	}
	cron, err := changeCron(c, repo, id, req.patch())
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, view.NewCronView(repo, cron, v2Access(c).TellsValues(), time.Now()))
}

// DeleteCronV2
//
//	@Summary		Delete a cron
//	@Description	Deletes a cron; the pipelines it started stay. One of the config is deleted there: 409. Needs push access
//	@Description	to the repo, and the settings scope of a bot token.
//	@Router			/v2/repos/{repo_id}/crons/{cron_id} [delete]
//	@Produce		json
//	@Success		204
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Tags			Repository cron jobs
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
//	@Param			cron_id			path	int		true	"the id of the cron"
func DeleteCronV2(c *gin.Context) {
	repo, id, err := cronToChange(c)
	if err == nil {
		err = deleteCron(c, repo, id)
	}
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// PreviewCronV2
//
//	@Summary		Preview a cron
//	@Description	Tells what a new cron, or a change of one, would do: its next runs, the workflows a run would start now
//	@Description	and why the others would not, the parameters they take, the names of crons the config asks for, and what is
//	@Description	wrong with it. Nothing is stored. Needs push access to the repo. A bot token that only reads is told of the
//	@Description	variables it gives itself, not of those the cron has: variables_hidden tells of it.
//	@Router			/v2/repos/{repo_id}/crons/preview [post]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.CronPreview
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Repository cron jobs
//	@Param			Authorization	header	string				true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int					true	"the id of the repo"
//	@Param			cron			body	CronPreviewRequest	true	"the cron"
func PreviewCronV2(previews *pipeline.Previewer) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req CronPreviewRequest
		repo, err := cronRepo(c, c.Param("repo_id"))
		if err == nil {
			err = strictBody(c, &req)
		}
		if err != nil {
			writeV2Error(c, err)
			return
		}
		preview, err := previewCron(c, previews, repo, req.ID, req.patch(), req.ScheduleOnly)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusOK, preview)
	}
}

// cronRepo is a repo whose crons the user of the request may see: one they may
// push to. Ref is its id or name.
func cronRepo(c *gin.Context, ref string) (*model.Repo, error) {
	return pushedRepo(c, ref, "crons")
}

// pushedRepo is a repo the user of the request may push to, by its id or name: only
// they see the what of it, as its crons.
func pushedRepo(c *gin.Context, ref, what string) (*model.Repo, error) {
	access := v2Access(c)
	repo, err := access.FindRepo(ref)
	if err != nil {
		return nil, err
	}
	perm, err := session.PrincipalOf(c).Perm(c, access.Store(), session.RepoForge(repo), repo, time.Now())
	if err != nil {
		return nil, err
	}
	if !perm.Push {
		return nil, view.Errorf(view.Forbidden, "the %s of a repo need push access to it%s", what, whose(c, "", ", which the owner of the bot token does not have"))
	}
	session.SetBotAuditRepo(c, repo.ID)
	return repo, nil
}

// cronRepoToChange is cronRepo for one who is to change its crons.
func cronRepoToChange(c *gin.Context, ref string) (*model.Repo, error) {
	if err := mayChangeSettings(c); err != nil {
		return nil, err
	}
	return cronRepo(c, ref)
}

func cronToChange(c *gin.Context) (*model.Repo, int64, error) {
	id, err := strconv.ParseInt(c.Param("cron_id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, 0, badRequest("cron_id: want a cron id")
	}
	repo, err := cronRepoToChange(c, c.Param("repo_id"))
	return repo, id, err
}

func cronsOf(c *gin.Context, ref string) (*view.CronList, error) {
	repo, err := cronRepo(c, ref)
	if err != nil {
		return nil, err
	}
	crons, err := store.FromContext(c).CronList(repo, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	return view.NewCronList(repo, crons, mayChangeSettings(c) == nil, v2Access(c).CanPush(repo), time.Now()), nil
}

// previewCron tells what the cron of the id would do once changed, or a new one
// when it is 0; with scheduleOnly its runs alone. What it would start is worked out
// from the pipeline the scheduler would make of it, by the code that starts one.
func previewCron(c *gin.Context, previews *pipeline.Previewer, repo *model.Repo, id int64, in *model.CronPatch, scheduleOnly bool) (*view.CronPreview, error) {
	_store := store.FromContext(c)
	now := time.Now()
	cron, was, hidden := newCron(repo), model.Cron{}, false
	if id != 0 {
		var err error
		if cron, err = _store.CronFind(repo, id); err != nil {
			return nil, notFoundOr(err)
		}
		if err := cron.CheckPatch(in); err != nil {
			return nil, view.Errorf(view.Conflict, "%s: %s", cron.Name, err)
		}
		was = *cron
		if !v2Access(c).CanPush(repo) {
			// errors and conditions would tell their values
			for name := range cron.Variables {
				if _, given := in.Variables[name]; !given {
					hidden = true
				}
			}
			cron.Variables = nil
		}
	}
	is, err := store.SettingsOf(_store, repo)
	if err != nil {
		return nil, err
	}
	name, branch := cron.Name, cron.Branch
	preview := &view.CronPreview{Problems: view.CronRepoProblems(repo), Next: []string{}, VariablesHidden: hidden, CancelsLast: line.Cancels(repo, is, &model.Pipeline{Event: model.EventCron})}
	problem := func(field, part, message string, blocks bool) {
		preview.Problems = append(preview.Problems, view.CronProblem{Field: field, Part: part, Message: message, Blocks: blocks})
	}
	scheduled := true
	for _, p := range patchCron(cron, in) {
		problem(p.Field, p.Part, p.Message, true)
		scheduled = scheduled && p.Field != "schedule" && p.Field != "timezone"
	}
	if id != 0 && mayChangeSettings(c) == nil {
		if err := runsHidden(c, &was, cron, in); err != nil {
			return nil, err
		}
	}

	if cron.Name != name {
		taken, err := _store.CronNameTaken(repo, cron.Name, cron.ID)
		if err != nil {
			return nil, err
		}
		if taken {
			problem("name", "", "there is a cron "+cron.Name+" already", true)
		}
	}
	if scheduled && cron.Enabled && repo.IsActive {
		if err := previewSchedule(preview, cron, now); err != nil {
			return nil, err
		}
	}
	if scheduleOnly || !repo.IsActive {
		return preview, nil
	}

	ctx, cancel := forgeContext(c)
	defer cancel()
	_, pl, err := cron_scheduler.CreatePipeline(ctx, _store, cron, now.Unix())
	if err != nil {
		reason, _ := cron_scheduler.MissedReason(err)
		switch reason {
		case model.CronMissedBranch:
			// checkCron looks for another branch only
			problem("branch", "", reason.Text(), cron.Branch != "" && cron.Branch != branch)
		case model.CronMissedToken, model.CronMissedRepo, model.CronMissedOwner, model.CronMissedUnsettled:
			problem("repo", "", reason.Text(), false)
		case model.CronMissedForge:
			return nil, forgeOutage(ctx, repo, err, "a cron")
		default:
			return nil, err
		}
		return preview, nil
	}
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		return nil, err
	}
	owner, err := _store.GetUser(repo.UserID)
	if err != nil {
		return nil, err
	}
	preview.Run, preview.Names, err = previewOf(ctx, _store, previews, _forge, owner, repo, pl)
	if err != nil {
		return nil, err
	}
	if all := preview.Run.Workflows; cron.Workflow != "" && len(all) > 0 &&
		!slices.ContainsFunc(all, func(w view.RunWorkflow) bool { return w.Name == cron.Workflow }) {
		problem("workflow", "", preview.Run.Branch+" has no workflow "+cron.Workflow, false)
	}
	return preview, nil
}

func previewSchedule(preview *view.CronPreview, cron *model.Cron, now time.Time) error {
	next, err := model.NextRuns(cron.Schedule, cron.Timezone, now, cronPreviewRuns)
	if err != nil {
		return err
	}
	for _, at := range next {
		preview.Next = append(preview.Next, view.TimeAt(at.Unix()))
	}
	preview.Skipped, preview.Repeated, err = model.ClockChanges(cron.Schedule, cron.Timezone, now)
	return err
}

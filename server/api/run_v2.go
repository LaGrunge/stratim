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
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// The message of a start by hand has at most runMessageMaxLen bytes.
	runMessageMaxLen = 1000
	// The branches of a repo are read branchesPerPage at a time, branchPages
	// pages at most.
	branchesPerPage = 100
	branchPages     = 20
	// The target and the task of a deployment have at most deployTextMaxLen bytes: more
	// is not stored.
	deployTextMaxLen = 250
	// So many targets used before are told.
	deployTargets = 5
	// So many are read for them: some may be left out.
	deployTargetsRead = 50
)

// RunRequest is a pipeline started by hand over /api/v2, or asked for what it
// would run.
type RunRequest struct {
	// Branch is the default one of the repo if not given. Its newest commit runs.
	Branch string `json:"branch"`
	// Workflow, if given, is the only one that runs, with those it depends on:
	// its name, or its file.
	Workflow string `json:"workflow"`
	// Variables are the values of parameters, and any others the steps get. An
	// empty value of a parameter is its default.
	Variables map[string]string `json:"variables"`
	// Message is told in the lists.
	Message string `json:"message"`
	// Deploy, if given, deploys a pipeline of the repo that passed, in place of a start
	// by hand: its commit runs with its config, on the event deployment. Branch,
	// Workflow and Message are not given then.
	Deploy *DeployRequest `json:"deploy"`
} //	@name	RunRequest

// DeployRequest is what a deployment is of and where to.
type DeployRequest struct {
	// Pipeline is the number of the one that is deployed.
	Pipeline int64 `json:"pipeline"`
	// To is the target: CI_PIPELINE_DEPLOY_TARGET of the steps. A preview does without.
	To string `json:"to"`
	// Task, if given, is CI_PIPELINE_DEPLOY_TASK of the steps.
	Task string `json:"task"`
} //	@name	DeployRequest

// RepoBranchesV2
//
//	@Summary		Branches of a repo
//	@Description	The branches a pipeline can be started on, read from the forge: the default one first, about 2000 at most.
//	@Description	Needs push access to the repo.
//	@Router			/v2/repos/{repo_id}/branches [get]
//	@Produce		json
//	@Success		200	{object}	view.BranchList
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Repositories
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int		true	"the id of the repo"
func RepoBranchesV2(c *gin.Context) {
	run, err := runOf(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	list, err := run.branches(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// PreviewRunV2
//
//	@Summary		Preview a pipeline started by hand
//	@Description	Tells what the same request to /v2/repos/{repo_id}/pipelines would start: the workflows that would run, why
//	@Description	the others would not, the parameters they take, the pipelines it would cancel, and what is wrong with the
//	@Description	config. Nothing is started or stored. Needs push access to the repo. 429, 503 and 504 are to be asked again:
//	@Description	too many configs at once, the forge or a service did not answer, no time was left. Of a deployment it tells the
//	@Description	targets used before too; 409 when the repo allows none, or the pipeline is of a fork or did not pass.
//	@Router			/v2/repos/{repo_id}/pipelines/preview [post]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.RunPreview
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		429	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			repo_id			path	int			true	"the id of the repo"
//	@Param			request			body	RunRequest	true	"what to start"
func PreviewRunV2(previews *pipeline.Previewer) gin.HandlerFunc {
	return func(c *gin.Context) {
		preview, err := previewRunV2(c, previews)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusOK, preview)
	}
}

func previewRunV2(c *gin.Context, previews *pipeline.Previewer) (*view.RunPreview, error) {
	run, err := runOf(c)
	if err != nil {
		return nil, err
	}
	req, err := run.request(c)
	if err != nil {
		return nil, err
	}
	ctx, cancel := forgeContext(c)
	defer cancel()
	_store := store.FromContext(c)
	if req.Deploy != nil {
		of, err := run.deployed(_store, session.User(c), req)
		if err != nil {
			return nil, err
		}
		got, err := previews.PreviewRestart(ctx, configBuildTurn, run.forge, _store, run.owner, run.repo, of)
		if err != nil {
			return nil, outageError(err, "the preview")
		}
		preview := newRunPreview(of, got)
		preview.Targets, err = targetsBefore(_store, run.repo.ID)
		return preview, err
	}
	pl, err := run.at(ctx, session.User(c), req)
	if err != nil {
		return nil, err
	}
	preview, _, err := previewOf(ctx, _store, previews, run.forge, run.owner, run.repo, pl)
	return preview, err
}

// previewOf is what the pipeline, not stored, would run, and the names of crons
// its config asks for.
func previewOf(ctx context.Context, _store store.Store, previews *pipeline.Previewer, _forge forge.Forge, owner *model.User, repo *model.Repo, pl *model.Pipeline) (*view.RunPreview, []view.CronNameUse, error) {
	got, err := previews.Preview(ctx, configBuildTurn, _forge, _store, owner, repo, pl)
	if err != nil {
		return nil, nil, outageError(err, "the preview")
	}
	return newRunPreview(pl, got), view.CronNames(got.Outlines), nil
}

func newRunPreview(pl *model.Pipeline, got *pipeline.Preview) *view.RunPreview {
	preview := view.NewRunPreview(pl.SelectedWorkflow, got.Items, got.Outlines, got.Errors)
	preview.Branch, preview.Commit, preview.CommitURL, preview.NoConfig = pl.Branch, pl.Commit, pl.ForgeURL, got.NoConfig
	for _, p := range got.Cancels {
		preview.Cancels = append(preview.Cancels, p.Number)
	}
	return preview
}

// StartRunV2
//
//	@Summary		Start a pipeline by hand
//	@Description	Starts a pipeline of the manual event on the newest commit of a branch, of all workflows that run on it, or
//	@Description	of one and those it depends on, and answers with it. Needs push access to the repo. A request sent again with
//	@Description	the same Idempotency-Key within an hour answers with the pipeline the first one made. If nothing would run,
//	@Description	none is made: 409. One whose config the forge does not give is made, and has the status error. With deploy it
//	@Description	is a deployment of a pipeline that passed, by the user of the request: 409 when the repo allows none, or the
//	@Description	pipeline is of a fork or did not pass.
//	@Router			/v2/repos/{repo_id}/pipelines [post]
//	@Accept			json
//	@Produce		json
//	@Success		201	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Failure		504	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string		true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			Idempotency-Key	header	string		false	"makes the request safe to send again, at most 200 bytes"
//	@Param			repo_id			path	int			true	"the id of the repo"
//	@Param			request			body	RunRequest	true	"what to start"
func StartRunV2(views *view.Service, keys IdempotencyKeys) gin.HandlerFunc {
	return func(c *gin.Context) {
		summary, err := startRunV2(c, views, keys)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusCreated, summary)
	}
}

func startRunV2(c *gin.Context, views *view.Service, keys IdempotencyKeys) (*view.PipelineSummary, error) {
	run, err := runOf(c)
	if err != nil {
		return nil, err
	}
	key := c.GetHeader(IdempotencyKeyHeader)
	if len(key) > idempotencyKeyMaxLen {
		return nil, badRequest("Idempotency-Key: want at most %d bytes", idempotencyKeyMaxLen)
	}
	req, err := run.request(c)
	if err != nil {
		return nil, err
	}
	if req.Deploy != nil && req.Deploy.To == "" {
		return nil, badRequest("deploy: want a target in to")
	}
	start := func(request *model.RequestKey) (int64, error) {
		if req.Deploy != nil {
			return run.deploy(c, req, request)
		}
		ctx, cancel := forgeContext(c)
		tmp, err := run.at(ctx, session.User(c), req)
		cancel()
		if err != nil {
			return 0, err
		}
		id, err := createPipelineOnce(c, run.repo, tmp, request)
		if errors.Is(err, pipeline.ErrFiltered) {
			return 0, view.Errorf(view.Conflict, "no workflow of %s would run", tmp.Branch)
		}
		return id, err
	}
	var id int64
	if key == "" {
		id, err = start(nil)
	} else {
		var replayed bool
		id, replayed, err = keys.Do(c.Request.Context(), store.FromContext(c), principalOf(session.PrincipalOf(c)), key, run.fingerprint(req), start)
		if replayed {
			c.Header("Idempotent-Replayed", "true")
		}
	}
	if err != nil {
		return nil, err
	}
	return madePipeline(c, views, id)
}

// createPipelineOnce makes a pipeline and tells its id. The request that has an
// idempotency key is stored with it, nil is one without. One that is stored and could not
// be started is made too: it is ended, and tells what is wrong, so that the request
// sent again makes no second one.
func createPipelineOnce(c *gin.Context, repo *model.Repo, tmp *model.Pipeline, request *model.RequestKey) (int64, error) {
	tmp.Request = request
	var stored int64
	_, err := pipeline.Create(c, store.FromContext(c), repo, tmp, pipeline.OnStored(func(p *model.Pipeline) { stored = p.ID }))
	if errors.Is(err, pipeline.ErrFiltered) {
		return 0, err
	}
	if err == nil || stored == 0 {
		return stored, err
	}
	end, ok := pipeline.WorkflowEndFromContext(c)
	if !ok {
		return 0, errors.Join(err, errors.New("no workflow end to end a pipeline with"))
	}
	if endErr := pipeline.EndUnstarted(c, end, stored, true, err); endErr != nil {
		return 0, errors.Join(err, endErr)
	}
	return stored, nil
}

// manualRun is a request about a pipeline started by hand: of a repo the user
// may push to.
type manualRun struct {
	repo *model.Repo
	// owner is who the repo is read as on its forge, as for any pipeline of it
	owner *model.User
	forge forge.Forge
}

// runOf is the repo of the request, its owner and its forge.
func runOf(c *gin.Context) (*manualRun, error) {
	id, err := strconv.ParseInt(c.Param("repo_id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, badRequest("repo_id: want a repo id")
	}
	access := v2Access(c)
	repo, err := access.FindRepo(strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}
	perm, err := session.PrincipalOf(c).Perm(c, access.Store(), session.RepoForge(repo), repo, time.Now())
	if err != nil {
		return nil, err
	}
	if !perm.Push {
		return nil, view.Errorf(view.Forbidden, "starting a pipeline needs push access to the repo")
	}
	if !repo.IsActive {
		return nil, view.Errorf(view.Conflict, "the repo is turned off")
	}
	if err := pipeline.Unsettled(repo); err != nil {
		return nil, conflictError(err)
	}
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		return nil, err
	}
	owner, err := access.Store().GetUser(repo.UserID)
	if err != nil {
		return nil, fmt.Errorf("cannot read the owner of %s: %w", repo.FullName, err)
	}
	forge.Refresh(c, _forge, access.Store(), owner)
	return &manualRun{repo: repo, owner: owner, forge: _forge}, nil
}

// request reads what to start.
func (r *manualRun) request(c *gin.Context) (*RunRequest, error) {
	var req RunRequest
	if err := strictBody(c, &req); err != nil {
		return nil, err
	}
	if req.Deploy != nil {
		return &req, req.checkDeploy()
	}
	if req.Branch == "" {
		req.Branch = r.repo.Branch
	}
	if req.Branch == "" {
		return nil, badRequest("branch: want one, the repo has no default branch")
	}
	req.Message = strings.TrimSpace(req.Message)
	if len(req.Message) > runMessageMaxLen {
		return nil, badRequest("message: want at most %d bytes", runMessageMaxLen)
	}
	return &req, nil
}

// checkDeploy refuses what does not go with a deployment.
func (r *RunRequest) checkDeploy() error {
	if r.Branch != "" || r.Workflow != "" || r.Message != "" {
		return badRequest("deploy: not with branch, workflow or message: a deployment has those of its pipeline")
	}
	return checkDeployTexts(&r.Deploy.To, &r.Deploy.Task)
}

// checkDeployTexts trims a target and a task, over each API, nil for one not given, and
// refuses those too long or with what cannot be seen.
func checkDeployTexts(texts ...*string) error {
	for _, text := range texts {
		if text == nil {
			continue
		}
		*text = strings.TrimSpace(*text)
		if len(*text) > deployTextMaxLen {
			return badRequest("deploy: want at most %d bytes in the target and in the task", deployTextMaxLen)
		}
		if strings.ContainsFunc(*text, func(c rune) bool { return unicode.In(c, unicode.Cc, unicode.Cf) }) {
			return badRequest("deploy: want no control or format characters in the target and in the task")
		}
	}
	return nil
}

// targetsBefore are the newest targets of the repo that can be deployed to again: the
// forge may have made a deployment to one that a request is refused.
func targetsBefore(_store store.Store, repoID int64) ([]string, error) {
	all, err := _store.DeployTargets(repoID, deployTargetsRead)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, target := range all {
		text := target
		if checkDeployTexts(&text) == nil && text == target && text != "" && len(targets) < deployTargets {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

// deployed is the pipeline to deploy, as its restart is to be: a deployment by the
// user. It is refused if the repo allows none, if it is of a fork, or if it did not pass.
func (r *manualRun) deployed(_store store.Store, user *model.User, req *RunRequest) (*model.Pipeline, error) {
	is, err := store.SettingsOf(_store, r.repo)
	if err != nil {
		return nil, err
	}
	if !model.AcceptDeployments.In(is) {
		return nil, view.Errorf(view.Conflict, "the repo does not allow deployments")
	}
	pl, err := _store.GetPipelineNumber(r.repo, req.Deploy.Pipeline)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, badRequest("deploy: there is no pipeline #%d", req.Deploy.Pipeline)
	}
	if err != nil {
		return nil, err
	}
	if err := view.Deployable(pl); err != nil {
		return nil, err
	}
	pipeline.AsDeployment(pl, user)
	pl.DeployTo, pl.DeployTask, pl.AdditionalVariables = req.Deploy.To, req.Deploy.Task, req.Variables
	return pl, nil
}

// deploy makes the deployment and tells its id, as createPipelineOnce does.
func (r *manualRun) deploy(c *gin.Context, req *RunRequest, request *model.RequestKey) (int64, error) {
	_store := store.FromContext(c)
	of, err := r.deployed(_store, session.User(c), req)
	if err != nil {
		return 0, err
	}
	of.Request = request
	made, err := pipeline.Restart(c, _store, of, r.owner, r.repo, nil)
	if errors.Is(err, pipeline.ErrFiltered) {
		return 0, view.Errorf(view.Conflict, "no workflow of #%d would run on a deployment to %s", req.Deploy.Pipeline, req.Deploy.To)
	}
	if err != nil {
		return 0, restartError(err)
	}
	return made.ID, nil
}

// at is the pipeline on the newest commit of the branch, not stored.
func (r *manualRun) at(ctx context.Context, user *model.User, req *RunRequest) (*model.Pipeline, error) {
	head, err := r.forge.BranchHead(ctx, r.owner, r.repo, req.Branch)
	if errors.Is(err, forge_types.ErrBranchNotFound) {
		return nil, badRequest("branch: there is no %s, or the login of the repo may not read it", req.Branch)
	}
	if err != nil {
		return nil, r.forgeError(ctx, err)
	}
	return createTmpPipeline(model.EventManual, head, user, &model.PipelineOptions{
		Message: req.Message, Branch: req.Branch, Variables: req.Variables, Workflow: builder.SanitizePath(req.Workflow),
	}), nil
}

// branches are those of the repo, its default one first.
func (r *manualRun) branches(c *gin.Context) (*view.BranchList, error) {
	ctx, cancel := forgeContext(c)
	defer cancel()
	list := &view.BranchList{Items: []string{}}
	seen := make(map[string]bool)
	add := func(branch string) bool {
		if branch == "" || seen[branch] {
			return false
		}
		seen[branch] = true
		list.Items = append(list.Items, branch)
		return true
	}
	add(r.repo.Branch)
	for page := 1; page <= branchPages; page++ {
		branches, err := r.forge.Branches(ctx, r.owner, r.repo, &model.ListOptions{Page: page, PerPage: branchesPerPage})
		if errors.Is(err, forge_types.ErrNotImplemented) {
			// it tells none: one can still be asked for
			break
		}
		if err != nil {
			return nil, r.forgeError(ctx, err)
		}
		added := false
		for _, branch := range branches {
			added = add(branch) || added
		}
		// a forge may give fewer on a page than asked for, and the last page
		// again past it
		if len(branches) == 0 || (page > 1 && !added) {
			return list, nil
		}
	}
	list.More = true
	return list, nil
}

// fingerprint tells one request from another with the same idempotency key.
func (r *manualRun) fingerprint(req *RunRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "run/%d/%q/%q/%q", r.repo.ID, req.Branch, req.Workflow, req.Message)
	if d := req.Deploy; d != nil {
		fmt.Fprintf(&b, "/deploy/%d/%q/%q", d.Pipeline, d.To, d.Task)
	}
	for _, name := range slices.Sorted(maps.Keys(req.Variables)) {
		fmt.Fprintf(&b, "/%q=%q", name, req.Variables[name])
	}
	return b.String()
}

// forgeAnswerTime is how long a request waits for all the forge is asked for it.
var forgeAnswerTime = 30 * time.Second

// forgeContext is the context of what the forge is asked for a request: it ends
// with the request, and after forgeAnswerTime.
func forgeContext(c *gin.Context) (context.Context, context.CancelFunc) {
	// not the context of gin, which another request gets once this one is answered;
	// the forge looks for the store in it
	return context.WithTimeout(store.InjectToContext(c.Request.Context(), store.FromContext(c)), forgeAnswerTime)
}

// forgeError tells that the forge did not answer: the same request may succeed
// later.
func (r *manualRun) forgeError(ctx context.Context, err error) error {
	return forgeOutage(ctx, r.repo, err, "a start by hand")
}

// forgeOutage tells that the forge did not answer about the repo what is needed for
// something.
func forgeOutage(ctx context.Context, repo *model.Repo, err error, needs string) error {
	log.Warn().Err(err).Str("repo", repo.FullName).Msgf("could not read from the forge what %s needs", needs)
	if out := ctx.Err(); out != nil {
		return outageError(out, "asking the forge")
	}
	return outageError(pipeline.ForgeUnavailable(repo, err), "asking the forge")
}

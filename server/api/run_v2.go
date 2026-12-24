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
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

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
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// A start by hand has a body of maxRunBody at most.
	maxRunBody = 256 << 10
	// Its message has at most runMessageMaxLen bytes.
	runMessageMaxLen = 1000
	// The branches of a repo are read branchesPerPage at a time, branchPages
	// pages at most.
	branchesPerPage = 100
	branchPages     = 20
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
} //	@name	RunRequest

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
//	@Description	config. Nothing is started or stored. Needs push access to the repo.
//	@Router			/v2/repos/{repo_id}/pipelines/preview [post]
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	view.RunPreview
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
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
	pl, err := run.at(c, req)
	if err != nil {
		return nil, err
	}
	got, err := previews.Preview(c, run.forge, store.FromContext(c), run.owner, run.repo, pl)
	switch {
	case pipeline.Unavailable(err):
		return nil, forgeV2Error(err)
	case err != nil:
		return nil, err
	}
	preview := view.NewRunPreview(pl.SelectedWorkflow, got.Items, got.Outlines, got.Errors)
	preview.Branch, preview.Commit, preview.CommitURL, preview.NoConfig = pl.Branch, pl.Commit, pl.ForgeURL, got.NoConfig
	for _, p := range got.Cancels {
		preview.Cancels = append(preview.Cancels, p.Number)
	}
	return preview, nil
}

// StartRunV2
//
//	@Summary		Start a pipeline by hand
//	@Description	Starts a pipeline of the manual event on the newest commit of a branch, of all workflows that run on it, or
//	@Description	of one and those it depends on, and answers with it. Needs push access to the repo. A request sent again with
//	@Description	the same Idempotency-Key within an hour answers with the pipeline the first one made. If nothing would run,
//	@Description	none is made: 409. One whose config the forge does not give is made, and has the status error.
//	@Router			/v2/repos/{repo_id}/pipelines [post]
//	@Accept			json
//	@Produce		json
//	@Success		201	{object}	view.PipelineSummary
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		409	{object}	apiv2.Error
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
	start := func() (int64, error) {
		tmp, err := run.at(c, req)
		if err != nil {
			return 0, err
		}
		var stored int64
		_, err = pipeline.Create(c, store.FromContext(c), run.repo, tmp, pipeline.OnStored(func(p *model.Pipeline) { stored = p.ID }))
		switch {
		case errors.Is(err, pipeline.ErrFiltered):
			return 0, view.Errorf(view.Conflict, "no workflow of %s would run", tmp.Branch)
		case err != nil && stored == 0:
			return 0, err
		case err != nil:
			// it is there, and tells what is wrong: the request sent again makes no second one
			end, ok := pipeline.WorkflowEndFromContext(c)
			if !ok {
				return 0, errors.Join(err, errors.New("no workflow end to end a pipeline with"))
			}
			if endErr := pipeline.EndUnstarted(c, end, stored, true, err); endErr != nil {
				return 0, errors.Join(err, endErr)
			}
		}
		return stored, nil
	}
	var id int64
	if key == "" {
		id, err = start()
	} else {
		var replayed bool
		id, replayed, err = keys.Do(c.Request.Context(), principalOf(session.PrincipalOf(c)), key, run.fingerprint(req), start)
		if replayed {
			c.Header("Idempotent-Replayed", "true")
		}
	}
	if err != nil {
		return nil, err
	}
	return views.Pipeline(v2Access(c), id)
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
	if err := strictBody(c, maxRunBody, &req); err != nil {
		return nil, err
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

// at is the pipeline on the newest commit of the branch, not stored.
func (r *manualRun) at(c *gin.Context, req *RunRequest) (*model.Pipeline, error) {
	head, err := r.forge.BranchHead(c, r.owner, r.repo, req.Branch)
	if errors.Is(err, forge_types.ErrBranchNotFound) {
		return nil, badRequest("branch: there is no %s, or the login of the repo may not read it", req.Branch)
	}
	if err != nil {
		return nil, forgeV2Error(err)
	}
	return createTmpPipeline(model.EventManual, head, session.User(c), &model.PipelineOptions{
		Message: req.Message, Branch: req.Branch, Variables: req.Variables, Workflow: builder.SanitizePath(req.Workflow),
	}), nil
}

// branches are those of the repo, its default one first.
func (r *manualRun) branches(c *gin.Context) (*view.BranchList, error) {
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
		branches, err := r.forge.Branches(c, r.owner, r.repo, &model.ListOptions{Page: page, PerPage: branchesPerPage})
		if errors.Is(err, forge_types.ErrNotImplemented) {
			// it tells none: one can still be asked for
			break
		}
		if err != nil {
			return nil, forgeV2Error(err)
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
	for _, name := range slices.Sorted(maps.Keys(req.Variables)) {
		fmt.Fprintf(&b, "/%q=%q", name, req.Variables[name])
	}
	return b.String()
}

// forgeV2Error tells that the forge did not answer: the same request may
// succeed later.
func forgeV2Error(err error) error {
	log.Warn().Err(err).Msg("could not read from the forge what a start by hand needs")
	if errors.Is(err, forge_types.ErrRateLimited) {
		return view.Errorf(view.Overloaded, "the forge takes no more requests for a while")
	}
	return view.Errorf(view.Timeout, "the forge did not answer as it should: %s", err)
}

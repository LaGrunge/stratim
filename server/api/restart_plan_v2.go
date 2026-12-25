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
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// maxStepWishes is how many steps a request for a plan names at most.
const maxStepWishes = 100

const (
	// How long a plan may take: it builds the config a few times.
	restartPlanTimeout = 30 * time.Second
	// When to ask again then.
	restartPlanRetry = 5 * time.Second
)

// configBuildsV2 are the configs built at a time to answer requests, for the plans of
// restarts and the previews of pipelines: a large one keeps a processor busy for
// seconds.
var configBuildsV2 = make(chan struct{}, 1)

// readersBuildsV2 are those for the plans of who may only read, and readersPlansV2 the
// plans, one at a time of each: they never keep a restart waiting.
var (
	readersBuildsV2 = make(chan struct{}, 1)
	readersPlansV2  turns
)

// restartWait is how long a restart waits to build its config: who asked for it wants it
// made.
var restartWait = time.Minute

// configBuildWait is how long a request waits for the config of another to be built.
var configBuildWait = 5 * time.Second

// acquireConfigBuild waits for a turn to build a config, one of builds, at most wait, and
// refuses as overloaded then.
func acquireConfigBuild(ctx context.Context, builds chan struct{}, wait time.Duration) (release func(), _ error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	select {
	case builds <- struct{}{}:
		return func() { <-builds }, nil
	case <-ctx.Done():
		return nil, errBuildsBusy()
	}
}

func errBuildsBusy() error {
	return &view.Error{Kind: view.Overloaded, Msg: "other configs are being built, try again", RetryAfter: restartPlanRetry}
}

func configBuildTurn(ctx context.Context) (func(), error) {
	return acquireConfigBuild(ctx, configBuildsV2, configBuildWait)
}

func readersBuildTurn(ctx context.Context) (func(), error) {
	return acquireConfigBuild(ctx, readersBuildsV2, configBuildWait)
}

// turns has each do one thing at a time.
type turns struct {
	mu sync.Mutex
	// ends is closed when the one of a name ended
	ends map[string]chan struct{}
}

// take waits until nothing of the name is done, at most configBuildWait, and refuses as
// overloaded then.
func (t *turns) take(ctx context.Context, name string) (release func(), _ error) {
	ctx, cancel := context.WithTimeout(ctx, configBuildWait)
	defer cancel()
	for {
		t.mu.Lock()
		busy, taken := t.ends[name]
		if !taken {
			end := make(chan struct{})
			if t.ends == nil {
				t.ends = make(map[string]chan struct{})
			}
			t.ends[name] = end
			t.mu.Unlock()
			return func() {
				t.mu.Lock()
				delete(t.ends, name)
				t.mu.Unlock()
				close(end)
			}, nil
		}
		t.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, errBuildsBusy()
		}
	}
}

// restartTurn has a restart wait longer. It is held for one build at a time, never while
// another is waited for.
func restartTurn(ctx context.Context) (func(), error) {
	return acquireConfigBuild(ctx, configBuildsV2, restartWait)
}

// RestartPlanV2
//
//	@Summary		Plan of a restart of the failed workflows
//	@Description	Tells what a restart of the failed workflows of the pipeline has to do, step by step, and changes nothing:
//	@Description	which steps run and which are credited, as they passed, each with its reason. A step that runs starts with
//	@Description	the checkout and the files of its inputs, so each has to name these, else its workflow runs from the start,
//	@Description	and the plan tells what to add. A restart given its key as plan_key does what it tells, or nothing. Who may
//	@Description	only read the repo gets it without the key, and without the forge or an extension being asked: 409 if it
//	@Description	takes these; so does a bot token without the restart scope.
//	@Description	Refused as the restart is: 409 if none failed since the failed workflows were restarted. 429, 503 and 504
//	@Description	are to be asked again: too many plans at once, the forge or a service did not answer, no time was left.
//	@Router			/v2/pipelines/{pipeline_id}/restart-plan [get]
//	@Produce		json
//	@Success		200	{object}	view.RestartPlan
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
//	@Param			pipeline_id		path	int			true	"the id of the pipeline"
//	@Param			run				query	[]string	false	"steps to run though they passed, each by its ref, or for all it fits by its name or as workflow/step"	collectionFormat(multi)
//	@Param			from_start		query	bool		false	"plans with the failed workflows run from the start; not with run"
func RestartPlanV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("pipeline_id"), 10, 64)
		if err != nil || id <= 0 {
			writeV2Error(c, badRequest("pipeline_id: want a pipeline id"))
			return
		}
		how := pipeline.FailedRestart{Run: c.QueryArray("run")}
		if from := c.Query("from_start"); from != "" {
			if how.FromStart, err = strconv.ParseBool(from); err != nil {
				writeV2Error(c, badRequest("from_start: want true or false"))
				return
			}
		}
		plan, err := restartPlanV2(c, views, id, how)
		if err != nil {
			writeV2Error(c, err)
			return
		}
		c.JSON(http.StatusOK, plan)
	}
}

func restartPlanV2(c *gin.Context, views *view.Service, id int64, how pipeline.FailedRestart) (*view.RestartPlan, error) {
	if len(how.Run) > maxStepWishes {
		return nil, badRequest("run: want at most %d steps", maxStepWishes)
	}
	if how.FromStart && len(how.Run) > 0 {
		return nil, badRequest("run: not with from_start, which runs every step")
	}
	pl, repo, perm, err := pipelineForPull(c, id)
	if err != nil {
		return nil, err
	}
	// a read asks neither the forge nor an extension
	bot := session.Bot(c)
	restarts := bot == nil || bot.HasScope(model.BotScopeRestart)
	if restarts && !perm.Push && session.PermNeedsSync(session.User(c), repo, perm, time.Now()) {
		return nil, awayError("whether you may restart it depends on push access to the repo, and its forge does not tell now whether you have it")
	}
	var next string
	how.Stored, next = !restarts || !perm.Push, view.RestartPlanOfReader
	if !how.Stored {
		err := view.RestartOfDeployment(store.FromContext(c), repo, pl, bot)
		if refused, ok := errors.AsType[*view.Error](err); ok {
			how.Stored, next = true, refused.Msg
		} else if err != nil {
			return nil, err
		}
	}
	_store := store.FromContext(c)
	owner, err := pipeline.RepoUser(_store, repo)
	if err != nil {
		return nil, err
	}
	if !how.Stored {
		if err := refreshUser(c, owner); err != nil {
			return nil, err
		}
	}
	// not the context of gin, which another request gets once this one is answered;
	// the forge looks for the store in it
	ctx := store.InjectToContext(c.Request.Context(), _store)
	ctx, cancel := context.WithTimeout(ctx, restartPlanTimeout)
	defer cancel()
	how.Turn = configBuildTurn
	if how.Stored {
		release, err := readersPlansV2.take(ctx, principalOf(session.PrincipalOf(c)))
		if err != nil {
			return nil, err
		}
		defer release()
		how.Turn = readersBuildTurn
	}
	plan, err := pipeline.PlanRestartFailed(ctx, _store, pl, owner, repo, how)
	if err != nil {
		return nil, restartError(err)
	}
	told, err := estimatedPlan(views, v2Access(c), repo, plan)
	if err != nil {
		return nil, err
	}
	if how.Stored {
		told.Key, told.Next = "", next
	}
	return told, nil
}

// restartTakes is about how many seconds the restart of a plan takes, 0 if that is not
// known.
func restartTakes(_store store.Store, repo *model.Repo, owner *model.User, plan *pipeline.RestartPlan) int64 {
	views := &view.Service{Durations: server.Config.Services.Durations}
	told, err := estimatedPlan(views, view.NewAccess(_store, view.Principal{User: owner}), repo, plan)
	if err != nil {
		log.Warn().Err(err).Int64("pipeline_id", plan.Asked.ID).Msg("cannot estimate a restart")
		return 0
	}
	if told.EstimateS == nil {
		return 0
	}
	return *told.EstimateS
}

// estimatedPlan is the plan as it is told, with how long it takes: a restart ends no
// sooner than the workflows that still run where they are.
func estimatedPlan(views *view.Service, a *view.Access, repo *model.Repo, plan *pipeline.RestartPlan) (*view.RestartPlan, error) {
	told, timings := restartPlanView(plan)
	if err := views.EstimateRestart(a, repo, plan.Asked, told, timings); err != nil {
		return nil, err
	}
	left, known := stillTakes(views, a.Store(), repo, plan)
	if !known {
		return told, nil
	}
	dependsOn := make([][]string, 0, len(plan.Workflows))
	for _, w := range plan.Workflows {
		dependsOn = append(dependsOn, w.DependsOn)
	}
	takes := func(of func(*view.RestartPlanWorkflow) *int64) *int64 {
		seconds := view.RestartTakes(told.Workflows, dependsOn, of)
		if seconds != nil {
			*seconds = max(*seconds, left)
		}
		return seconds
	}
	told.EstimateS = takes(func(w *view.RestartPlanWorkflow) *int64 { return w.EstimateS })
	told.WholeS = takes(func(w *view.RestartPlanWorkflow) *int64 { return w.WholeS })
	return told, nil
}

// stillTakes is about how many seconds the workflows taken over still run, 0 if each
// ended, and whether that is known.
func stillTakes(views *view.Service, _store store.Store, repo *model.Repo, plan *pipeline.RestartPlan) (int64, bool) {
	var latest int64
	for _, r := range plan.Reused {
		if r.AwaitsRerun || r.State.IsDone() {
			continue
		}
		if r.PipelineNumber != plan.From.Number || plan.From.Started == 0 {
			return 0, false
		}
		left, known := summary.ETA(plan.From, views.Durations.Typical(_store, repo, plan.From), time.Now())
		if !known {
			return 0, false
		}
		latest = max(latest, int64(left/time.Second))
	}
	return latest, true
}

// restartPlanView is the plan as it is told, with the timings of the steps of its
// workflows.
func restartPlanView(plan *pipeline.RestartPlan) (*view.RestartPlan, [][]view.StepTiming) {
	v := &view.RestartPlan{
		PipelineID: plan.Asked.ID, FromID: plan.From.ID, FromNumber: plan.From.Number, Key: plan.Key, Run: plan.Run, FromStart: plan.FromStart,
		Workflows: make([]view.RestartPlanWorkflow, 0, len(plan.Workflows)), Warnings: plan.Warnings, ConfigWarnings: plan.ConfigWarnings,
	}
	if p := plan.PassedIn; p != nil {
		v.PassedIn = &view.RestartPlanPipeline{ID: p.ID, Number: p.Number}
	}
	if p := plan.FurtherIn; p != nil {
		v.FurtherIn = &view.RestartPlanPipeline{ID: p.ID, Number: p.Number}
	}
	timings := make([][]view.StepTiming, 0, len(plan.Workflows))
	for _, w := range plan.Workflows {
		told, timing := plannedWorkflowView(w)
		v.Workflows, timings = append(v.Workflows, told), append(timings, timing)
	}
	for _, r := range plan.Reused {
		v.Reused = append(v.Reused, view.NewReusedView(r))
	}
	v.Next = view.RestartPlanNext
	if slices.ContainsFunc(v.Workflows, func(w view.RestartPlanWorkflow) bool {
		return slices.ContainsFunc(w.Mind, func(n view.RestartPlanNote) bool { return n.Add != "" })
	}) {
		v.Next += "; " + view.RestartPlanAdds
	}
	if slices.ContainsFunc(v.Workflows, func(w view.RestartPlanWorkflow) bool { return w.Credited > 0 }) {
		v.Next += "; " + view.RestartPlanCredits
	}
	return v, timings
}

func plannedWorkflowView(w *pipeline.PlannedWorkflow) (view.RestartPlanWorkflow, []view.StepTiming) {
	v := view.RestartPlanWorkflow{Name: w.Name, Variant: view.VariantOf(w.Environ), File: w.File, FromStep: w.From}
	if w.Whole != nil {
		v.WholeReason, v.Whole, v.WholeOf = string(w.Whole.Code), w.Whole.Why(), w.Whole.Of
	}
	if r := w.Ran; r != nil {
		v.WorkflowID, v.PipelineNumber, v.Status = r.WorkflowID, r.PipelineNumber, string(r.State)
	}
	for _, n := range w.Mind {
		v.Mind = append(v.Mind, view.RestartPlanNote{Code: string(n.Code), Step: n.Step, Text: n.Text, Add: n.Add, Without: n.Without})
	}
	stage := func(of map[compiler.StepRef]int, ref compiler.StepRef) int {
		if i, ok := of[ref]; ok {
			return i
		}
		return -1
	}
	timings := make([]view.StepTiming, 0, len(w.Steps))
	for i, d := range w.Steps {
		step := view.RestartPlanStep{
			Ref: w.Refs[i], Name: d.Name, Kind: string(d.Kind), Action: string(d.Action), Reason: string(d.Code), Why: d.Why,
			Of: d.Of, OnlyOnFailure: d.OnlyOnFailure,
		}
		if d.Gone != nil {
			step.Gone = &view.GoneOutput{Name: d.Gone.Name, ExpiredAt: view.TimeAt(d.Gone.Expired)}
		}
		timing := view.StepTiming{Stage: stage(w.Stages, d.StepRef), WholeStage: stage(w.WholeStages, d.StepRef), Daemon: w.Daemons[i], LastS: -1}
		if r := d.Ran; r != nil {
			step.StepID, step.PipelineNumber, step.Status = r.StepID, r.PipelineNumber, string(r.State)
			if r.State == model.StatusSuccess && r.Started > 0 && r.Finished >= r.Started {
				timing.LastS = r.Finished - r.Started
			}
		}
		switch d.Action {
		case continuation.Run:
			v.Run++
		case continuation.Credit:
			v.Credited++
		case continuation.Skip:
			v.Skipped++
		}
		v.Steps, timings = append(v.Steps, step), append(timings, timing)
	}
	return v, timings
}

// restartError is the error of a restart, or of the plan of one, as API v2 tells it.
func restartError(err error) error {
	switch {
	case errors.Is(err, &pipeline.ErrBadRequest{}):
		return badRequest("%s", err)
	case errors.Is(err, &pipeline.ErrConflict{}):
		return conflictError(err)
	case errors.Is(err, &pipeline.ErrNotFound{}):
		return view.Errorf(view.NotFound, "%s", err)
	}
	return outageError(err, "planning the restart")
}

// outageError is the error of what a request needs and did not get, or not in time,
// as API v2 tells it; another stays as it is.
func outageError(err error, doing string) error {
	if away, ok := errors.AsType[*pipeline.ErrUnavailable](err); ok {
		return unavailable(away)
	}
	// a request canceled has nobody who reads it
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &view.Error{Kind: view.Timeout, Msg: doing + " took too long, try again", RetryAfter: restartPlanRetry}
	}
	return err
}

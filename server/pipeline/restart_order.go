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

package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// restartOrder is a restart as it is asked for. One that is made and one that is
// only planned go the same way through it, so that the plan is what a restart
// does.
type restartOrder struct {
	forge forge.Forge
	store store.Store
	user  *model.User
	repo  *model.Repo
	// asked is the pipeline to restart, envs the variables given with that.
	asked *model.Pipeline
	envs  map[string]string
	// source is what a restart of the failed workflows is made out of, nil for a
	// restart of all.
	source *restartSource
	// The workflows go on from the steps that failed, as the wishes say, or with
	// fromStart run from the start.
	fromStart bool
	wishes    StepWishes
	// turn is waited for before each build of the config, nil for at once.
	turn Turn
	// estimate and stored are FailedRestart.Estimate and Stored.
	estimate func(*RestartPlan) int64
	stored   bool

	// key is that of the plan the request was shown, "" for whatever plan is now.
	key string

	// variables are those the restart runs with, files its config: see prepare.
	variables map[string]string
	files     []*forge_types.FileMeta
	// is are the settings of the repo, by prepare.
	is model.SettingsInForce
	// tried is what try planned.
	tried *triedRestart
}

// triedRestart is a plan made before the pipeline of the restart is.
type triedRestart struct {
	draft *model.Pipeline
	items *restartItems
	// further tells of a canceled restart that got further than this one starts, "" if
	// none did.
	further string
}

// restartForge is the forge to restart the pipeline with.
func restartForge(repo *model.Repo, asked *model.Pipeline) (forge.Forge, error) {
	if err := Unsettled(repo); err != nil {
		return nil, err
	}
	forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		msg := fmt.Sprintf("failure to load forge for repo '%s'", repo.FullName)
		log.Error().Err(err).Str("repo", repo.FullName).Msg(msg)
		return nil, errors.New(msg)
	}
	if asked.Status == model.StatusBlocked {
		return nil, &ErrBadRequest{Msg: "cannot restart a pipeline with status blocked"}
	}
	return forge, nil
}

// from is the pipeline the restart is made out of.
func (o *restartOrder) from() *model.Pipeline {
	if o.source != nil {
		return o.source.pipeline
	}
	return o.asked
}

// prepare reads what the restart runs with, and gives the pipeline it makes, not
// stored yet. It refuses what cannot be restarted.
func (o *restartOrder) prepare(ctx context.Context) (*model.Pipeline, error) {
	if o.source != nil {
		if err := o.source.refusal(o.asked); err != nil {
			return nil, err
		}
	}
	var err error
	if o.is, err = settingsOf(o.store, o.repo); err != nil {
		return nil, err
	}
	from := o.from()
	configs, err := pipelineConfigs(o.store, from.ID)
	if err != nil {
		log.Error().Err(err).Msgf("failure to get pipeline config for %s", o.repo.FullName)
		return nil, &ErrNotFound{Msg: fmt.Sprintf("failure to get pipeline config for %s. %s", o.repo.FullName, err)}
	}
	if err := LoadOpenPushes(o.store, from); err != nil {
		log.Error().Err(err).Str("repo", o.repo.FullName).Msg("cannot restart a pipeline")
		return nil, err
	}
	if o.stored && extended(server.Config.Services.Manager, o.is) {
		return nil, errOnlyByAsking
	}
	// the forge fetcher reuses them as they are; a config extension may replace them
	configService := server.Config.Services.Manager.ConfigServiceOf(o.is)
	if o.files, err = configService.Fetch(ctx, o.forge, o.user, o.repo, model.ConfigFile.In(o.is), from, configs, true); err != nil {
		if out := ctx.Err(); out != nil {
			return nil, out
		}
		log.Error().Err(err).Str("repo", o.repo.FullName).Msg("cannot get the config of a restart")
		return nil, configUnavailable(o.repo, err)
	}

	// a restart runs with the variables of the pipeline asked for, whatever
	// pipeline it is made out of
	o.variables = withRestartVariables(o.asked.AdditionalVariables, o.envs)
	made := newRestart(from, o.variables)
	made.PartialRestart = o.source != nil
	made.Request = o.asked.Request
	return made, nil
}

// newRestart is the pipeline a restart of all of from makes, not stored.
func newRestart(from *model.Pipeline, variables map[string]string) *model.Pipeline {
	made := createNewOutOfOld(from)
	made.Parent = from.Number
	made.FirstNumber = cmp.Or(from.FirstNumber, from.Number)
	made.RerunCount++
	made.PartialRestart = false
	made.ReusedWorkflows, made.EstimateS = nil, 0
	made.Version = version.String()
	made.AdditionalVariables = variables
	return made
}

func pipelineConfigs(store store.Store, pipelineID int64) ([]*forge_types.FileMeta, error) {
	configs, err := store.ConfigsForPipeline(pipelineID)
	if err != nil {
		return nil, err
	}
	var files []*forge_types.FileMeta
	for _, y := range configs {
		files = append(files, &forge_types.FileMeta{Data: y.Data, Name: y.Name})
	}
	return files, nil
}

// restartItems are what a restart of failed workflows runs.
type restartItems struct {
	items []*builder.Item
	// depStatus are the states of their dependencies that do not run again, see
	// pipelineTasks.
	depStatus map[string]map[string]model.StatusValue
	// workflows tell what becomes of each step of the items, one for each.
	workflows []*PlannedWorkflow
	// needs are the outputs the items start with that they do not make themselves, by
	// id.
	needs []int64
}

// rows are the workflows of the pipeline as they are stored, one for each item.
func (r *restartItems) rows(pipeline *model.Pipeline, repo *model.Repo) []*model.Workflow {
	enrichPipelineItemSteps(r.items, repo)
	for i, w := range r.workflows {
		wantCommit(r.items[i], w.commit())
	}
	workflows := workflowsFromPipelineBuilder(pipeline, r.items)
	for i, w := range r.workflows {
		workflows[i].Restart, workflows[i].ReusedSteps = w.restart(), w.reusedSteps()
	}
	return workflows
}

// wantCommit holds the clone of the workflow to the commit, if there is one. No failure
// of it is ignored then: the steps after it would go on without the code of those that
// passed.
func wantCommit(item *builder.Item, commit string) {
	if commit == "" {
		return
	}
	for _, stage := range item.Config.Stages {
		for _, step := range stage.Steps {
			if model.StepType(step.Type) == model.StepTypeClone && !step.Checkout {
				step.WantCommit, step.Failure = commit, model.FailureFail
			}
		}
	}
}

// plan parses the config of a restart of failed workflows and plans it, and
// records the reused workflows on the pipeline, a draft of the one to make.
//
// The config is parsed twice: once to plan, and again with the reused
// workflows known to the pipeline, so it sees CI_PIPELINE_REUSED_WORKFLOWS.
// The second parse decides what runs. If by it a workflow that was to go on from a
// step cannot, that runs from the start, and it is parsed once more. Like
// parsePipeline, it returns the diagnostics of the config as parseErr; planErr is
// a config the restart can't be planned for.
func (o *restartOrder) plan(ctx context.Context, pipeline *model.Pipeline) (_ *restartItems, parseErr, planErr error) {
	runs := ran.New(o.store)
	steps := newStepsPlanner(o, runs)
	old, err := steps.compared(ctx, o.source.workflows)
	if err != nil && notBuilt(ctx, o.repo, err) != nil {
		return nil, err, nil // told as that of a build
	}
	if err != nil {
		return nil, nil, err
	}
	parse := func(opts ...func(*builder.PipelineBuilder) error) ([]*builder.Item, error) {
		return parseInTurn(ctx, o.turn, o.forge, o.store, pipeline, o.user, o.repo, o.is, o.files, o.envs, opts...)
	}
	if err := ctx.Err(); err != nil { // out of time, or nobody waits for it
		return nil, nil, err
	}
	items, parseErr := parse()
	if pipeline_errors.HasBlockingErrors(parseErr) {
		return nil, parseErr, nil
	}
	first, err := selectWorkflows(old, items)
	if err != nil {
		return nil, parseErr, err
	}
	pipeline.ReusedWorkflows = first.reused

	if _, err := steps.settle(first.filter(items)); err != nil {
		return nil, parseErr, err
	}
	goesOn := func(b *builder.PipelineBuilder) error {
		b.GoesOn = steps.goesOn
		return nil
	}
	var plan *workflowSelection
	for settled := false; !settled; {
		if err := ctx.Err(); err != nil {
			return nil, parseErr, err
		}
		items, parseErr = parse(goesOn)
		if pipeline_errors.HasBlockingErrors(parseErr) {
			return nil, parseErr, nil
		}
		if plan, err = selectWorkflows(old, items); err != nil {
			return nil, parseErr, err
		}
		if settled, err = steps.settle(plan.filter(items)); err != nil {
			return nil, parseErr, err
		}
	}
	if !slices.EqualFunc(plan.reused, first.reused, sameReusedWorkflow) {
		// only if the workflows of the config depend on the variable itself
		log.Warn().Str("repo", o.repo.FullName).Int64("pipeline", pipeline.Number).
			Msg("the workflows of the config depend on CI_PIPELINE_REUSED_WORKFLOWS, which may not match the workflows that run")
	}
	pipeline.ReusedWorkflows = plan.reused
	for _, w := range []*pipeline_errors.PipelineError{plan.awaitingWarning(), plan.otherVariablesWarning()} {
		if w != nil {
			pipeline.Errors = append(pipeline.Errors, w)
		}
	}
	planned := &restartItems{items: plan.filter(items), depStatus: plan.depStatus}
	for _, item := range planned.items {
		planned.workflows = append(planned.workflows, steps.told(item))
	}
	if planned.needs, err = steps.needs(planned, plan.reused); err != nil {
		return nil, parseErr, &errReadRuns{err}
	}
	if err := o.wishes.check(planned.workflows); err != nil {
		return nil, parseErr, err
	}
	return planned, parseErr, nil
}

// try plans the restart of failed workflows for a pipeline that is not stored, a
// copy of the one to make with the number that one gets, and refuses one that has
// nothing to run or whose config cannot, with an *ErrConflict: so none is stored for
// it. An *ErrUnavailable is a try that may succeed another time.
func (o *restartOrder) try(ctx context.Context, made *model.Pipeline) error {
	if len(o.files) == 0 {
		return &ErrConflict{Msg: "pipeline definition not found"}
	}
	last, err := o.store.GetPipelineList(o.repo, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 1}}, nil)
	if err != nil {
		return &errReadRuns{err}
	}
	if len(last) == 0 {
		return &ErrNotFound{Msg: "the pipeline was deleted"}
	}
	draft := *made
	// its config may tell a pipeline by these, and the one before it
	draft.Number, draft.Created = cmp.Or(made.Number, last[0].Number+1), time.Now().Unix()
	planned, parseErr, err := o.plan(ctx, &draft)
	if errors.Is(parseErr, errOnlyByAsking) {
		return errOnlyByAsking
	}
	if out := notBuilt(ctx, o.repo, parseErr); out != nil {
		return out
	}
	if pipeline_errors.HasBlockingErrors(parseErr) {
		var wrong []string
		for _, e := range pipeline_errors.GetPipelineErrors(parseErr) {
			if !e.IsWarning {
				wrong = append(wrong, e.Message)
			}
		}
		if o.stored {
			return &ErrConflict{Msg: "the config of the pipeline does not run now"}
		}
		return &ErrConflict{Msg: "the config of the pipeline does not run now: " + strings.Join(wrong, "; ")}
	}
	if storeErr := (*errReadRuns)(nil); errors.As(err, &storeErr) || errors.Is(err, &ErrBadRequest{}) {
		return err
	}
	if err != nil {
		return &ErrConflict{Msg: err.Error()}
	}
	if len(planned.items) == 0 {
		return &ErrConflict{Msg: errNothingToRun.Error()}
	}
	draft.Errors = append(draft.Errors, pipeline_errors.GetPipelineErrors(parseErr)...)
	further, err := o.further(planned.workflows)
	if err != nil {
		return err
	}
	o.tried = &triedRestart{draft: &draft, items: planned, further: further}
	if o.key != "" && o.key != o.planKey() {
		return &ErrPlanChanged{Plan: o.told()}
	}
	return nil
}

const (
	// When to ask again for what did not answer.
	askAgainAfter = 10 * time.Second
	// The most a request is told to wait.
	maxAskAgainAfter = time.Hour
)

// ForgeUnavailable is the error of a forge that did not answer about the repo of a
// request, as that is told it.
func ForgeUnavailable(repo *model.Repo, err error) *ErrUnavailable {
	if !errors.Is(err, forge_types.ErrRateLimited) && !errors.Is(err, context.DeadlineExceeded) {
		return (&errUnavailable{cause: err, told: "the forge did not answer as it should: try again"}).toRequest()
	}
	told := (&errUnavailable{cause: &forgeAway{repo: repo.FullName, cause: err}}).toRequest()
	told.Msg = strings.TrimPrefix(told.Msg, repo.FullName+": ") // the request names it
	return told
}

// configUnavailable is that of the config that was not read.
func configUnavailable(repo *model.Repo, err error) *ErrUnavailable {
	if errors.Is(err, forge_types.ErrRateLimited) {
		return ForgeUnavailable(repo, err)
	}
	return (&errUnavailable{cause: err, told: "the service of the config did not answer: try again"}).toRequest()
}

// toRequest is the error as a request is told it.
func (e *errUnavailable) toRequest() *ErrUnavailable {
	told := &ErrUnavailable{Msg: cmp.Or(e.told, e.Error()), RetryAfter: askAgainAfter, Err: e}
	if away, ok := errors.AsType[*forgeAway](e.cause); ok {
		told.Msg = away.toRequest()
	}
	if limited, ok := errors.AsType[*forge_types.RateLimitError](e.cause); ok && !limited.Reset.IsZero() {
		told.RetryAfter = min(max(time.Until(limited.Reset).Round(time.Second), askAgainAfter), maxAskAgainAfter)
	}
	return told
}

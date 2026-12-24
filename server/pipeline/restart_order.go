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
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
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
	// bySteps has the workflows go on from the steps that failed, as the wishes
	// say; else they run from the start.
	bySteps bool
	wishes  StepWishes

	// variables are those the restart runs with, files its config: see prepare.
	variables map[string]string
	files     []*forge_types.FileMeta
}

// restartForge is the forge to restart the pipeline with.
func restartForge(repo *model.Repo, asked *model.Pipeline) (forge.Forge, error) {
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
	for _, name := range o.wishes.Credit {
		if slices.Contains(o.wishes.Run, name) {
			return nil, &ErrBadRequest{Msg: fmt.Sprintf("credit: %s is to run as well", name)}
		}
	}
	if o.source != nil {
		if err := o.source.refusal(o.asked); err != nil {
			return nil, err
		}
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
	// the forge fetcher reuses them as they are; a config extension may replace them
	configService := server.Config.Services.Manager.ConfigServiceFromRepo(o.repo)
	if o.files, err = configService.Fetch(ctx, o.forge, o.user, o.repo, from, configs, true); err != nil {
		return nil, &ErrBadRequest{Msg: fmt.Sprintf("On fetching external pipeline config: %s", err)}
	}

	// a restart runs with the variables of the pipeline asked for, whatever
	// pipeline it is made out of
	o.variables = withRestartVariables(o.asked.AdditionalVariables, o.envs)
	made := createNewOutOfOld(from)
	made.Parent = from.Number
	made.RerunCount++
	made.PartialRestart = o.source != nil
	made.ReusedWorkflows = nil
	made.Version = version.String()
	made.AdditionalVariables = o.variables
	return made, nil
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
	// workflows tell what becomes of each step of the items; nil unless bySteps.
	workflows []*PlannedWorkflow
}

// plan parses the config of a restart of failed workflows and plans it, and
// records the reused workflows on the pipeline, which is the one to make.
//
// The config is parsed twice: once to plan, and again with the reused
// workflows known to the pipeline, so it sees CI_PIPELINE_REUSED_WORKFLOWS.
// The second parse decides what runs. If by it a workflow that was to go on from a
// step cannot, that runs from the start, and it is parsed once more. Like
// parsePipeline, it returns the diagnostics of the config as parseErr; planErr is
// a config the restart can't be planned for.
func (o *restartOrder) plan(ctx context.Context, pipeline *model.Pipeline) (_ *restartItems, parseErr, planErr error) {
	old := o.source.workflows
	parse := func(opts ...func(*builder.PipelineBuilder)) ([]*builder.Item, error) {
		return parsePipeline(ctx, o.forge, o.store, pipeline, o.user, o.repo, o.files, o.envs, opts...)
	}
	items, parseErr := parse()
	if pipeline_errors.HasBlockingErrors(parseErr) {
		return nil, parseErr, nil
	}
	first, err := planRestart(old, items)
	if err != nil {
		return nil, parseErr, err
	}
	pipeline.ReusedWorkflows = first.reused

	var steps *stepsPlanner
	var opts []func(*builder.PipelineBuilder)
	if o.bySteps {
		steps = newStepsPlanner(o)
		if _, err := steps.settle(first.filter(items)); err != nil {
			return nil, parseErr, err
		}
		opts = append(opts, func(b *builder.PipelineBuilder) { b.GoesOn = steps.goesOn })
	}
	var plan *restartPlan
	for settled := false; !settled; {
		items, parseErr = parse(opts...)
		if pipeline_errors.HasBlockingErrors(parseErr) {
			return nil, parseErr, nil
		}
		if plan, err = planRestart(old, items); err != nil {
			return nil, parseErr, err
		}
		settled = true
		if steps != nil {
			if settled, err = steps.settle(plan.filter(items)); err != nil {
				return nil, parseErr, err
			}
		}
	}
	if !slices.EqualFunc(plan.reused, first.reused, sameReusedWorkflow) {
		// only if the workflows of the config depend on the variable itself
		log.Warn().Str("repo", o.repo.FullName).Int64("pipeline", pipeline.Number).
			Msg("the workflows of the config depend on CI_PIPELINE_REUSED_WORKFLOWS, which may not match the workflows that run")
	}
	pipeline.ReusedWorkflows = plan.reused
	if w := plan.awaitingWarning(); w != nil {
		pipeline.Errors = append(pipeline.Errors, w)
	}
	planned := &restartItems{items: plan.filter(items), depStatus: plan.depStatus}
	if steps != nil {
		for _, item := range planned.items {
			planned.workflows = append(planned.workflows, steps.told(item))
		}
		if err := steps.noteGone(planned.items, planned.workflows, plan.reused); err != nil {
			return nil, parseErr, err
		}
		if err := o.wishes.check(planned.workflows); err != nil {
			return nil, parseErr, err
		}
	}
	return planned, parseErr, nil
}

// try plans the restart of failed workflows for a pipeline that is not stored, a
// copy of the one to make, and refuses one that has nothing to run or whose config
// cannot, with an *ErrConflict: so none is stored for it.
func (o *restartOrder) try(ctx context.Context, made *model.Pipeline) (*model.Pipeline, *restartItems, error) {
	if len(o.files) == 0 {
		return nil, nil, &ErrConflict{Msg: "pipeline definition not found"}
	}
	draft := *made
	draft.Number = o.from().Number // what it runs is told by the pipelines before it
	planned, parseErr, err := o.plan(ctx, &draft)
	if out, ok := errors.AsType[*errUnavailable](parseErr); ok {
		return nil, nil, out
	}
	if pipeline_errors.HasBlockingErrors(parseErr) {
		var wrong []string
		for _, e := range pipeline_errors.GetPipelineErrors(parseErr) {
			if !e.IsWarning {
				wrong = append(wrong, e.Message)
			}
		}
		return nil, nil, &ErrConflict{Msg: "the config of the pipeline does not run now: " + strings.Join(wrong, "; ")}
	}
	if storeErr := (*errReadRuns)(nil); errors.As(err, &storeErr) || errors.Is(err, &ErrBadRequest{}) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, &ErrConflict{Msg: err.Error()}
	}
	if len(planned.items) == 0 {
		return nil, nil, &ErrConflict{Msg: errNothingToRun.Error()}
	}
	return &draft, planned, nil
}

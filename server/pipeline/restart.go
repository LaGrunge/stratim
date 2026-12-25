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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Restart a pipeline by creating a new one out of the old and start it. One made
// out of a pipeline that nobody approved waits for the approval in its turn. One
// that is stored and cannot start, as its config has a mistake, is given ended, with
// what is wrong: it is made all the same. ErrFiltered tells that no workflow of its
// config would run: none is made.
func Restart(ctx context.Context, store store.Store, lastPipeline *model.Pipeline, user *model.User, repo *model.Repo, envs map[string]string) (*model.Pipeline, error) {
	forge, err := restartForge(repo, lastPipeline)
	if err != nil {
		return nil, err
	}
	order := &restartOrder{forge: forge, store: store, user: user, repo: repo, asked: lastPipeline, envs: envs}
	newPipeline, err := order.prepare(ctx)
	if err != nil {
		return nil, err
	}
	if err := store.CreatePipeline(newPipeline); err != nil {
		msg := fmt.Sprintf("failure to save pipeline for %s", repo.FullName)
		log.Error().Err(err).Msg(msg)
		return nil, errors.New(msg)
	}
	defer hold(newPipeline.ID)()
	made := &madeRestart{restartOrder: order, pipeline: newPipeline}

	// Guard on the newly fetched config: a pipeline that errored before
	// persisting any config has no old rows but can still fetch a valid definition.
	if len(order.files) == 0 {
		newPipeline, uErr := UpdateToStatusError(ctx, store, *newPipeline, errors.New("pipeline definition not found"))
		if uErr != nil {
			log.Debug().Err(uErr).Msg("failure to update pipeline status")
		} else {
			updatePipelineStatus(newPipeline)
		}
		return newPipeline, nil
	}
	configs, err := order.keepConfigs()
	if err == nil {
		err = linkPipelineConfigs(store, configs, newPipeline.ID)
	}
	if err != nil {
		return made.fail(ctx, err, "failure to persist pipeline config for "+repo.FullName)
	}
	newPipeline, items, parseErr, err := createPipelineItems(ctx, forge, store, newPipeline, user, repo, order.is, order.files, envs)
	made.pipeline = newPipeline
	if handleParseErrors(newPipeline, parseErr) {
		return made.fail(ctx, parseErr, "failure to parse pipeline config for "+repo.FullName)
	}
	if err != nil {
		return made.fail(ctx, err, "failure to createPipelineItems for "+repo.FullName)
	}
	if len(items) == 0 {
		// nothing would ever end it
		if err := Delete(store, repo, newPipeline); err != nil {
			return made.fail(ctx, err, "failure to delete the empty restart for "+repo.FullName)
		}
		return nil, ErrFiltered
	}
	return made.start(ctx, items, nil)
}

const errRunFromStart = "from the start every step runs: no steps to run go with it"

// FailedRestart is how the failed workflows of a pipeline are restarted. By default
// each goes on from the steps that did not pass.
type FailedRestart struct {
	// Envs are variables given with the request.
	Envs map[string]string
	// Run are steps to run though they passed.
	Run StepWishes
	// FromStart has the workflows run from the start, whatever passed.
	FromStart bool
	// PlanKey is the RestartPlan.Key of the plan to do: an *ErrPlanChanged if that is
	// not what a restart does now. "" does whatever it is.
	PlanKey string
	// Turn is waited for before each build of the config, nil for at once.
	Turn Turn
	// Estimate tells about how many seconds the restart of a plan takes, 0 if that is
	// not known; nil for no estimate.
	Estimate func(*RestartPlan) int64
	// Stored has a plan made of what is stored alone, asking neither the forge nor an
	// extension: an *ErrConflict if it takes these. It is not for a restart.
	Stored bool
}

// RestartFailed creates a new pipeline out of the old one that only runs the
// workflows which failed, plus every workflow depending on them. The workflows
// that are not rerun are left out of the new pipeline, and dependencies on
// them count as finished with the state they had in the old pipeline.
//
// Of a workflow that failed only the steps run that have to, see continuation.Plan:
// the others are credited, the logs and files they left are those of the run that
// made them, and what the steps that run need of these is kept until they had time
// to start.
//
// The old pipeline may still run: its workflows not ended run on there, are
// taken over, and the new pipeline ends once they ended too (WorkflowEnd).
//
// If its failed workflows were restarted before, the new pipeline is made out
// of that restart (findRestartSource): it runs what failed since, and takes over
// what was restarted, never run twice.
//
// Of a pipeline that nobody approved nothing ran: all of it is restarted, and waits for
// the approval.
//
// One that cannot run is refused, and no pipeline is made.
func RestartFailed(ctx context.Context, store store.Store, lastPipeline *model.Pipeline, user *model.User, repo *model.Repo, how FailedRestart) (*model.Pipeline, error) {
	if how.FromStart && len(how.Run) > 0 {
		return nil, &ErrBadRequest{Msg: errRunFromStart}
	}
	if NeverApproved(lastPipeline) {
		if how.PlanKey != "" {
			return nil, errNeverApproved(lastPipeline)
		}
		return Restart(ctx, store, lastPipeline, user, repo, how.Envs)
	}
	forge, err := restartForge(repo, lastPipeline)
	if err != nil {
		return nil, err
	}
	source, release, err := claimRestartSource(store, repo, lastPipeline)
	if err != nil {
		if !errors.Is(err, &ErrConflict{}) {
			log.Error().Err(err).Msgf("cannot restart the failed workflows of %s#%d", repo.FullName, lastPipeline.Number)
		}
		return nil, err
	}
	defer release()
	order := &restartOrder{
		forge: forge, store: store, user: user, repo: repo, asked: lastPipeline, envs: how.Envs,
		source: source, fromStart: how.FromStart, wishes: how.Run, key: how.PlanKey, turn: how.Turn, estimate: how.Estimate,
	}
	prepared, err := order.prepare(ctx)
	if err != nil {
		return nil, err
	}
	made, err := order.make(ctx, prepared)
	if err != nil {
		return nil, err
	}
	defer hold(made.pipeline.ID)()
	if restarting.start(made.pipeline.ID) {
		// it is not queued yet: no restart is made out of it
		defer restarting.done(made.pipeline.ID)
	}
	if canceled, err := made.replaced(ctx); err != nil || canceled != nil {
		return canceled, err
	}
	planned := order.tried.items
	return made.start(ctx, planned.items, planned.depStatus)
}

const (
	// How often a restart is planned if meanwhile files it needs were deleted.
	restartTries = 3
	// How long the files a restart needs are kept at least: it may wait for an agent.
	restartKeeps = 24 * time.Hour
)

// make plans the restart and stores its pipeline, with its workflows and what it takes
// of the others, at once: so it is what was planned, else it plans again, and one that
// a stop of the server keeps from the queue can be restarted itself.
func (o *restartOrder) make(ctx context.Context, prepared *model.Pipeline) (*madeRestart, error) {
	var err error
	// before it is planned, as its config may tell a pipeline by it: other pipelines
	// made meanwhile get others, and if it is refused none has this one
	if prepared.Number, err = o.store.NextPipelineNumber(o.repo.ID); err != nil {
		log.Error().Err(err).Msgf("cannot number a restart of %s", o.repo.FullName)
		return nil, fmt.Errorf("failure to save pipeline for %s", o.repo.FullName)
	}
	for range restartTries {
		if err := o.try(ctx, prepared); err != nil {
			return nil, err
		}
		pipeline, items := o.tried.draft, o.tried.items
		keeps := restartKeeps
		for _, item := range items.items {
			keeps = max(keeps, time.Duration(workflowTimeout(item.Timeout, model.TimeoutMinutes.In(o.is)))*time.Minute)
		}
		configs, err := o.keepConfigs()
		if err != nil {
			msg := "failure to persist pipeline config for " + o.repo.FullName
			log.Error().Err(err).Msg(msg)
			return nil, errors.New(msg)
		}
		pipeline.Workflows = items.rows(pipeline, o.repo)
		if o.estimate != nil {
			pipeline.EstimateS = o.estimate(o.told())
		}
		claim := &model.RestartClaim{
			Configs: configs,
			// from now on their statuses are the new pipeline's to tell
			Superseded: rerunRows(o.source.workflows, o.source.laterRuns, items.items),
			Outputs:    items.needs, KeepUntil: time.Now().Add(keeps).Unix(),
		}
		err = o.store.CreateRestart(pipeline, claim)
		switch {
		case err == nil:
			setPipelineItemWorkflowIDs(items.items, pipeline.Workflows)
			return &madeRestart{restartOrder: o, pipeline: pipeline, superseded: claim.Superseded}, nil
		case errors.Is(err, types.ErrRestarted):
			return nil, &ErrConflict{Msg: "the failed workflows were restarted in another pipeline at the same time"}
		case errors.Is(err, types.ErrRequestMade):
			return nil, err // who has the key finds what it made
		case !errors.Is(err, types.ErrOutputGone):
			msg := fmt.Sprintf("failure to save pipeline for %s", o.repo.FullName)
			log.Error().Err(err).Msg(msg)
			return nil, errors.New(msg)
		}
	}
	return nil, &ErrConflict{Msg: "files this restart needs were deleted while it was planned: try again", RetryAfter: restartRetry}
}

// restartRetry is when to ask again for a restart others were faster than.
const restartRetry = 2 * time.Second

// madeRestart is a restart whose pipeline is stored.
type madeRestart struct {
	*restartOrder
	pipeline *model.Pipeline
	// superseded are the workflows it restarts, with what they had before.
	superseded map[int64]int64
}

// fail ends the pipeline, which could not be set up, with the cause as its error, and
// gives the workflows it restarts their statuses back. It gives the ended pipeline: it is
// made, and a restart that failed would be asked for again.
func (m *madeRestart) fail(ctx context.Context, cause error, msg string) (*model.Pipeline, error) {
	log.Error().Err(cause).Msg(msg)
	if len(m.superseded) > 0 {
		if err := m.store.WorkflowsSupersedeUndo(m.superseded, m.pipeline.Number); err != nil {
			log.Error().Err(err).Msgf("cannot give the workflows restarted in %s#%d their statuses back", m.repo.FullName, m.pipeline.Number)
		}
	}
	if err := failUnstartedPipeline(ctx, m.store, m.pipeline, m.repo, cause); err != nil {
		return nil, fmt.Errorf("cannot end pipeline %s#%d: %w", m.repo.FullName, m.pipeline.Number, err)
	}
	return m.pipeline, nil
}

// keepConfigs stores the config the restart runs with, as Create does.
func (o *restartOrder) keepConfigs() ([]*model.Config, error) {
	configs := make([]*model.Config, 0, len(o.files))
	for _, file := range o.files {
		config, err := findOrPersistPipelineConfig(o.store, o.asked, file)
		if err != nil {
			return nil, err
		}
		configs = append(configs, config)
	}
	return configs, nil
}

// replaced cancels the restart, and gives it, if a newer pipeline of its line started
// while it was planned: that looked for what to cancel before this one was stored. It
// gives nil if none did, or if that cannot be told.
func (m *madeRestart) replaced(ctx context.Context) (*model.Pipeline, error) {
	by, err := replacedBy(m.store, m.repo, m.is, m.pipeline)
	end, ok := WorkflowEndFromContext(ctx)
	if err == nil && by != nil && !ok {
		err = errNoWorkflowEnd
	}
	if err != nil {
		log.Error().Err(err).Int64("id", m.pipeline.ID).Msg("cannot tell whether a newer pipeline replaces a restart, or cancel it")
	}
	if err != nil || by == nil {
		return nil, nil //nolint:nilnil // it starts
	}
	if err := Cancel(ctx, m.forge, m.store, end, m.repo, m.user, m.pipeline, &model.CancelInfo{SupersededBy: by.Number}); err != nil {
		return nil, err
	}
	return m.store.GetPipeline(m.pipeline.ID)
}

func (m *madeRestart) start(ctx context.Context, items []*builder.Item, depStatus map[string]map[string]model.StatusValue) (*model.Pipeline, error) {
	publishPipeline(ctx, m.pipeline, m.repo)
	if m.pipeline.Status == model.StatusBlocked {
		return m.pipeline, nil
	}
	started, err := startWithDepStatus(ctx, m.forge, m.store, m.pipeline, m.user, m.repo, m.is, items, depStatus)
	if err != nil {
		return m.fail(ctx, err, "failure to start pipeline for "+m.repo.FullName)
	}
	return started, nil
}

// rerunRows are the workflows the items run again, and their later runs, by id
// with the superseded_by each was read with.
func rerunRows(old []ranWorkflow, later map[string][]*model.Workflow, items []*builder.Item) map[int64]int64 {
	keys := make(map[string]struct{}, len(items))
	for _, item := range items {
		keys[workflowKey(item.Workflow.Name, item.Workflow.Environ)] = struct{}{}
	}
	rows := make(map[int64]int64)
	for _, wf := range old {
		if _, ok := keys[wf.key()]; !ok {
			continue
		}
		if wf.ID != 0 && !wf.Gone {
			rows[wf.ID] = wf.SupersededBy
		}
		for _, run := range later[wf.key()] {
			rows[run.ID] = run.SupersededBy
		}
	}
	return rows
}

// failUnstartedPipeline ends a pipeline that could not be set up after it was
// created by a restart, or approved, so no pipeline is left pending that will never run:
// the queue tasks of its workflows are removed (starting it may have queued
// some of them), its unfinished workflows and the pipeline get the error
// status, the steps of those workflows end (canceled if they did not start,
// killed if they did), and the change is published. Only the status columns of the
// pipeline are written, so a pipeline row that can't be written as a whole
// is still ended. It fails if the pipeline's status can't be written.
func failUnstartedPipeline(ctx context.Context, store store.Store, pl *model.Pipeline, repo *model.Repo, cause error) error {
	workflows, err := store.WorkflowList(pl)
	if err != nil {
		log.Error().Err(err).Msgf("cannot list the workflows of pipeline %s#%d to end them", repo.FullName, pl.Number)
	}

	if len(workflows) > 0 {
		ids := make([]string, 0, len(workflows))
		for _, wf := range workflows {
			ids = append(ids, fmt.Sprint(wf.ID))
		}
		// evicts the tasks the queue holds; the ones only stored are deleted below
		if _, err := server.Config.Services.Scheduler.CancelWorkflows(ctx, ids, false); err != nil {
			log.Debug().Err(err).Msgf("evicting the tasks of pipeline %s#%d", repo.FullName, pl.Number)
		}
		for _, id := range ids {
			if err := store.TaskDelete(id); err != nil && !errors.Is(err, types.ErrRecordNotExist) {
				log.Error().Err(err).Msgf("cannot delete the task of workflow %s of pipeline %s#%d", id, repo.FullName, pl.Number)
			}
		}
	}

	now := time.Now().Unix()
	for _, wf := range workflows {
		if wf.State != model.StatusPending && wf.State != model.StatusRunning && wf.State != model.StatusCreated {
			continue
		}
		wf.State = model.StatusError
		wf.Error = cause.Error()
		wf.Finished = now
		if err := store.WorkflowUpdate(wf); err != nil {
			log.Error().Err(err).Msgf("cannot end workflow %d of pipeline %s#%d", wf.ID, repo.FullName, pl.Number)
		}
		endUnfinishedSteps(store, wf, now)
	}

	endsWithError(ctx, pl.ID)
	pl.Status = model.StatusError
	pl.Errors = pipeline_errors.GetPipelineErrors(cause)
	if pl.Started == 0 {
		pl.Started = now
	}
	pl.Finished = now
	if err := store.UpdatePipelineStatus(pl); err != nil {
		return err
	}

	if pl.Workflows, err = store.WorkflowGetTree(pl); err != nil {
		pl.Workflows = nil
	}
	publishPipeline(ctx, pl, repo)
	return nil
}

// endUnfinishedSteps ends the steps of a workflow that was ended before they
// finished: a step that did not start is canceled, one that did is killed.
func endUnfinishedSteps(store store.Store, wf *model.Workflow, now int64) {
	steps, err := store.StepListFromWorkflowFind(wf)
	if err != nil {
		log.Error().Err(err).Msgf("cannot list the steps of workflow %d to end them", wf.ID)
		return
	}
	for _, step := range steps {
		switch step.State {
		case model.StatusPending, model.StatusCreated:
			step.State = model.StatusCanceled
		case model.StatusRunning:
			step.State = model.StatusKilled
			step.Finished = now
		default:
			continue
		}
		if err := store.StepUpdate(step); err != nil {
			log.Error().Err(err).Msgf("cannot end step %d of workflow %d", step.ID, wf.ID)
		}
	}
}

func linkPipelineConfigs(store store.Store, configs []*model.Config, pipelineID int64) error {
	linked := make(map[int64]bool, len(configs))
	for _, conf := range configs {
		if linked[conf.ID] { // of two files whose names are the same once cut, see configName
			continue
		}
		linked[conf.ID] = true
		pipelineConfig := &model.PipelineConfig{
			ConfigID:   conf.ID,
			PipelineID: pipelineID,
		}
		err := store.PipelineConfigCreate(pipelineConfig)
		if err != nil {
			return err
		}
	}
	return nil
}

func createNewOutOfOld(old *model.Pipeline) *model.Pipeline {
	newPipeline := *old
	newPipeline.ID = 0
	newPipeline.Number = 0
	newPipeline.Status = model.StatusPending
	newPipeline.Started = 0
	newPipeline.Finished = 0
	newPipeline.Errors = nil
	newPipeline.Reviewer = ""
	newPipeline.Reviewed = 0
	newPipeline.Approval = nil
	if NeverApproved(old) {
		newPipeline.Status = model.StatusBlocked
		newPipeline.Approval = old.Approval
	}
	// a fresh run: the cancel of the old one is not its (the cancel of
	// previous pipelines skips a pipeline canceled already), nor are its
	// workflows
	newPipeline.CancelInfo, newPipeline.CanceledByToken = nil, ""
	newPipeline.Workflows = nil
	return &newPipeline
}

// withRestartVariables returns the variables of a pipeline restarted, or
// deployed, with envs: the old ones, and those envs gives a value, which
// parameters and jsonnet read as the run's. They are stored, so that a
// later restart builds the same workflows. The keys of the request itself
// are not variables: the deployment task is the pipeline's own field, and
// a token authenticates the request.
func withRestartVariables(old, envs map[string]string) map[string]string {
	vars := maps.Clone(old)
	for name, value := range envs {
		if value == "" || slices.Contains(requestKeys, name) {
			continue
		}
		if vars == nil {
			vars = make(map[string]string, len(envs))
		}
		vars[name] = value
	}
	return vars
}

// requestKeys are query keys of a restart request that are not variables.
var requestKeys = []string{"deploy_task", "access_token", "fork", "event", "deploy_to"}

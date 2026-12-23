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
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// Restart a pipeline by creating a new one out of the old and start it.
func Restart(ctx context.Context, store store.Store, lastPipeline *model.Pipeline, user *model.User, repo *model.Repo, envs map[string]string) (*model.Pipeline, error) {
	return restart(ctx, store, lastPipeline, user, repo, envs, false)
}

// RestartFailed creates a new pipeline out of the old one that only runs the
// workflows which failed, plus every workflow depending on them. The workflows
// that are not rerun are left out of the new pipeline, and dependencies on
// them count as finished with the state they had in the old pipeline.
//
// The old pipeline may still run: its workflows not ended run on there, are
// taken over, and the new pipeline ends once they ended too (WorkflowEnd).
func RestartFailed(ctx context.Context, store store.Store, lastPipeline *model.Pipeline, user *model.User, repo *model.Repo, envs map[string]string) (*model.Pipeline, error) {
	return restart(ctx, store, lastPipeline, user, repo, envs, true)
}

func restart(ctx context.Context, store store.Store, lastPipeline *model.Pipeline, user *model.User, repo *model.Repo, envs map[string]string, failedOnly bool) (*model.Pipeline, error) {
	forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		msg := fmt.Sprintf("failure to load forge for repo '%s'", repo.FullName)
		log.Error().Err(err).Str("repo", repo.FullName).Msg(msg)
		return nil, errors.New(msg)
	}

	if lastPipeline.Status == model.StatusBlocked {
		return nil, &ErrBadRequest{Msg: "cannot restart a pipeline with status blocked"}
	}

	var oldWorkflows []ranWorkflow
	var laterRuns map[string][]*model.Workflow
	if failedOnly {
		if !restarting.start(lastPipeline.ID) {
			return nil, &ErrConflict{Msg: "the failed workflows of this pipeline are being restarted already"}
		}
		defer restarting.done(lastPipeline.ID)
		oldWorkflows, err = effectiveWorkflows(store, lastPipeline)
		if err != nil {
			msg := fmt.Sprintf("failure to get workflows of pipeline %s#%d", repo.FullName, lastPipeline.Number)
			log.Error().Err(err).Msg(msg)
			return nil, errors.New(msg)
		}
		states := make([]model.StatusValue, 0, len(oldWorkflows))
		for _, wf := range oldWorkflows {
			if wf.PipelineNumber != lastPipeline.Number && !wf.reused().Restartable(lastPipeline.Status) {
				continue
			}
			states = append(states, wf.outcome())
		}
		if !model.CanRestartFailed(lastPipeline.Status, states) {
			return nil, &ErrBadRequest{Msg: "pipeline has no failed workflows to restart, or was canceled and still stops"}
		}
		if lastPipeline.Status == model.StatusRunning && lastPipeline.Event == model.EventDeploy {
			// the forge shows the state of the deployment, one for all workflows
			return nil, &ErrConflict{Msg: "a deployment can be restarted once it ended"}
		}
		var by int64
		by, laterRuns, err = restartedBy(store, repo, oldWorkflows)
		if err != nil {
			return nil, err
		}
		if by != 0 {
			return nil, &ErrConflict{Msg: fmt.Sprintf("failed workflows of this pipeline were restarted in pipeline #%d, which has not ended: restart the failed workflows of that one, or cancel it first", by)}
		}
	}

	// The forge fetcher reuses this as-is; a config extension may replace it.
	oldConfigs, err := store.ConfigsForPipeline(lastPipeline.ID)
	if err != nil {
		log.Error().Err(err).Msgf("failure to get pipeline config for %s", repo.FullName)
		return nil, &ErrNotFound{Msg: fmt.Sprintf("failure to get pipeline config for %s. %s", repo.FullName, err)}
	}

	var pipelineFiles []*forge_types.FileMeta
	for _, y := range oldConfigs {
		pipelineFiles = append(pipelineFiles, &forge_types.FileMeta{Data: y.Data, Name: y.Name})
	}

	if err := LoadOpenPushes(store, lastPipeline); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot restart a pipeline")
		return nil, err
	}

	// If the config service is active we should refetch the config in case something changed
	configService := server.Config.Services.Manager.ConfigServiceFromRepo(repo)
	pipelineFiles, err = configService.Fetch(ctx, forge, user, repo, lastPipeline, pipelineFiles, true)
	if err != nil {
		return nil, &ErrBadRequest{
			Msg: fmt.Sprintf("On fetching external pipeline config: %s", err),
		}
	}

	newPipeline := createNewOutOfOld(lastPipeline)
	newPipeline.Parent = lastPipeline.Number
	newPipeline.PathScope = restartedScope(lastPipeline)
	newPipeline.RerunCount++
	newPipeline.PartialRestart = failedOnly
	newPipeline.ReusedWorkflows = nil
	newPipeline.Version = version.String()
	newPipeline.AdditionalVariables = withRestartVariables(lastPipeline.AdditionalVariables, envs)

	err = store.CreatePipeline(newPipeline)
	if err != nil {
		msg := fmt.Sprintf("failure to save pipeline for %s", repo.FullName)
		log.Error().Err(err).Msg(msg)
		return nil, errors.New(msg)
	}

	// fail ends the new pipeline with the cause as its error; set up fails
	// with msg unless msg is empty, then the ended pipeline is returned.
	fail := func(cause error, msg string) (*model.Pipeline, error) {
		if fErr := failRestartedPipeline(ctx, store, newPipeline, repo, cause); fErr != nil {
			return nil, fmt.Errorf("cannot end pipeline %s#%d: %w", repo.FullName, newPipeline.Number, fErr)
		}
		if msg != "" {
			log.Error().Err(cause).Msg(msg)
			return nil, errors.New(msg)
		}
		return newPipeline, nil
	}

	// Guard on the newly fetched config: a pipeline that errored before
	// persisting any config has no old rows but can still fetch a valid definition.
	if len(pipelineFiles) == 0 {
		newPipeline, uErr := UpdateToStatusError(ctx, store, *newPipeline, errors.New("pipeline definition not found"))
		if uErr != nil {
			log.Debug().Err(uErr).Msg("failure to update pipeline status")
		} else {
			updatePipelineStatus(newPipeline)
		}
		return newPipeline, nil
	}
	// Persist and link the new config, as Create does.
	configs := make([]*model.Config, 0, len(pipelineFiles))
	for _, pipelineFile := range pipelineFiles {
		config, cErr := findOrPersistPipelineConfig(store, newPipeline, pipelineFile)
		if cErr != nil {
			return fail(cErr, fmt.Sprintf("failure to find or persist pipeline config for %s", repo.FullName))
		}
		configs = append(configs, config)
	}
	if err := linkPipelineConfigs(store, configs, newPipeline.ID); err != nil {
		return fail(err, fmt.Sprintf("failure to persist pipeline config for %s.", repo.FullName))
	}

	createItems := func() (*model.Pipeline, []*builder.Item, map[string]map[string]model.StatusValue, error, error) {
		pl, items, parseErr, err := createPipelineItems(ctx, forge, store, newPipeline, user, repo, pipelineFiles, envs, false)
		return pl, items, nil, parseErr, err
	}
	if failedOnly {
		createItems = func() (*model.Pipeline, []*builder.Item, map[string]map[string]model.StatusValue, error, error) {
			return createPartialRestartItems(ctx, forge, store, newPipeline, user, repo, pipelineFiles, envs, oldWorkflows)
		}
	}
	newPipeline, pipelineItems, depStatus, parseErr, err := createItems()
	if handleParseErrors(newPipeline, parseErr) {
		_, fErr := fail(parseErr, "")
		if fErr != nil {
			log.Error().Err(fErr).Msgf("error setting error status of pipeline for %s#%d", repo.FullName, newPipeline.Number)
		}
		msg := fmt.Sprintf("failure to parse pipeline config for %s", repo.FullName)
		log.Error().Err(parseErr).Msg(msg)
		return nil, errors.New(msg)
	}
	if cannot := (*errCannotRestart)(nil); errors.As(err, &cannot) {
		return fail(cannot.cause, "")
	}
	if err != nil {
		return fail(err, fmt.Sprintf("failure to createPipelineItems for %s", repo.FullName))
	}

	var superseded map[int64]int64
	if failedOnly {
		// from now on their statuses are the new pipeline's to tell
		superseded = rerunRows(oldWorkflows, laterRuns, pipelineItems)
		won, err := store.WorkflowsSupersede(superseded, newPipeline.Number)
		if err != nil {
			return fail(err, fmt.Sprintf("failure to mark the restarted workflows of %s#%d", repo.FullName, lastPipeline.Number))
		}
		if !won {
			conflict := &ErrConflict{Msg: "the failed workflows were restarted in another pipeline at the same time"}
			if _, err := fail(conflict, ""); err != nil {
				return nil, err
			}
			return nil, conflict
		}
	}

	publishPipeline(ctx, newPipeline, repo)

	startedPipeline, err := startWithDepStatus(ctx, forge, store, newPipeline, user, repo, pipelineItems, depStatus)
	if err != nil {
		if sErr := store.WorkflowsSupersedeUndo(superseded, newPipeline.Number); sErr != nil {
			log.Error().Err(sErr).Msgf("cannot give the workflows of %s#%d their statuses back", repo.FullName, lastPipeline.Number)
		}
		return fail(err, fmt.Sprintf("failure to start pipeline for %s", repo.FullName))
	}

	return startedPipeline, nil
}

// inProgress are the pipelines whose failed workflows are being restarted: of
// two restarts at once, the second is refused, not made twice.
type inProgress struct {
	mu  sync.Mutex
	ids map[int64]struct{}
}

var restarting = inProgress{ids: make(map[int64]struct{})}

func (p *inProgress) start(id int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.ids[id]; ok {
		return false
	}
	p.ids[id] = struct{}{}
	return true
}

func (p *inProgress) done(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.ids, id)
}

// restartedBy is the number of a pipeline, not ended, that restarted one of
// the workflows, or restarted it from a restart of it; 0 if there is none.
// Later are the runs of each workflow, by key, in the restarts that ended.
func restartedBy(_store store.Store, repo *model.Repo, workflows []ranWorkflow) (by int64, later map[string][]*model.Workflow, _ error) {
	type restart struct {
		ended     bool
		workflows []*model.Workflow
	}
	restarts := make(map[int64]*restart)
	load := func(number int64) (*restart, error) {
		if r, ok := restarts[number]; ok {
			return r, nil
		}
		r := &restart{ended: true}
		p, err := _store.GetPipelineNumber(repo, number)
		if err == nil {
			r.ended = p.Status.IsDone()
			r.workflows, err = _store.WorkflowList(p)
		}
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			return nil, err
		}
		restarts[number] = r
		return r, nil
	}

	later = make(map[string][]*model.Workflow)
	for _, wf := range workflows {
		// each restart is newer than the one before: the chain ends
		for number, last := wf.SupersededBy, int64(0); number > last; {
			r, err := load(number)
			if err != nil {
				return 0, nil, err
			}
			if !r.ended {
				return number, nil, nil
			}
			last, number = number, 0
			for _, run := range r.workflows {
				if workflowKey(run.Name, run.Environ) == wf.key() {
					later[wf.key()] = append(later[wf.key()], run)
					number = run.SupersededBy
				}
			}
		}
	}
	return 0, later, nil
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

// failRestartedPipeline ends a restarted pipeline that could not be set up
// after it was created, so no pipeline is left pending that will never run:
// the queue tasks of its workflows are removed (starting it may have queued
// some of them), its unfinished workflows and the pipeline get the error
// status, the steps of those workflows end (canceled if they did not start,
// killed if they did), and the change is published. Only the status columns of the
// pipeline are written, so a pipeline row that can't be written as a whole
// is still ended. It fails if the pipeline's status can't be written.
func failRestartedPipeline(ctx context.Context, store store.Store, pl *model.Pipeline, repo *model.Repo, cause error) error {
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
	for _, conf := range configs {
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
	// a fresh run: the cancel of the old one is not its (the cancel of
	// previous pipelines skips a pipeline canceled already), nor are its
	// workflows
	newPipeline.CancelInfo = nil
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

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
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// WorkflowEndMetrics counts what a workflow's end ends.
type WorkflowEndMetrics interface {
	// PipelineEnded counts a pipeline ended now, by its last workflow.
	PipelineEnded(repo *model.Repo, pipeline *model.Pipeline)
	// WorkflowEnded counts a workflow ended.
	WorkflowEnded(repo *model.Repo, pipeline *model.Pipeline, workflow *model.Workflow)
}

// PipelineJobs queues the background jobs about a pipeline that ended whole,
// its end written and none of its own workflows running any more, and those
// about a workflow that ended. Each may be told more than once.
type PipelineJobs interface {
	Ended(pipelineID int64) error
	WorkflowEnded(pipelineID, workflowID int64) error
}

// StepJobs queues the background jobs of a step that ran and that the server ends,
// before its end is written.
type StepJobs interface {
	Ended(step *model.Step) error
}

// WorkflowEnd is what follows the end of a workflow, once written, whoever
// ended it (its agent's Done, its settle, a cancel, the sweep): the end of
// its pipeline when it was the last one running, unless that ended already
// (a cancel kills a pipeline at once), the forge's status, its steps' log
// streams closed, the pipeline's subscribers told and the metrics.
type WorkflowEnd struct {
	Store     store.Store
	Publisher interface {
		PublishPipelineEvent(c context.Context, repo *model.Repo, pipeline *model.Pipeline) error
	}
	// Logs, Statuses, Metrics, Jobs and StepJobs are left out when nil.
	Logs     logging.Log
	Statuses WorkflowStatuses
	Metrics  WorkflowEndMetrics
	Jobs     PipelineJobs
	StepJobs StepJobs
}

// endedWhole has the jobs of a pipeline that ended whole queued, or that ends
// now: before its end is written, as the contract of the jobs asks. An error
// is logged: the jobs look for the pipelines they missed themselves.
func (e WorkflowEnd) endedWhole(logger zerolog.Logger, pipelineID int64) {
	if e.Jobs == nil {
		return
	}
	if err := e.Jobs.Ended(pipelineID); err != nil {
		logger.Error().Err(err).Msg("cannot queue the jobs of a pipeline that ended")
	}
}

// endsWithError has the jobs of a pipeline queued that ends now with an error
// of its own, not by the end of a workflow. Without a WorkflowEnd in ctx it is
// left to what looks for the pipelines missed.
func endsWithError(ctx context.Context, pipelineID int64) {
	if end, ok := WorkflowEndFromContext(ctx); ok {
		end.endedWhole(log.Logger, pipelineID)
	}
}

// WorkflowStatuses reports statuses to the forge.
type WorkflowStatuses interface {
	// Pipeline marks every workflow of the pipeline.
	Pipeline(pipelineID int64)
	// Workflow marks one workflow of the pipeline.
	Workflow(pipelineID, workflowID int64)
}

// MarkStatuses has the status of the workflow sent to its forge; of every
// workflow of the pipeline for a deployment, whose status they show.
// Nothing without Statuses.
func (e WorkflowEnd) MarkStatuses(event model.WebhookEvent, pipelineID, workflowID int64) {
	switch {
	case e.Statuses == nil:
	case event == model.EventDeploy:
		e.Statuses.Pipeline(pipelineID)
	default:
		e.Statuses.Workflow(pipelineID, workflowID)
	}
}

// WorkflowEndKey is the key of the server's WorkflowEnd in a context, as
// the store's: the API's requests get it by a middleware.
const WorkflowEndKey = "workflow-end"

// InjectWorkflowEnd returns ctx carrying end.
func InjectWorkflowEnd(ctx context.Context, end WorkflowEnd) context.Context {
	return context.WithValue(ctx, WorkflowEndKey, end) //nolint:staticcheck
}

// WorkflowEndFromContext returns the WorkflowEnd ctx carries, if any.
func WorkflowEndFromContext(ctx context.Context) (WorkflowEnd, bool) {
	end, ok := ctx.Value(WorkflowEndKey).(WorkflowEnd)
	return end, ok
}

// errNoWorkflowEnd is a cancel given no WorkflowEnd to end workflows with.
var errNoWorkflowEnd = errors.New("pipeline: no workflow end to cancel with")

// Ended follows the end of workflow, of currentPipeline. It returns the
// error of writing the pipeline's end, if that is what the workflow's end
// made, once it followed the rest: EndPipeline writes it later.
func (e WorkflowEnd) Ended(c context.Context, logger zerolog.Logger, repo *model.Repo, currentPipeline *model.Pipeline, workflow *model.Workflow) error {
	event := currentPipeline.Event
	if e.Jobs != nil {
		if err := e.Jobs.WorkflowEnded(workflow.PipelineID, workflow.ID); err != nil {
			// looked for later, as the pipelines are
			logger.Error().Err(err).Msg("cannot queue the jobs of a workflow that ended")
		}
	}
	var err error
	currentPipeline.Workflows, err = e.Store.WorkflowGetTree(currentPipeline)
	if err != nil {
		return err
	}

	currentPipeline, pipelineEnded, _, finishErr := e.finishPipeline(logger, currentPipeline, workflow.Finished)

	e.MarkStatuses(event, workflow.PipelineID, workflow.ID)

	if e.Logs != nil {
		// make sure writes to pubsub are non blocking (https://github.com/woodpecker-ci/woodpecker/blob/c919f32e0b6432a95e1a6d3d0ad662f591adf73f/server/logging/log.go#L9)
		go func() {
			for _, step := range workflow.Children {
				if step.State == model.StatusSkipped {
					continue
				}
				if err := e.Logs.Close(c, step.ID); err != nil {
					// A step killed before it ran never opened a stream.
					if errors.Is(err, logging.ErrNotFound) {
						logger.Debug().Err(err).Msgf("no log stream to close for step %d", step.ID)
					} else {
						logger.Error().Err(err).Msgf("cannot close log stream for step %d", step.ID)
					}
				}
			}
		}()
	}

	pubErr := e.Publisher.PublishPipelineEvent(c, repo, currentPipeline)
	// the restarts that took the workflow over may only wait for it
	e.endTakers(c, logger, repo, currentPipeline)
	if pubErr != nil {
		return pubErr
	}

	if e.Metrics != nil {
		if pipelineEnded {
			e.Metrics.PipelineEnded(repo, currentPipeline)
		}
		e.Metrics.WorkflowEnded(repo, currentPipeline, workflow)
	}
	return finishErr
}

// finishPipeline writes the end of currentPipeline, its Workflows loaded,
// if none of them runs any more, nor any workflow it took over from another
// pipeline: its status by theirs, finished at the latest of their ends (or
// finished). It returns the pipeline as stored, whether this wrote its end,
// whether it wrote new states of the workflows taken over, and the error of
// writing the end. One without workflows does not end: it is being set up.
//
// The workflows taken over are read from their own rows, whose ends are
// written before this is called for either pipeline: of two ending at once,
// the later reader sees both ended.
func (e WorkflowEnd) finishPipeline(logger zerolog.Logger, currentPipeline *model.Pipeline, finished int64) (_ *model.Pipeline, ended, refreshed bool, _ error) {
	taken, err := refreshReused(e.Store, currentPipeline.ReusedWorkflows)
	if err != nil {
		logger.Error().Err(err).Msg("cannot read the workflows a pipeline took over")
		return currentPipeline, false, false, err
	}
	if taken.changed {
		current := *currentPipeline
		current.ReusedWorkflows = taken.workflows
		currentPipeline = &current
		if refreshed, err = e.Store.PipelineReusedUpdate(currentPipeline); err != nil {
			// read again at the next end
			logger.Error().Err(err).Msg("cannot update the workflows a pipeline took over")
		}
	}
	if len(currentPipeline.Workflows) == 0 || model.IsThereRunningStage(currentPipeline.Workflows) {
		return currentPipeline, false, refreshed, nil
	}
	if !taken.running || currentPipeline.Status.IsDone() {
		// one canceled does not wait for the workflows it took over
		e.endedWhole(logger, currentPipeline.ID)
	}
	if taken.running {
		return currentPipeline, false, refreshed, nil
	}
	finished = max(finished, taken.finished)
	for _, w := range currentPipeline.Workflows {
		finished = max(finished, w.Finished)
	}
	if finished == 0 {
		finished = time.Now().Unix()
	}

	end := *currentPipeline
	end.Status = PipelineStatus(currentPipeline.Workflows)
	for _, r := range currentPipeline.ReusedWorkflows {
		end.Status = MergeStatusValues(end.Status, r.Outcome())
	}
	end.Finished = finished
	// only status and finish, and only if not ended already: a pipeline a
	// cancel killed stays killed
	won, err := e.Store.PipelineFinish(&end)
	if err != nil {
		logger.Error().Err(err).Msg("cannot update the pipeline's final state")
		return currentPipeline, false, refreshed, err
	}
	if won {
		end.EndedAt = time.Now()
		return &end, true, refreshed, nil
	}
	if latest, err := e.Store.GetPipeline(currentPipeline.ID); err == nil {
		latest.Workflows = currentPipeline.Workflows
		return latest, false, refreshed, nil
	}
	return currentPipeline, false, refreshed, nil
}

// EndPipeline writes the end of currentPipeline if none of its workflows
// runs any more and its end was not written, as when writing it failed as
// its last workflow ended, and follows it: its event, its metrics, the
// status of a deployment. The ends of its workflows were followed already.
func (e WorkflowEnd) EndPipeline(c context.Context, logger zerolog.Logger, repo *model.Repo, currentPipeline *model.Pipeline) error {
	var err error
	currentPipeline.Workflows, err = e.Store.WorkflowGetTree(currentPipeline)
	if err != nil {
		return err
	}
	ended, won, refreshed, err := e.finishPipeline(logger, currentPipeline, 0)
	if err != nil {
		return err
	}
	if !won {
		if refreshed {
			return e.Publisher.PublishPipelineEvent(c, repo, ended)
		}
		return nil
	}
	logger.Info().Msg("wrote the end of a pipeline whose workflows all ended")
	if ended.Event == model.EventDeploy {
		e.MarkStatuses(ended.Event, ended.ID, 0)
	}
	if e.Metrics != nil {
		e.Metrics.PipelineEnded(repo, ended)
	}
	return e.Publisher.PublishPipelineEvent(c, repo, ended)
}

// endTakers follows the end of workflows of the pipeline in the restarts that
// took them over: they tell the new states, and the ones that only waited for
// them end. An error is logged: the sweep of pipelines left unended ends them
// then.
func (e WorkflowEnd) endTakers(c context.Context, logger zerolog.Logger, repo *model.Repo, from *model.Pipeline) {
	restarts, err := e.Store.RestartsTakingOver(repo.ID, from.ID)
	if err != nil {
		logger.Error().Err(err).Msg("cannot list the restarts that took over a workflow")
		return
	}
	for _, r := range restarts {
		if !takesOverFrom(r, from.Number) {
			continue
		}
		// not the caller's logger, which names the other pipeline
		logger := log.With().Int64("repo_id", repo.ID).Int64("pipeline_id", r.ID).Int64("taken_over_from", from.ID).Logger()
		p, err := e.Store.GetPipeline(r.ID)
		if err == nil {
			err = e.EndPipeline(c, logger, repo, p)
		}
		if err != nil {
			logger.Error().Err(err).Msg("cannot follow the end of a workflow in the restart that took it over")
		}
	}
}

// KillAndEnd kills a running workflow no agent stops any more (see
// KillWorkflow) and, if it did, follows its end.
func (e WorkflowEnd) KillAndEnd(c context.Context, logger zerolog.Logger, workflow *model.Workflow) error {
	return e.endBy(c, logger, workflow, KillWorkflow)
}

// FailLostAndEnd is KillAndEnd of a workflow that lost its agents too often
// to run again: it fails.
func (e WorkflowEnd) FailLostAndEnd(c context.Context, logger zerolog.Logger, workflow *model.Workflow) error {
	return e.endBy(c, logger, workflow, failLost)
}

func (e WorkflowEnd) endBy(c context.Context, logger zerolog.Logger, workflow *model.Workflow,
	end func(store.Store, StepJobs, *model.Workflow) (bool, error),
) error {
	won, err := end(e.Store, e.StepJobs, workflow)
	if err != nil || !won {
		return err
	}
	return e.follow(c, logger, workflow)
}

// follow is Ended of a workflow whose pipeline is not read yet.
func (e WorkflowEnd) follow(c context.Context, logger zerolog.Logger, workflow *model.Workflow) error {
	pipeline, err := e.Store.GetPipeline(workflow.PipelineID)
	if err != nil {
		return err
	}
	repo, err := e.Store.GetRepo(pipeline.RepoID)
	if err != nil {
		return err
	}
	return e.Ended(c, logger, repo, pipeline, workflow)
}

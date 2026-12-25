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
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// StepEnd is how the workflow of a step left pending or running ended.
type StepEnd int

const (
	// StepEndWorkflowDone is its agent reporting it done by itself: a service
	// still running was stopped by the end, any other step was killed, started
	// or not.
	StepEndWorkflowDone StepEnd = iota
	// StepEndWorkflowStopped is its agent reporting it canceled or timed
	// out: a service still running was stopped by the end, any other step
	// killed, one never started canceled.
	StepEndWorkflowStopped
	// StepEndKilled is the server killing it, no agent stopping it any
	// more: a step running is killed, one never started canceled.
	StepEndKilled
)

// StepEndState is the state a step left pending or running ends with, its
// workflow ending so.
func StepEndState(step *model.Step, end StepEnd) model.StatusValue {
	switch {
	case step.Started != 0 && end != StepEndKilled && step.Daemon():
		return model.StatusSuccess // it is stopped with the others, always
	case step.Started != 0:
		return model.StatusKilled
	case end == StepEndWorkflowDone:
		return model.StatusKilled
	default:
		return model.StatusCanceled
	}
}

// KillWorkflow ends a running workflow no agent stops any more, killed: its
// steps that never started end canceled, the ones running killed. The end
// is written only if the workflow did not end meanwhile (its agent's Done
// may come at the same time): it reports whether it was, and writes its
// steps only then. Of one that runs again since it was read, the attempt it
// is at now is ended.
func KillWorkflow(store store.Store, jobs StepJobs, workflow *model.Workflow) (bool, error) {
	return endWorkflow(store, jobs, workflow, model.StatusKilled, "")
}

// errAgentsLost is the error of a workflow that lost its agents too often.
const errAgentsLost = "the agent was lost %d times"

// failLost ends a workflow that lost its agents too often to run again, as
// KillWorkflow does, but failed, with an error that says so.
func failLost(store store.Store, jobs StepJobs, workflow *model.Workflow) (bool, error) {
	return endWorkflow(store, jobs, workflow, model.StatusFailure, fmt.Sprintf(errAgentsLost, model.MaxAttemptsLost))
}

func endWorkflow(store store.Store, jobs StepJobs, workflow *model.Workflow, state model.StatusValue, reason string) (bool, error) {
	now := time.Now().Unix()
	for {
		ended := *workflow
		ended.State, ended.Error = state, reason
		ended.Finished = now
		won, err := store.WorkflowFinish(&ended)
		if err != nil {
			return false, err
		}
		if won {
			*workflow = ended
			break
		}
		current, err := store.WorkflowLoad(workflow.ID)
		if err != nil {
			return false, err
		}
		if current.State.IsDone() || current.Attempt == workflow.Attempt {
			return false, nil
		}
		// its steps too: those read are of the attempt before
		if current.Children, err = store.StepListFromWorkflowFind(current); err != nil {
			return false, err
		}
		*workflow = *current
	}

	endSteps(store, jobs, workflow, now)
	return true, nil
}

// endUnstarted ends a workflow that never ran, with an error of reason, as
// KillWorkflow does; not one that an agent started, or that ended, since it was read.
func endUnstarted(store store.Store, workflow *model.Workflow, reason string) (bool, error) {
	ended := *workflow
	ended.State, ended.Error, ended.Finished = model.StatusError, reason, time.Now().Unix()
	won, err := store.WorkflowEndUnstarted(&ended)
	if err != nil || !won {
		return false, err
	}
	*workflow = ended
	endSteps(store, nil, workflow, ended.Finished) // none of them ran
	return true, nil
}

// endSteps ends the steps of a workflow killed at now that did not end.
func endSteps(store store.Store, jobs StepJobs, workflow *model.Workflow, now int64) {
	for _, step := range workflow.Children {
		if !step.Running() {
			continue
		}
		step.State = StepEndState(step, StepEndKilled)
		if step.Started != 0 {
			step.Finished = now
			if jobs != nil {
				if err := jobs.Ended(step); err != nil {
					log.Error().Err(err).Int64("step_id", step.ID).Msg("cannot queue the jobs of the end of a step of a killed workflow")
				}
			}
		}
		// only one not ended: a late report of its agent that started it
		// meanwhile is overwritten, one that ended it stays
		if _, err := store.StepFinish(step, model.StatusPending, model.StatusRunning); err != nil {
			log.Error().Err(err).Int64("step_id", step.ID).Msg("cannot end a step of a killed workflow")
		}
	}
}

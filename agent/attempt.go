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

package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
)

// envAttempt tells a step which attempt of its workflow it runs in, so that
// one with an effect outside may look for what an earlier one left.
const envAttempt = "CI_WORKFLOW_ATTEMPT"

// attemptRun is an attempt of a workflow as it runs on this machine, which an
// attempt before may be on still: its agent killed and the containers left, or
// this agent having lost its lease.
type attemptRun struct {
	// id names the run on this machine.
	id string
	// reported are the UUIDs of the steps as the server knows them, by those
	// they have here; nil if they are the same.
	reported map[string]string
	// before are the attempts before, whose leftovers here are removed.
	before []earlierAttempt
}

// earlierAttempt names what an attempt before made on this machine, if it ran
// here.
type earlierAttempt struct {
	id     string
	config *types.Config
}

// cleanUpTimeout is how long the leftovers of the attempts before may take to
// go: the workflow runs beside what is left then.
const cleanUpTimeout = time.Minute

// newAttemptRun prepares the workflow to run beside its attempts before: from
// the second on, the names of the containers, volume and network it makes
// (all made of the UUIDs of its steps and the two names of its config) carry
// the attempt.
func newAttemptRun(workflow *rpc.Workflow) attemptRun {
	config, attempt := workflow.Config, max(workflow.Attempt, 1)
	for _, stage := range config.Stages {
		for _, step := range stage.Steps {
			if step.Environment != nil { // one without is an error of its own
				step.Environment[envAttempt] = strconv.Itoa(attempt)
			}
		}
	}
	if attempt == 1 {
		return attemptRun{id: workflow.ID}
	}

	suffix := attemptSuffix(attempt)
	run := attemptRun{id: workflow.ID + suffix, reported: make(map[string]string)}
	for n := 1; n < attempt; n++ {
		run.before = append(run.before, attemptBefore(workflow, n))
	}
	volume, network := config.Volume, config.Network
	config.Volume, config.Network = withSuffix(volume, suffix), withSuffix(network, suffix)
	for _, stage := range config.Stages {
		for _, step := range stage.Steps {
			here := step.UUID + suffix
			run.reported[here] = step.UUID
			step.UUID = here
			for i, v := range step.Volumes {
				if target, ok := strings.CutPrefix(v, volume+":"); ok && volume != "" {
					step.Volumes[i] = config.Volume + ":" + target
				}
			}
			for i := range step.Networks {
				if step.Networks[i].Name == network {
					step.Networks[i].Name = config.Network
				}
			}
		}
	}
	return run
}

// attemptSuffix is what the names of the attempt end with: those of the first
// have none.
func attemptSuffix(attempt int) string {
	if attempt == 1 {
		return ""
	}
	return fmt.Sprintf("-%d", attempt)
}

// attemptBefore is the attempt n of the workflow, as much of it as its removal
// asks for. The workflow is as it came, not renamed yet.
func attemptBefore(workflow *rpc.Workflow, n int) earlierAttempt {
	suffix := attemptSuffix(n)
	config := *workflow.Config
	config.Volume, config.Network = withSuffix(config.Volume, suffix), withSuffix(config.Network, suffix)
	config.Stages = make([]*types.Stage, 0, len(workflow.Config.Stages))
	for _, stage := range workflow.Config.Stages {
		steps := make([]*types.Step, 0, len(stage.Steps))
		for _, step := range stage.Steps {
			past := *step
			past.UUID += suffix
			steps = append(steps, &past)
		}
		config.Stages = append(config.Stages, &types.Stage{Steps: steps})
	}
	return earlierAttempt{id: workflow.ID + suffix, config: &config}
}

// cleanUp removes what the attempts before left on this machine: containers
// run on when their agent dies, and would work beside this attempt.
func (r attemptRun) cleanUp(ctx context.Context, logger zerolog.Logger, backend types.Backend) {
	if len(r.before) == 0 || len(r.before[0].config.Stages) == 0 {
		return
	}
	// a workflow canceled meanwhile leaves nothing half removed
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanUpTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, before := range r.before {
		wg.Go(func() {
			if err := before.destroy(ctx, backend); err != nil {
				// most have nothing here, which some backends tell as an error
				logger.Info().Err(err).Str("run", before.id).Msg("nothing removed of an earlier attempt")
			}
		})
	}
	wg.Wait()
}

// destroy removes the attempt, its steps first: what a step has of its own goes
// with it, not with the workflow.
func (e earlierAttempt) destroy(ctx context.Context, backend types.Backend) error {
	var steps errgroup.Group
	for _, stage := range e.config.Stages {
		for _, step := range stage.Steps {
			steps.Go(func() error { return backend.DestroyStep(ctx, step, e.id) })
		}
	}
	return errors.Join(steps.Wait(), backend.DestroyWorkflow(ctx, e.config, e.id))
}

// withSuffix is the name with the suffix, none for none.
func withSuffix(name, suffix string) string {
	if name == "" {
		return ""
	}
	return name + suffix
}

// stepUUID is the UUID the server knows the step by.
func (r attemptRun) stepUUID(step *types.Step) string {
	if uuid, ok := r.reported[step.UUID]; ok {
		return uuid
	}
	return step.UUID
}

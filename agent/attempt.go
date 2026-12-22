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
	"fmt"
	"strconv"
	"strings"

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
}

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

	suffix := fmt.Sprintf("-%d", attempt)
	run := attemptRun{id: workflow.ID + suffix, reported: make(map[string]string)}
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

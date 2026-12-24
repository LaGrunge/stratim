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

//go:build test

package scenarios

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestServicesDocker: a service that has to be killed at the end is no failure, one that
// ended before is. It runs where STRATIM_E2E_DOCKER is set, on the daemon of the docker
// command.
func TestServicesDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	env, created := startInputs(t, []*forge_types.FileMeta{{Name: ".woodpecker/stopped.yaml", Data: []byte(`
skip_clone: true
services: [ { name: db, image: busybox, commands: [sleep 600] } ]
steps:
  - { name: worker, image: busybox, commands: [sleep 600], detach: true }
  - { name: build, image: busybox, commands: [echo built] }
`)}, {Name: ".woodpecker/crashed.yaml", Data: []byte(`
skip_clone: true
services: [ { name: crash, image: busybox, commands: [exit 3] } ]
steps: [ { name: wait, image: busybox, commands: [sleep 5] } ]
`)}}, setup.WithBackend(newDockerBackend(t)))
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 2*time.Minute)
	assert.Equal(t, map[string]model.StatusValue{"stopped": model.StatusSuccess, "crashed": model.StatusFailure}, workflowStates(t, env, finished))
	for name, code := range map[string]int{"db": 0, "worker": 0, "crash": 3} {
		assert.Equal(t, code, setup.WaitForStep(t, env.Store, finished, name).ExitCode, name)
	}
}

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
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// slowLogBackend is the backend of docker, with a step whose log takes long to end.
type slowLogBackend struct {
	*dockerBackend
	slow string
}

func (b *slowLogBackend) TailStep(ctx context.Context, step *backend_types.Step, taskUUID string) (io.ReadCloser, error) {
	log, err := b.dockerBackend.TailStep(ctx, step, taskUUID)
	if err != nil || step.Name != b.slow {
		return log, err
	}
	return slowEnd{log}, nil
}

// slowEnd tells the end of what it reads late.
type slowEnd struct{ io.ReadCloser }

func (s slowEnd) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil {
		time.Sleep(10 * time.Second)
	}
	return n, err
}

// TestServicesDocker: a service that has to be killed at the end is no failure, one that
// ended before is, also if its log is still read at the end. It runs where
// STRATIM_E2E_DOCKER is set, on the daemon of the docker command.
func TestServicesDocker(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DOCKER") == "" {
		t.Skip("STRATIM_E2E_DOCKER is not set")
	}
	backend, ok := newDockerBackend(t).(*dockerBackend)
	require.True(t, ok)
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
`)}, {Name: ".woodpecker/late.yaml", Data: []byte(`
skip_clone: true
services: [ { name: late, image: busybox, commands: [setsid sleep 600 & exit 4] } ]
steps: [ { name: loses it, image: busybox, commands: [sleep 2] } ]
`)}}, setup.WithBackend(&slowLogBackend{dockerBackend: backend, slow: "late"}))
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, 2*time.Minute)
	assert.Equal(t, map[string]model.StatusValue{"stopped": model.StatusSuccess, "crashed": model.StatusFailure, "late": model.StatusFailure}, workflowStates(t, env, finished))
	for name, code := range map[string]int{"db": 0, "worker": 0, "crash": 3, "late": 4} {
		assert.Equal(t, code, setup.WaitForStep(t, env.Store, finished, name).ExitCode, name)
	}
}

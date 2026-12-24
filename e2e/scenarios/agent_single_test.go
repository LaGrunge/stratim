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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

// TestSingleWorkflowAgent: the server ends the poll of an agent for a single workflow, as
// it does once the agent is able to do more. The agent polls again, runs its workflow and
// ends after that one.
func TestSingleWorkflowAgent(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(`
skip_clone: true
steps: [ { name: build, image: dummy, commands: [echo built] } ]
`)}})
	agent := setup.StartAgent(t, env.GRPCAddr, setup.WithSingleWorkflow())
	setup.WaitForAgentRegistered(t, env.Store, agent)
	for range 2 {
		setup.WaitForWorkersReady(t, env.Queue, 1)
		env.Queue.KickAgentWorkers(agent.AgentID)
	}
	setup.WaitForWorkersReady(t, env.Queue, 1)
	select {
	case <-agent.Ended():
		t.Fatal("it ended without having run a workflow")
	default:
	}

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, setup.WaitForPipeline(t, env.Store, created.ID).Status)
	select {
	case <-agent.Ended():
	case <-time.After(10 * time.Second):
		t.Fatal("it polls on after its workflow")
	}
}

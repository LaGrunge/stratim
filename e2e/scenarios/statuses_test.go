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
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

var statusWorkflows = []*forge_types.FileMeta{
	{Name: ".woodpecker/a.yaml", Data: []byte("skip_clone: true\nsteps:\n  - name: a\n    image: dummy\n    commands: [echo a]\n")},
	{Name: ".woodpecker/b.yaml", Data: []byte("skip_clone: true\nsteps:\n  - name: b\n    image: dummy\n    commands: [echo b]\n")},
}

// TestStatusesReachTheForge: the forge ends up with the final status of
// every workflow.
func TestStatusesReachTheForge(t *testing.T) {
	env := setup.StartServer(t.Context(), t, statusWorkflows)
	runAndCheckStatuses(t, env)
}

// TestStatusesOutlastAForgeOutage: statuses that fail while the forge is
// down are sent again, and the final one still lands last.
func TestStatusesOutlastAForgeOutage(t *testing.T) {
	env := setup.StartServer(t.Context(), t, statusWorkflows)
	env.Statuses.FailNext(5)
	runAndCheckStatuses(t, env)
	assert.Zero(t, env.Statuses.FailuresLeft(), "the forge was never down")
}

// TestStatusesOutlastARestart: statuses not through when the server stops
// are sent by the server started again, and only those.
func TestStatusesOutlastARestart(t *testing.T) {
	env := setup.StartServer(t.Context(), t, statusWorkflows)
	env.Statuses.FailNext(1 << 30) // the forge is down for the whole pipeline
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	workflows, err := env.Store.WorkflowGetTree(finished)
	require.NoError(t, err)
	require.Len(t, workflows, len(statusWorkflows))

	env.StopStatuses() // the server stops while the forge is down
	for _, w := range workflows {
		require.Empty(t, env.Statuses.Taken(w.ID), "workflow %s", w.Name)
	}
	env.Statuses.FailNext(0) // the forge is back
	env.StartStatuses(t.Context())

	for _, w := range workflows {
		env.Statuses.WaitForLast(t, w.ID, model.StatusSuccess, 10*time.Second)
		assert.Equal(t, []model.StatusValue{model.StatusSuccess}, env.Statuses.Taken(w.ID), "workflow %s", w.Name)
	}
	// recorded as taken: a start after this one has none to send
	require.Eventually(t, func() bool {
		candidates, err := env.Store.ForgeStatusCandidates(0, 0, 100)
		if err != nil {
			return false
		}
		for _, c := range candidates {
			if c.Unsent() {
				return false
			}
		}
		return len(candidates) == len(workflows)
	}, 10*time.Second, 10*time.Millisecond)
}

func runAndCheckStatuses(t *testing.T, env *setup.ServerEnv) {
	t.Helper()
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)

	workflows, err := env.Store.WorkflowGetTree(finished)
	require.NoError(t, err)
	require.Len(t, workflows, len(statusWorkflows))
	for _, w := range workflows {
		env.Statuses.WaitForLast(t, w.ID, model.StatusSuccess, 10*time.Second)
		taken := env.Statuses.Taken(w.ID)
		assert.Equal(t, 1, countOf(taken, model.StatusSuccess), "workflow %s: the forge took %v", w.Name, taken)
	}
}

func countOf(states []model.StatusValue, state model.StatusValue) int {
	n := 0
	for _, s := range states {
		if s == state {
			n++
		}
	}
	return n
}

// assertTold checks all the forge took of a workflow, and the last description.
func assertTold(t *testing.T, env *setup.ServerEnv, w *model.Workflow, described string, want ...model.StatusValue) {
	t.Helper()
	env.Statuses.WaitForLast(t, w.ID, want[len(want)-1], 10*time.Second)
	env.Statuses.RequestedSettled(t, w.PipelineID)
	assert.Equal(t, want, env.Statuses.Taken(w.ID), w.Name)
	all := env.Statuses.Described(w.ID)
	assert.Equal(t, described, all[len(all)-1], w.Name)
}

// TestStatusOfTheSkipped: a skipped workflow stays pending at the forge until its
// pipeline ends and is told by how it did; a restart tells it anew, and the pipeline
// restarted no more.
func TestStatusOfTheSkipped(t *testing.T) {
	env := setup.StartServer(t.Context(), t, restartFailedFiles(
		&forge_types.FileMeta{Name: ".woodpecker/notify.yaml", Data: restartFailedNotifyYAML},
	))
	original := runFailedPipeline(t, env)
	skipped := workflowNamed(t, env, original, "deploy")
	require.Equal(t, model.StatusSkipped, skipped.State)
	assertTold(t, env, skipped, "Skipped, and the pipeline failed", model.StatusPending, model.StatusError)

	restarted, err := pipeline.RestartFailed(t.Context(), env.Store, original, env.Fixtures.Owner, env.Fixtures.Repo,
		pipeline.FailedRestart{Envs: map[string]string{"FLAKY_EXIT": "0"}})
	require.NoError(t, err)
	finished := setup.WaitForPipelineStatus(t, env.Store, restarted.ID, model.StatusSuccess, 30*time.Second)
	notify := workflowNamed(t, env, finished, "notify")
	require.Equal(t, model.StatusSkipped, notify.State)
	assertTold(t, env, notify, "Skipped: the pipeline passed without it", model.StatusPending, model.StatusSuccess)
	assert.Len(t, env.Statuses.Taken(skipped.ID), 2, "the restart tells it since")
}

// TestStatusOfTheCanceled: workflows canceled before they started, waiting for an agent
// or for an approval, are not left pending at the forge.
func TestStatusOfTheCanceled(t *testing.T) {
	for _, held := range []bool{false, true} {
		first := model.StatusPending
		if held {
			first = model.StatusBlocked
		}
		t.Run(string(first), func(t *testing.T) {
			env := setup.StartServer(t.Context(), t, statusWorkflows) // no agent runs them
			if held {
				storetest.SetSettings(t, env.Store, env.Fixtures.Repo, model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents))
			}
			created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
			require.NoError(t, err)
			w := workflowNamed(t, env, created, "a")
			env.Statuses.WaitForLast(t, w.ID, first, 10*time.Second)

			forge, err := env.Manager.ForgeByID(env.Fixtures.Forge.ID)
			require.NoError(t, err)
			require.NoError(t, pipeline.Cancel(t.Context(), forge, env.Store, env.WorkflowEnd, env.Fixtures.Repo, env.Fixtures.Owner, created,
				&model.CancelInfo{CanceledByUser: "ann"}))
			assertTold(t, env, w, "Pipeline was canceled", first, model.StatusCanceled)
		})
	}
}

// TestStatusOfTheDeclined: so are those of a pipeline whose approval was refused.
func TestStatusOfTheDeclined(t *testing.T) {
	env := setup.StartServer(t.Context(), t, statusWorkflows)
	storetest.SetSettings(t, env.Store, env.Fixtures.Repo, model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents))
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	w := workflowNamed(t, env, created, "a")
	env.Statuses.WaitForLast(t, w.ID, model.StatusBlocked, 10*time.Second)
	_, err = pipeline.Decline(t.Context(), env.Store, created, env.Fixtures.Owner, env.Fixtures.Repo)
	require.NoError(t, err)
	assertTold(t, env, w, "Pipeline was rejected", model.StatusBlocked, model.StatusDeclined)
}

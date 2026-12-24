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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/flakes"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

// flakingYAML fails in the first pipeline, passes in the second and fails in
// the third: by their numbers alone, as nobody changes anything.
var flakingYAML = []byte(`
clone:
  - name: clone
    image: dummy
    environment:
      STEP_BUILT_COMMIT: abababababababababababababababababababab
steps:
  - name: unit
    image: dummy
    environment:
      STEP_EXIT_CODE: '${CI_PIPELINE_NUMBER/2/0}'
    commands:
      - echo test
`)

// TestFlakeOfRestart verifies that the failure a restart got rid of, nobody
// changing anything, is told a flake, and that one with other variables is not
// compared with them.
func TestFlakeOfRestart(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/test.yaml", Data: flakingYAML}})
	runner, err := jobs.New(env.Store, jobs.Options{Poll: 20 * time.Millisecond})
	require.NoError(t, err)
	require.NoError(t, flakes.Register(runner, env.Store, func() string { return "" }))
	ctx, stop := context.WithCancelCause(t.Context())
	var running sync.WaitGroup
	running.Go(func() { runner.Run(ctx) })
	t.Cleanup(func() {
		stop(nil)
		running.Wait()
	})

	first := runFailedPipeline(t, env)
	outcome := func(p *model.Pipeline) model.FlakeOutcome {
		var unit *model.Step
		workflows, err := env.Store.WorkflowGetTree(p)
		require.NoError(t, err)
		for _, s := range workflows[0].Children {
			if s.Name == "unit" {
				unit = s
			}
		}
		require.NotNil(t, unit)
		require.NoError(t, flakes.Enqueue(runner, p.ID, workflows[0].ID))
		require.Eventually(t, func() bool {
			_, err := env.Store.FlakeStepGet(unit.ID)
			return err == nil
		}, 20*time.Second, 50*time.Millisecond, "its workflow is kept once it ended")
		failures, err := env.Store.FlakeFailuresOf(unit.ID)
		require.NoError(t, err)
		if len(failures) == 0 {
			return ""
		}
		return failures[0].Outcome
	}
	require.Equal(t, model.FlakeOutcomeReal, outcome(first), "as far as is known")

	second, err := pipeline.RestartFailed(t.Context(), env.Store, first, env.Fixtures.Owner, env.Fixtures.Repo, pipeline.FailedRestart{})
	require.NoError(t, err)
	second = setup.WaitForPipeline(t, env.Store, second.ID)
	require.Equal(t, model.StatusSuccess, second.Status)
	assert.Empty(t, outcome(second))
	assert.Equal(t, model.FlakeOutcomeFlake, outcome(first))

	third, err := pipeline.Restart(t.Context(), env.Store, second, env.Fixtures.Owner, env.Fixtures.Repo, map[string]string{"SUITE": "all"})
	require.NoError(t, err)
	third = setup.WaitForPipeline(t, env.Store, third.ID)
	require.Equal(t, model.StatusFailure, third.Status)
	assert.Equal(t, model.FlakeOutcomeReal, outcome(third), "it never passed with these variables")
}

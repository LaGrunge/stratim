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

package linter_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
)

// The server names a config by its workflow, the command line by its file: an input
// of the workflow itself is found by both.
func TestInputOfTheWorkflowItself(t *testing.T) {
	const config = "steps: { build: { image: a, commands: x, outputs: { p: a/p } }, test: { image: a, commands: x, inputs: [ { workflow: pkg, step: build, output: p } ] } }"
	for file, own := range map[string]bool{"pkg": true, "pkg.yaml": true, "pkg.yml": true, ".pkg.yaml": true, "other.yaml": false} {
		workflow, err := yaml.ParseString(config)
		require.NoError(t, err)
		err = linter.New().Lint([]*linter.WorkflowConfig{{File: file, RawConfig: config, Workflow: workflow}})
		if own {
			assert.ErrorContains(t, err, "is of this workflow", file)
		} else if err != nil {
			assert.NotContains(t, err.Error(), "is of this workflow", file)
		}
	}
}

// TestInputsOfNothing: a list left out does not say that the step needs nothing.
func TestInputsOfNothing(t *testing.T) {
	const config = "steps: { test: { image: a, commands: x, inputs: } }"
	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)
	assert.Nil(t, workflow.Steps.ContainerList[0].Inputs)
	err = linter.New().Lint([]*linter.WorkflowConfig{{File: "a", RawConfig: config, Workflow: workflow}})
	assert.ErrorContains(t, err, "write `inputs: []` if the checkout is all it needs")
	assert.False(t, pipeline_errors.HasBlockingErrors(err))
}

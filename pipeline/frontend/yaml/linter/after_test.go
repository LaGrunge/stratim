// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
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

func TestAfter(t *testing.T) {
	const after = ", after: { commands: collect }"
	for name, c := range map[string]struct{ config, says string }{
		"of a step":        {"steps: { test: { image: a, commands: x" + after + " } }", ""},
		"50 minutes":       {"steps: { test: { image: a, commands: x, after: { commands: collect, timeout: 50m } } }", ""},
		"more":             {"steps: { test: { image: a, commands: x, after: { commands: collect, timeout: 51m } } }", "is at most 50m"},
		"without commands": {"steps: { test: { image: a, commands: x, after: { timeout: 5m } } }", "`after` has no `commands`"},
		"of a plugin":      {"steps: { test: { image: a, settings: { x: y }" + after + " } }", "`after` is for a step with `commands`"},
		"of a finalizer":   {"steps: { test: { image: a, commands: x, on_finish: true" + after + " } }", "An `on_finish` step cannot have an `after`"},
		"of a detached":    {"steps: { test: { image: a, commands: x, detach: true" + after + " } }", "A detached step cannot have an `after`"},
		"of a service":     {"steps: { test: { image: a, commands: x } }\nservices: { db: { image: a, commands: x" + after + " } }", "only allowed on steps"},
		"of a clone":       {"steps: { test: { image: a, commands: x } }\nclone: { git: { image: a, commands: x" + after + " } }", "only allowed on steps"},
	} {
		t.Run(name, func(t *testing.T) {
			workflow, err := yaml.ParseString(c.config)
			require.NoError(t, err)
			err = linter.New().Lint([]*linter.WorkflowConfig{{File: "a", RawConfig: c.config, Workflow: workflow}})
			assert.Equal(t, c.says != "", pipeline_errors.HasBlockingErrors(err), err)
			if c.says != "" {
				assert.ErrorContains(t, err, c.says)
			}
		})
	}
	for _, after := range []string{"[./x.sh]", "build"} {
		_, err := yaml.ParseString("steps: { test: { image: a, commands: x, after: " + after + " } }")
		assert.ErrorContains(t, err, "`after` has `commands` and a `timeout`; to run a step after another use `depends_on`")
	}
	assert.NotEmpty(t, messages(lint(t, "steps: { test: { image: a, commands: x, after: { commands: 'echo ${nothing}' } } }"), "commands"),
		"a name the server does not know")
}

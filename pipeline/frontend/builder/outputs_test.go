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

package builder

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// TestOutputs: a step's outputs reach its step, as the backends take them.
func TestOutputs(t *testing.T) {
	t.Parallel()
	items, err := buildConfig(t, nil, nil, `
workspace: { base: /woodpecker, path: src/a }
steps:
  - name: build
    image: golang
    commands: [make]
    directory: sub
    environment: { CI_WORKSPACE: /etc }
    outputs:
      packages: { path: 'build/*.deb', when: success, keep: 60d }
      logs: { path: build/logs, when: always }
      other: ['/woodpecker/other/*.deb', '!/woodpecker/other/a*']
  - name: clean
    image: golang
    commands: [make clean]
    on_finish: true
    outputs:
      all-logs: logs
`)
	require.NoError(t, err)
	steps := stepsByName(items)
	assert.Equal(t, []*backend_types.Output{
		{Name: "packages", Paths: []string{"build/*.deb"}, Dir: "src/a", When: "success", Keep: 60 * 24 * time.Hour},
		{Name: "logs", Paths: []string{"build/logs"}, Dir: "src/a"},
		{Name: "other", Paths: []string{"other/*.deb", "!other/a*"}, Dir: "src/a", FromBase: true},
	}, steps["build"].Outputs)
	assert.Len(t, steps["clean"].Outputs, 1)

	_, err = buildConfig(t, nil, nil, `
workspace: { base: /woodpecker, path: src/a }
steps:
  - name: build
    image: golang
    commands: [make]
    outputs:
      other: /etc/passwd
`)
	assert.ErrorContains(t, err, `step "build": output "other": path "/etc/passwd" is not in the workspace /woodpecker`)
}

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

package yaml

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLines(t *testing.T) {
	const asMap = `when:
  - event: push

x: &image alpine
steps:
  build:
    image: *image
    when:
      - event: push
      - branch: main
  build.all:
    image: alpine
  deploy: &deploy
    image: alpine
  again: *deploy
`
	const asList = `steps:
  - name: build
    image: alpine
  - image: alpine
    name: test
    after:
      - make logs
`
	for _, tt := range []struct {
		name, config, field string
		want                int
	}{
		{"a section", asMap, "steps", 5},
		{"a step", asMap, "steps.build", 6},
		{"a field of a step", asMap, "steps.build.image", 7},
		{"an item of a list", asMap, "steps.build.when[1]", 10},
		{"in an item", asMap, "steps.build.when[1].branch", 10},
		{"an item by its number alone", asMap, "when.0.event", 2},
		{"a name with a dot", asMap, "steps.build.all.image", 12},
		{"behind an alias", asMap, "steps.again.image", 14},
		{"a field that is not there", asMap, "steps.build.settings.token", 6},
		{"a step that is not there", asMap, "steps.lint.image", 5},
		{"a step in a list", asList, "steps.test", 4},
		{"a field of one", asList, "steps.test.after", 6},
		{"a line of a scalar", asList, "steps.test.image.x", 4},
		{"nothing of it", asMap, "services.db", 0},
		{"the root", asMap, "(root)", 0},
		{"no field", asMap, "", 0},
		{"a start of a name only", asMap, "step", 0},
		{"no config", "", "steps", 0},
		{"no YAML", "steps: [", "steps", 0},
		{"jsonnet", "local x = 1;\n{ steps: { build: x } }", "steps.build", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ParseLines([]byte(tt.config)).Of(tt.field))
		})
	}
}

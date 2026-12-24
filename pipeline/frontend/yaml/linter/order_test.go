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

package linter

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"go.uber.org/multierr"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// TestLintUnseenOfBigConfigs: a config of any size is looked at at once, as the server does
// when it makes a pipeline.
func TestLintUnseenOfBigConfigs(t *testing.T) {
	// each step has the paths of all others, and comes after all before it; every
	// second one names inputs. Of the paths the last alone may be the same.
	config := func(steps, outputs, paths int, same bool) *WorkflowConfig {
		workflow := new(types.Workflow)
		for i := range steps {
			c := &types.Container{Name: fmt.Sprint("step", i)}
			if i%2 == 1 {
				c.Inputs = types.Inputs{}
			}
			for j := range i {
				c.DependsOn = append(c.DependsOn, constraint.Dependency{Name: fmt.Sprint("step", j)})
			}
			for o := range outputs {
				output := &types.Output{Name: fmt.Sprint("o", o)}
				for p := range paths {
					of := i
					if same {
						of = i / 2 * 2 * (p + 1) / paths // of the step before, at the end
					}
					output.Path = append(output.Path, fmt.Sprintf("./dist/%d/%d/%d", of, o, p))
				}
				c.Outputs = append(c.Outputs, output)
			}
			workflow.Steps.ContainerList = append(workflow.Steps.ContainerList, c)
		}
		return &WorkflowConfig{File: "a", Workflow: workflow}
	}
	// half of the steps replace what the one before left at a long path, for all after them
	long := config(300, 1, 1, true)
	for _, c := range long.Workflow.Steps.ContainerList {
		c.Outputs[0].Path = []string{"dist/" + strings.Repeat("\u00e9", 2000)}
	}
	for name, c := range map[string]struct {
		config         *WorkflowConfig
		warns, refused bool
	}{
		"the most outputs and paths":             {config(30, 50, 100, false), false, false},
		"the most, at the same paths":            {config(30, 50, 100, true), true, false},
		"far more paths than an output may have": {config(4, 50, 20000, true), false, true},
		"many steps that replace a long path":    {long, true, false},
		"many steps":                             {config(300, 1, 1, false), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			var took time.Duration
			for range 3 { // a busy machine may hold up one of them, not each
				began := time.Now()
				err = lintUnseen(c.config)
				if took = time.Since(began); took < 5*time.Second {
					break
				}
			}
			for _, o := range c.config.Workflow.Steps.ContainerList[0].Outputs {
				assert.Equal(t, c.refused, o.Check() != nil)
			}
			t.Log(took)
			assert.Less(t, took, 5*time.Second, "a tenth of a second on a free machine")
			assert.Equal(t, c.warns, err != nil)
			warnings := multierr.Errors(err)
			assert.LessOrEqual(t, len(warnings), len(c.config.Workflow.Steps.ContainerList)/2, "one of each step that replaces")
			for _, warning := range warnings {
				assert.Less(t, len(warning.Error()), 500)
				assert.True(t, utf8.ValidString(warning.Error()))
			}
		})
	}
}

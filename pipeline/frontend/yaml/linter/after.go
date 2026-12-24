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

package linter

import (
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// lintAfter checks the after of a step: only of one with commands that others wait for.
func lintAfter(config *WorkflowConfig, c *types.Container, area string) error {
	if c.After == nil {
		return nil
	}
	field := fmt.Sprintf("%s.%s.after", area, c.Name)
	fail := func(message, field string) error { return newLinterError(message, config.File, field, false) }
	switch {
	case area != "steps":
		return fail("`after` is only allowed on steps", field)
	case c.Detached:
		return fail("A detached step cannot have an `after`: it is stopped with the workflow", field)
	case c.OnFinish:
		return fail("An `on_finish` step cannot have an `after`: it runs whatever happened, put the commands into it", field)
	case len(c.Commands) == 0:
		return fail("`after` is for a step with `commands`", field)
	case len(c.After.Commands) == 0:
		return fail("`after` has no `commands`", field)
	case time.Duration(c.After.Timeout) > compiler.MaxAfterTimeout:
		return fail(fmt.Sprintf("The `timeout` of an `after` is at most %s", compiler.MaxAfterTimeout), field+".timeout")
	}
	return nil
}

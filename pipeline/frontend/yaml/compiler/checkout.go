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

package compiler

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types/base"
)

// checkoutStepPrefix starts the name of the step that clones a checkout.
const checkoutStepPrefix = "checkout-"

// checkoutScript clones a checkout at its revision. Every value comes from
// the step's environment, none is written into the script.
const checkoutScript = `mkdir -p "$CHECKOUT_DIR" && cd "$CHECKOUT_DIR"
git config --global --add safe.directory "$CHECKOUT_DIR"
git init -q
git remote add origin "$CHECKOUT_REMOTE"
if [ "$CHECKOUT_DEPTH" = 0 ]; then git fetch -q --no-tags origin "$CHECKOUT_SHA"; else git fetch -q --no-tags --depth "$CHECKOUT_DEPTH" origin "$CHECKOUT_SHA"; fi
git checkout -q --force FETCH_HEAD
echo "$CHECKOUT_REMOTE at $(git rev-parse HEAD) in $CHECKOUT_DIR"
if [ "$CHECKOUT_SUBMODULES" = true ] && [ -f .gitmodules ]; then
  set --
  for p in $(git config -f .gitmodules --get-regexp '^submodule\..*\.path$' | cut -d' ' -f2); do
    case " $CHECKOUT_SUBMODULES_SKIP " in *" $p "*) echo "submodule $p left out" ;; *) set -- "$@" "$p" ;; esac
  done
  if [ $# -gt 0 ]; then git submodule update --init --recursive -- "$@"; fi
fi`

// checkoutStage is the stage that clones the workflow's checkouts that
// name a path, each by a step of its own, side by side, before the
// workflow's own repository; nil if none does or the workflow runs here.
// The revisions are those the server resolved, in the CI_CHECKOUT_*
// variables. A submodule where the workflow's own repository lies is left
// out: the repository is cloned there.
func (c *Compiler) checkoutStage(conf *yaml_types.Workflow) (*backend_types.Stage, error) {
	if c.local {
		return nil, nil
	}
	own := path.Join(c.workspaceBase, c.workspacePath)
	var stage *backend_types.Stage
	for _, co := range conf.Checkout {
		if co.Path == "" {
			continue
		}
		env := "CI_CHECKOUT_" + co.EnvName()
		sha, remote := c.env[env+"_SHA"], c.env[env+"_REMOTE"]
		if sha == "" || remote == "" {
			return nil, fmt.Errorf("checkout %s: its revision is not resolved", co.Repo)
		}
		dir := path.Join(c.workspaceBase, co.Path)
		if within(dir, own) {
			return nil, fmt.Errorf("checkout %s: path %s is the workflow's own workspace or inside it (%s)", co.Repo, co.Path, own)
		}
		skip := append([]string(nil), co.Submodules.Skip...)
		if within(own, dir) {
			skip = append(skip, strings.TrimPrefix(own, dir+"/"))
		}
		submodules := co.Submodules.Init
		container := &yaml_types.Container{
			Name:     checkoutStepPrefix + strings.ToLower(co.EnvName()),
			Image:    c.defaultClonePlugin,
			Commands: base.StringOrSlice{checkoutScript},
			Environment: map[string]any{
				"CHECKOUT_DIR":             dir,
				"CHECKOUT_REMOTE":          remote,
				"CHECKOUT_SHA":             sha,
				"CHECKOUT_DEPTH":           strconv.Itoa(co.CloneDepth()),
				"CHECKOUT_SUBMODULES":      strconv.FormatBool(submodules),
				"CHECKOUT_SUBMODULES_SKIP": strings.Join(skip, " "),
			},
		}
		step, err := c.createProcess(container, conf, backend_types.StepTypeCommands)
		if err != nil {
			return nil, err
		}
		if stage == nil {
			stage = new(backend_types.Stage)
		}
		stage.Steps = append(stage.Steps, step)
	}
	return stage, nil
}

// within tells whether p is dir or lies inside it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

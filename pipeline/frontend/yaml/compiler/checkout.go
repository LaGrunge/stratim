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
// the step's environment, none is written into the script. The workspace
// base is CI_WORKSPACE less the workflow's own path: a backend that runs
// the workflow elsewhere (local) has none, and the script stops. Fetches
// are tried three times. A submodule where the workflow's own repository
// lies, or inside it, is left out, and that place must stay empty.
const checkoutScript = `case "$CI_WORKSPACE" in
  */"$CHECKOUT_WORKSPACE_PATH") base="${CI_WORKSPACE%/"$CHECKOUT_WORKSPACE_PATH"}" ;;
  *) echo "checkout: this backend runs the workflow out of a workspace base; clone the repository in a step" >&2; exit 1 ;;
esac
dir="$base/$CHECKOUT_PATH"
mkdir -p "$dir"
cd "$dir"
retry() { n=1; until "$@"; do if [ "$n" -ge 3 ]; then return 1; fi; echo "retry in $((n * 5)) s: $*"; sleep $((n * 5)); n=$((n + 1)); done; }
depth=""
if [ "$CHECKOUT_DEPTH" != 0 ]; then depth="--depth $CHECKOUT_DEPTH"; fi
git config --global --add safe.directory "$dir"
git init -q
git remote add origin "$CHECKOUT_REMOTE"
retry git fetch -q --no-tags $depth origin "$CHECKOUT_SHA"
git checkout -q --force FETCH_HEAD
echo "$CHECKOUT_REMOTE at $(git rev-parse HEAD) in $dir"
if [ "$CHECKOUT_SUBMODULES" = true ] && [ -f .gitmodules ]; then
  git config -f .gitmodules --get-regexp '^submodule\..*\.path$' | cut -d' ' -f2- >.git/checkout-submodules
  set -f
  set --
  while IFS= read -r p; do
    out=""
    for s in $CHECKOUT_SUBMODULES_SKIP; do if [ "$s" = "$p" ]; then out=1; fi; done
    if [ -n "$CHECKOUT_OWN" ]; then
      case "$CHECKOUT_OWN/" in "$p"/*) out=1 ;; esac
      case "$p/" in "$CHECKOUT_OWN"/*) out=1 ;; esac
    fi
    if [ -n "$out" ]; then echo "submodule $p left out"; else set -- "$@" "$p"; fi
  done <.git/checkout-submodules
  for s in $CHECKOUT_SUBMODULES_SKIP; do grep -qxF "$s" .git/checkout-submodules || echo "warning: $s is no submodule of the repository"; done
  set +f
  if [ $# -gt 0 ]; then retry git submodule update --init --recursive --jobs 4 $depth -- "$@"; fi
fi
if [ -n "$CHECKOUT_OWN" ] && [ -n "$(ls -A "$CHECKOUT_OWN" 2>/dev/null)" ]; then
  echo "checkout: $CHECKOUT_OWN, where the workflow's own repository goes, holds files of this one" >&2
  exit 1
fi`

// checkoutStage is the stage that clones the workflow's checkouts that
// name a path, each by a step of its own, side by side, before the
// workflow's own repository; nil if none does or the workflow runs here.
// The revisions are those the server resolved, in the CI_CHECKOUT_*
// variables; a checkout without them (a run with no server) gets none.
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
		prefix := yaml_types.CheckoutEnvPrefix(co.EnvName())
		sha, remote := c.env[prefix+"SHA"], c.env[prefix+"REMOTE"]
		if sha == "" || remote == "" {
			continue
		}
		if c.defaultClonePlugin == "" {
			return nil, fmt.Errorf("checkout %s: no clone image to clone it with", co.Repo)
		}
		dir := path.Join(c.workspaceBase, co.Path)
		if yaml_types.PathWithin(dir, own) {
			return nil, fmt.Errorf("checkout %s: path %s is the workflow's own workspace or inside it (%s)", co.Repo, co.Path, own)
		}
		ownInside := ""
		if yaml_types.PathWithin(own, dir) {
			ownInside = strings.TrimPrefix(own, dir+"/")
		}
		container := &yaml_types.Container{
			Name:  checkoutStepPrefix + strings.ToLower(co.EnvName()),
			Image: c.defaultClonePlugin,
			// one line in the log, not the script's
			Commands: base.StringOrSlice{`sh -e -c "$CHECKOUT_SCRIPT"`},
			Environment: map[string]any{
				"CHECKOUT_SCRIPT":          checkoutScript,
				"CHECKOUT_PATH":            path.Clean(co.Path),
				"CHECKOUT_WORKSPACE_PATH":  c.workspacePath,
				"CHECKOUT_OWN":             ownInside,
				"CHECKOUT_REMOTE":          remote,
				"CHECKOUT_SHA":             sha,
				"CHECKOUT_DEPTH":           strconv.Itoa(co.CloneDepth()),
				"CHECKOUT_SUBMODULES":      strconv.FormatBool(co.Submodules.Init),
				"CHECKOUT_SUBMODULES_SKIP": strings.Join(co.Submodules.Skip, " "),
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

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

package lint

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func lintOutput(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	command := &cli.Command{Flags: Command.Flags, Action: lint, Writer: &out}
	require.NoError(t, command.Run(t.Context(), append([]string{"woodpecker-cli"}, args...)))
	return out.String()
}

// Each kind of note is told once for all workflows that have it.
func TestLintRestartNotes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".woodpecker")
	const steps = `
  - {name: build, image: a, commands: [x], outputs: {packages: out}}
  - {name: smoke, image: a, commands: [x], inputs: [build/packages]}
  - {name: test, image: a, commands: [x], inputs: []}
  - {name: "log: all", image: a, commands: [x]}
`
	for _, name := range []string{"a.yaml", "b.yaml"} {
		writeFile(t, filepath.Join(dir, name), "steps:"+steps)
	}
	writeFile(t, filepath.Join(dir, "c.yaml"), "steps: [{name: only, image: a, commands: [x]}]\n")
	writeFile(t, filepath.Join(dir, "d.yaml"), "steps: [{name: smoke, image: a, commands: [x], inputs: []}, {name: test, image: a, commands: [x], inputs: []}]\n")

	assert.Equal(t, "note: a.yaml, b.yaml: a restart runs the whole workflow from the start if one of these steps has to run, "+
		"as they name no `inputs`: log: all; --restart-notes tells what to add\n", lintOutput(t, dir))

	details := lintOutput(t, "--restart-notes", dir)
	assert.Contains(t, details, "note: a.yaml, b.yaml: step log: all names no `inputs`: ")
	assert.Contains(t, details, "\n        inputs: []\n")
	assert.Contains(t, details, "note: d.yaml: step test comes after smoke without `outputs`: ")
	assert.NotContains(t, details, "b.yaml: step test comes after smoke", "the linter warns of smoke")
}

// A config whose steps name their inputs has no notes, though it has steps without
// outputs that others wait for, services, detached steps and finalizers.
func TestLintIsQuietOfACompleteConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".woodpecker")
	writeFile(t, filepath.Join(dir, "pkg.yaml"), `
matrix: {ARCH: [amd64, arm64], SANITIZER: [none, asan]}
services: [{name: database, image: mariadb}]
steps:
  submodules: {image: git, commands: [x], depends_on: [], inputs: []}
  build: {image: a, commands: [x], depends_on: [submodules], inputs: [], outputs: {packages: out}}
  serve: {image: a, commands: [x], depends_on: [build], detach: true}
  publish: {image: plugins/s3, settings: {bucket: b}, depends_on: [build], inputs: [build/packages]}
  login: {image: a, commands: [x], depends_on: [], inputs: [], on_restart: run}
  smoke: {image: a, commands: [x], depends_on: [publish, login], inputs: [], outputs: {logs: l}}
  smokelog: {image: a, commands: [x], depends_on: [smoke], when: {status: [success, failure]}, inputs: [{step: smoke, output: logs, optional: true}]}
  mtr: {image: a, commands: [x], depends_on: [smoke], inputs: [build/packages], outputs: {report: r}}
  report: {image: a, commands: [x], on_finish: true, inputs: [{step: mtr, output: report, optional: true}]}
`)
	assert.Empty(t, lintOutput(t, dir))
}

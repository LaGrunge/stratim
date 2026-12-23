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

package types

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestInputsUnmarshal(t *testing.T) {
	var c struct {
		Shared any    `yaml:"shared"`
		Inputs Inputs `yaml:"inputs"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(`
shared: &one build/logs
inputs:
  - build/packages
  - { step: docs/all, output: html }
  - *one
  - { step: build, output: packages, workflow: pkg, path: ../pkg }
`), &c))
	assert.Equal(t, Inputs{
		{Step: "build", Output: "packages"},
		{Step: "docs/all", Output: "html"},
		{Step: "build", Output: "logs"},
		{Step: "build", Output: "packages", Workflow: "pkg", Path: "../pkg"},
	}, c.Inputs)
	assert.Equal(t, "build/packages of workflow pkg", c.Inputs[3].String())
	require.NoError(t, c.Inputs.CheckAll())

	for config, want := range map[string]string{
		"inputs: build/packages":                        "line 1: inputs is a list of <step>/<output>",
		"inputs: { build: packages }":                   "line 1: inputs is a list",
		"inputs: [ packages ]":                          `line 1: input "packages" is no <step>/<output>`,
		"inputs: [ docs/all/html ]":                     `input "docs/all/html" is no <step>/<output>: use a map`,
		"inputs: [ 'pkg:tool@main/latest-good' ]":       `input "pkg:tool@main/latest-good" is no <step>/<output>: use a map`,
		"inputs: [ build@main/p ]":                      "is no <step>/<output>: use a map",
		"inputs: [ [ a/b ] ]":                           "line 1: an input is <step>/<output> or a map",
		"inputs: [ { step: [a], output: b } ]":          "line 1: an input is <step>/<output> or a map",
		"inputs: [" + strings.Repeat("a/b, ", 51) + "]": "line 1: a step has 51 inputs, more than 50",
	} {
		assert.ErrorContains(t, yaml.Unmarshal([]byte(config), &c), want, config)
	}
}

func TestInputCheck(t *testing.T) {
	for want, in := range map[string]*Input{
		`input "/p" has to name a step and an output of it`: {Output: "p"},
		`input "b/" has to name a step and an output of it`: {Step: "b"},
		`input "b/P": no output has the name "P"`:           {Step: "b", Output: "P"},
		`has 4097 bytes, more than 4096`:                    {Step: "b", Output: "p", Path: strings.Repeat("a", 4097)},
		`path "a\\b" is not that of a directory`:            {Step: "b", Output: "p", Path: `a\b`},
		`path "a\nb" is not that of a directory`:            {Step: "b", Output: "p", Path: "a\nb"},
	} {
		assert.ErrorContains(t, in.Check(), want)
	}
	assert.ErrorIs(t, Inputs{{Step: "b", Output: "p"}, {Step: "b", Output: "p"}}.CheckAll(), ErrInputTwice)
	assert.NoError(t, Inputs{{Step: "b", Output: "p"}, {Step: "b", Output: "p", Path: "x"}}.CheckAll())
}

func TestInputResolve(t *testing.T) {
	for given, want := range map[string]string{
		"": "", ".": "src/a", "pkg": "src/a/pkg", "pkg/": "src/a/pkg", "../pkg": "src/pkg", "../..": ".", "/w": ".", "/w/x/../y": "y",
	} {
		at, err := (&Input{Path: given}).Resolve("/w", "/w/src/a")
		require.NoError(t, err, given)
		assert.Equal(t, want, at, given)
	}
	for _, given := range []string{"../../..", "/", "/etc", "/ww"} {
		_, err := (&Input{Path: given}).Resolve("/w", "/w/src/a")
		assert.ErrorContains(t, err, fmt.Sprintf("path %q is not in the workspace /w", given))
	}
}

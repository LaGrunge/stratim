// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
)

const wrongEverywhere = `when:
  - event: push
    brunch: main
labls:
  arch: arm64
priority: 5000
runs_on: [failure]
clone:
  git:
    image: my/clone
checkout:
  - repo: nowhere
steps:
  - name: one
    image: golang
    comands:
      - go test
  - name: two
    commands:
      - go vet
  - name: three
    image: golang
    privileged: true
    failure: maybe
    when:
      - event: pushed
    commands:
      - go ${NOWHERE} ${CI_COMMIT_PRERELEASE}
  - name: four.dots
    image: plugins/s3
    settings:
      bucket: b
    commands:
      - ls
    depends_on: [nobody]
services:
  - name: db
    image: mariadb
    volums: [/a:/b]
`

// TestPlaces: each error of the linter names its field so that its line is found: that of
// a key that is unknown is its own.
func TestPlaces(t *testing.T) {
	config, err := yaml.ParseString(wrongEverywhere)
	require.NoError(t, err)
	raw := strings.Split(wrongEverywhere, "\n")
	lines := yaml.ParseLines([]byte(wrongEverywhere))
	var got []string
	for _, e := range pipeline_errors.GetPipelineErrors(New().Lint([]*WorkflowConfig{{File: "w", RawConfig: wrongEverywhere, Workflow: config}})) {
		file, field, _ := e.Place()
		assert.Equal(t, "w", file, e.Message)
		at := ""
		if line := lines.Of(field); line > 0 {
			at = strings.TrimSpace(raw[line-1])
		}
		got = append(got, fmt.Sprintf("%s | %s | %s", e.Type, field, at))
	}
	assert.ElementsMatch(t, []string{
		"linter | clone.git | git:",
		"linter | steps.two | - name: two",
		"linter | steps.three | - name: three",
		"linter | steps.four.dots | - name: four.dots",
		"linter | steps.four.dots.depends_on | depends_on: [nobody]",
		"linter | labls | labls:",
		"linter | steps.0.comands | comands:",
		"linter | steps.1.image | - name: two",
		"linter | steps.2.failure | failure: maybe",
		"linter | steps.2.when.0.event | - event: pushed",
		"linter | steps.3.settings | settings:",
		"linter | priority | priority: 5000",
		"linter | checkout.0.repo | - repo: nowhere",
		"linter | services.0.volums | volums: [/a:/b]",
		"linter | services.0 | - name: db",
		"linter | when.0.brunch | brunch: main",
		"deprecation | runs_on | runs_on: [failure]",
		"linter | priority | priority: 5000",
		"linter | checkout[0].repo | - repo: nowhere",
		// what the text of the commands says is of no field alone
		"deprecation |  | ",
		"linter | commands | ",
	}, got)
}

// TestPlaceOfTheRoot: what is wrong with the whole config is at no field; a key that it
// misses is named.
func TestPlaceOfTheRoot(t *testing.T) {
	for config, want := range map[string]string{"{}": "steps", "steps: {}\nlabls: {}": "labls", "[]": ""} {
		var fields []string
		for _, e := range pipeline_errors.GetPipelineErrors(lintSchema(&WorkflowConfig{File: "w", RawConfig: config})) {
			_, field, _ := e.Place()
			fields = append(fields, field)
		}
		assert.Contains(t, fields, want, config)
		assert.NotContains(t, fields, "(root)", config)
	}
}

// Copyright 2023 Woodpecker Authors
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

package schema_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter/schema"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

func TestSchema(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name     string
		testFile string
		fail     bool
	}{
		{
			name:     "Clone",
			testFile: ".woodpecker/test-clone.yaml",
		},
		{
			name:     "Clone skip",
			testFile: ".woodpecker/test-clone-skip.yaml",
		},
		{
			name:     "Matrix",
			testFile: ".woodpecker/test-matrix.yaml",
		},
		{
			name:     "Multi Pipeline",
			testFile: ".woodpecker/test-multi.yaml",
		},
		{
			name:     "Plugin",
			testFile: ".woodpecker/test-plugin.yaml",
		},
		{
			name:     "Run on",
			testFile: ".woodpecker/test-run-on.yaml",
		},
		{
			name:     "Service",
			testFile: ".woodpecker/test-service.yaml",
		},
		{
			name:     "Step",
			testFile: ".woodpecker/test-step.yaml",
		},
		{
			name:     "When",
			testFile: ".woodpecker/test-when.yaml",
		},
		{
			name:     "Workspace",
			testFile: ".woodpecker/test-workspace.yaml",
		},
		{
			name:     "On finish and statuses",
			testFile: ".woodpecker/test-on-finish.yaml",
		},
		{
			name:     "After",
			testFile: ".woodpecker/test-after.yaml",
		},
		{
			name:     "After without commands",
			testFile: ".woodpecker/test-after-invalid.yaml",
			fail:     true,
		},
		{
			name:     "On restart",
			testFile: ".woodpecker/test-on-restart.yaml",
		},
		{
			name:     "On restart of a value there is not",
			testFile: ".woodpecker/test-on-restart-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Outputs",
			testFile: ".woodpecker/test-outputs.yaml",
		},
		{
			name:     "Outputs invalid name",
			testFile: ".woodpecker/test-outputs-invalid-name.yaml",
			fail:     true,
		},
		{
			name:     "Outputs invalid setting",
			testFile: ".woodpecker/test-outputs-invalid-setting.yaml",
			fail:     true,
		},
		{
			name:     "Outputs invalid keep",
			testFile: ".woodpecker/test-outputs-invalid-keep.yaml",
			fail:     true,
		},
		{
			name:     "Outputs invalid keep-short",
			testFile: ".woodpecker/test-outputs-invalid-keep-short.yaml",
			fail:     true,
		},
		{
			name:     "Outputs invalid keep-long",
			testFile: ".woodpecker/test-outputs-invalid-keep-long.yaml",
			fail:     true,
		},
		{
			name:     "Outputs invalid when",
			testFile: ".woodpecker/test-outputs-invalid-when.yaml",
			fail:     true,
		},
		{
			name:     "Inputs",
			testFile: ".woodpecker/test-inputs.yaml",
		},
		{
			name:     "Inputs invalid short",
			testFile: ".woodpecker/test-inputs-invalid-short.yaml",
			fail:     true,
		},
		{
			name:     "Inputs invalid setting",
			testFile: ".woodpecker/test-inputs-invalid-setting.yaml",
			fail:     true,
		},
		{
			name:     "Labels",
			testFile: ".woodpecker/test-labels.yaml",
		},
		{
			name:     "Map and Sequence Merge", // https://woodpecker-ci.org/docs/next/usage/advanced-yaml-syntax
			testFile: ".woodpecker/test-merge-map-and-sequence.yaml",
		},
		{
			name:     "Backend options",
			testFile: ".woodpecker/test-backend-options.yaml",
		},
		{
			name:     "Broken Config",
			testFile: ".woodpecker/test-broken.yaml",
			fail:     true,
		},
		{
			name:     "Array syntax",
			testFile: ".woodpecker/test-array-syntax.yaml",
			fail:     false,
		},
		{
			name:     "Step DAG syntax",
			testFile: ".woodpecker/test-dag.yaml",
			fail:     false,
		},
		{
			name:     "Custom backend",
			testFile: ".woodpecker/test-custom-backend.yaml",
			fail:     false,
		},
		{
			name:     "Broken Plugin by environment",
			testFile: ".woodpecker/test-broken-plugin.yaml",
			fail:     true,
		},
		{
			name:     "Broken Plugin by commands",
			testFile: ".woodpecker/test-broken-plugin2.yaml",
			fail:     true,
		},
		{
			name:     "Kubernetes backend tolerations",
			testFile: ".woodpecker/test-kubernetes-backend-tolerations.yaml",
			fail:     false,
		},
		{
			name:     "Concurrency",
			testFile: ".woodpecker/test-concurrency.yaml",
			fail:     false,
		},
		{
			name:     "Concurrency shorthand",
			testFile: ".woodpecker/test-concurrency-shorthand.yaml",
			fail:     false,
		},
		{
			name:     "Params",
			testFile: ".woodpecker/test-params.yaml",
		},
		{
			name:     "Params with an unknown key",
			testFile: ".woodpecker/test-params-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Params with an invalid name",
			testFile: ".woodpecker/test-params-invalid-name.yaml",
			fail:     true,
		},
		{
			name:     "Crons",
			testFile: ".woodpecker/test-crons.yaml",
		},
		{
			name:     "Crons with an unknown key",
			testFile: ".woodpecker/test-crons-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Checkout",
			testFile: ".woodpecker/test-checkout.yaml",
		},
		{
			name:     "Checkout without a repo, an empty ref",
			testFile: ".woodpecker/test-checkout-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Concurrency invalid",
			testFile: ".woodpecker/test-concurrency-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Priority",
			testFile: ".woodpecker/test-priority.yaml",
		},
		{
			name:     "Priority out of range",
			testFile: ".woodpecker/test-priority-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Failure of steps with commands and of plugins",
			testFile: ".woodpecker/test-failure.yaml",
		},
		{
			name:     "Unknown failure of a plugin",
			testFile: ".woodpecker/test-failure-invalid.yaml",
			fail:     true,
		},
		{
			name:     "Service without name in array syntax",
			testFile: ".woodpecker/test-broken-service-without-name.yaml",
			fail:     true,
		},
	}

	for _, tt := range testTable {
		t.Run(tt.name, func(t *testing.T) {
			fi, err := os.Open(tt.testFile)
			assert.NoError(t, err, "could not open test file")
			defer fi.Close()
			configErrors, err := schema.Lint(fi)
			if tt.fail {
				if len(configErrors) == 0 {
					assert.Error(t, err, "Expected config errors but got none")
				}
			} else {
				assert.NoError(t, err, fmt.Sprintf("Validation failed: %v", configErrors))
				t.Run("parse", func(t *testing.T) {
					config, err := io.ReadAll(fi)
					require.NoError(t, err)
					parsedConfig, err := yaml.ParseBytes(config)
					assert.NoError(t, err, "if schema lint passes, we should be able to parse it")
					assert.NotNil(t, parsedConfig)
				})
			}
		})
	}
}

func TestSchemaFiltersRedundantCompositionErrors(t *testing.T) {
	t.Parallel()

	configErrors, err := schema.LintString(`steps:
  publish:
    image: plugins/docker
    settings:
      repo: foo/bar
      tags: latest
    environment:
      CGO: 0
`)
	require.Error(t, err)

	descriptions := make([]string, 0, len(configErrors))
	for _, configError := range configErrors {
		descriptions = append(descriptions, configError.Description())
	}

	assert.NotContains(t, descriptions, "Must validate one and only one schema (oneOf)")
	assert.NotContains(t, descriptions, "Must validate at least one schema (anyOf)")
	assert.Contains(t, descriptions, "Additional property settings is not allowed")
}

func TestLintConcurrent(t *testing.T) {
	const config = `steps:
  test:
    image: alpine
    commands:
      - echo hello
`

	for i := range 16 {
		t.Run(fmt.Sprintf("worker-%d", i), func(t *testing.T) {
			t.Parallel()

			for range 10 {
				configErrors, err := schema.LintString(config)

				require.NoError(t, err)
				require.Empty(t, configErrors)
			}
		})
	}
}

func TestMatrixSchemaWorkflowLimit(t *testing.T) {
	tests := []struct {
		name    string
		count   int
		include bool
		wantErr bool
	}{
		{name: "64 axis values", count: 64},
		{name: "65 axis values", count: 65, wantErr: true},
		{name: "64 include entries", count: 64, include: true},
		{name: "65 include entries", count: 65, include: true, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var matrix string
			if tt.include {
				entries := make([]string, tt.count)
				for i := range entries {
					entries[i] = fmt.Sprintf("  - VERSION: %d", i)
				}
				matrix = "matrix:\n  include:\n" + strings.Join(entries, "\n")
			} else {
				values := make([]string, tt.count)
				for i := range values {
					values[i] = fmt.Sprintf("    - %d", i)
				}
				matrix = "matrix:\n  VERSION:\n" + strings.Join(values, "\n")
			}
			config := "steps:\n  test:\n    image: alpine\n    commands: [echo test]\n" + matrix

			_, err := schema.LintString(config)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestSchemaCronName: the schema names crons as the server reads them.
func TestSchemaCronName(t *testing.T) {
	data, err := os.ReadFile("schema.json")
	require.NoError(t, err)
	var s struct {
		Properties struct {
			Crons struct {
				PropertyNames struct {
					Pattern string `json:"pattern"`
				} `json:"propertyNames"`
			} `json:"crons"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(data, &s))
	assert.Equal(t, yaml_types.CronNamePattern, s.Properties.Crons.PropertyNames.Pattern)
}

// TestSchemaCheckoutPath keeps the schema's checkout path patterns the
// linter's.
func TestSchemaCheckoutPath(t *testing.T) {
	data, err := os.ReadFile("schema.json")
	require.NoError(t, err)
	var s struct {
		Properties struct {
			Checkout struct {
				Items struct {
					Properties struct {
						Path       struct{ Pattern string } `json:"path"`
						Submodules struct {
							OneOf []struct {
								Properties struct {
									Skip struct {
										Items struct{ Pattern string } `json:"items"`
									} `json:"skip"`
								} `json:"properties"`
							} `json:"oneOf"`
						} `json:"submodules"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"checkout"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(data, &s))
	props := s.Properties.Checkout.Items.Properties
	assert.Equal(t, yaml_types.CheckoutPathPattern, props.Path.Pattern)
	require.Len(t, props.Submodules.OneOf, 2)
	assert.Equal(t, yaml_types.CheckoutPathPattern, props.Submodules.OneOf[1].Properties.Skip.Items.Pattern)
}

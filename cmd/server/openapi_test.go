// Copyright 2024 Woodpecker Authors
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

package main

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cmd/server/openapi"
)

func TestSetupOpenApiStaticConfig(t *testing.T) {
	setupOpenAPIStaticConfig()
	assert.Equal(t, "/api", openapi.SwaggerInfo.BasePath)
}

// TestOpenAPIStep: a step is "Step" in the spec, with its stall_after, and
// the steps of a workflow refer to it.
func TestOpenAPIStep(t *testing.T) {
	var spec struct {
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	require.NoError(t, json.Unmarshal([]byte(openapi.SwaggerInfo.ReadDoc()), &spec))
	require.Contains(t, spec.Definitions, "Step")
	assert.NotContains(t, spec.Definitions, "model.Step")
	assert.Contains(t, spec.Definitions["Step"].Properties, "stall_after")
	assert.Contains(t, string(spec.Definitions["model.Workflow"].Properties["children"]), "#/definitions/Step")
}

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
package view

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestPlacesOfABuild: the errors the builder has of a config, as the store gives them back,
// lead to their file and line.
func TestPlacesOfABuild(t *testing.T) {
	const good = "when: {event: push}\nsteps:\n  - name: test\n    image: golang\n    commands: [go test]\n"
	for _, tt := range []struct {
		name, b string
		want    []ConfigPlace
	}{
		{"no YAML", "steps:\n  - name: test\n    image: golang\n   commands: [ls]\n", []ConfigPlace{{File: "b", Name: ".woodpecker/b.yaml", Line: 4}}},
		{"a value of another type", good + "    detach: maybe\n", []ConfigPlace{{File: "b", Name: ".woodpecker/b.yaml", Line: 6}}},
		{"a matrix that is none", good + "matrix:\n  GO: {a: b}\n", []ConfigPlace{{File: "b", Name: ".woodpecker/b.yaml", Line: 7}}},
		{"a value of more lines before it", good + "    directory: ${MESSAGE}\n    detach: maybe\n", []ConfigPlace{{File: "b", Name: ".woodpecker/b.yaml", Line: 7}}},
		{"an unknown key", good + "    comands: [ls]\n", []ConfigPlace{{File: "b", Field: "steps.0.comands", Name: ".woodpecker/b.yaml", Line: 6}}},
		{"an unknown key at the root", good + "labls: {}\n", []ConfigPlace{{File: "b", Field: "labls", Name: ".woodpecker/b.yaml", Line: 6}}},
		{"nothing wrong", good, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var yamls []*builder.YamlFile
			var stored []*model.Config
			for name, data := range map[string]string{"a": good, "b": tt.b, "c": good} {
				yamls = append(yamls, &builder.YamlFile{Name: ".woodpecker/" + name + ".yaml", Data: []byte(data)})
				stored = append(stored, &model.Config{Name: ".woodpecker/" + name + ".yaml", Data: []byte(data)})
			}
			_, err := (&builder.PipelineBuilder{
				Yamls: yamls, RepoTrusted: &metadata.TrustedConfiguration{},
				Envs: map[string]string{"MESSAGE": "one\n  two"},
				GetWorkflowMetadata: func(*builder.Workflow) metadata.Metadata {
					return metadata.Metadata{Curr: metadata.Pipeline{Event: metadata.EventPush}}
				},
			}).Build()

			data, jsonErr := json.Marshal(pipeline_errors.GetPipelineErrors(err))
			require.NoError(t, jsonErr)
			var kept []*pipeline_errors.PipelineError
			require.NoError(t, json.Unmarshal(data, &kept))
			assert.Equal(t, tt.want, newPipelineConfig(&model.Repo{}, &model.Pipeline{Errors: kept}, stored).Places)
		})
	}
}

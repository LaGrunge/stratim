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

package errors_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
)

// An error tells where it is from its data as the linter made it and as the
// store gives it back, decoded from JSON.
func TestPipelineErrorPlace(t *testing.T) {
	tests := []struct {
		name              string
		data              any
		file, field, docs string
	}{
		{"none", nil, "", "", ""},
		{"linter", &pipeline_errors.LinterErrorData{File: "a.yaml", Field: "steps.x"}, "a.yaml", "steps.x", ""},
		{"deprecation", &pipeline_errors.DeprecationErrorData{File: "a.yaml", Field: "f", Docs: "https://d"}, "a.yaml", "f", "https://d"},
		{"bad habit", &pipeline_errors.BadHabitErrorData{File: "a.yaml", Field: "f", Docs: "https://d"}, "a.yaml", "f", "https://d"},
		{"other type", 42, "", "", ""},
		{"map with a non-string", map[string]any{"file": "a.yaml", "field": 3, "docs": []any{"x"}}, "a.yaml", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, field, docs := (&pipeline_errors.PipelineError{Data: tt.data}).Place()
			assert.Equal(t, []string{tt.file, tt.field, tt.docs}, []string{file, field, docs})
		})
	}

	// as the store gives it back
	in := pipeline_errors.PipelineError{
		Type: pipeline_errors.PipelineErrorTypeDeprecation, IsWarning: true,
		Data: &pipeline_errors.DeprecationErrorData{File: "a.yaml", Field: "f", Docs: "https://d"},
	}
	data, err := json.Marshal(in)
	require.NoError(t, err)
	var out pipeline_errors.PipelineError
	require.NoError(t, json.Unmarshal(data, &out))
	file, field, docs := out.Place()
	assert.Equal(t, []string{"a.yaml", "f", "https://d"}, []string{file, field, docs})
}

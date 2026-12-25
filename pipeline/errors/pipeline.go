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

package errors

import (
	"fmt"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

type PipelineErrorType string

const (
	PipelineErrorTypeLinter      PipelineErrorType = "linter"      // some error with the config syntax
	PipelineErrorTypeDeprecation PipelineErrorType = "deprecation" // using some deprecated feature
	PipelineErrorTypeCompiler    PipelineErrorType = "compiler"    // some error with the config semantics
	PipelineErrorTypeGeneric     PipelineErrorType = "generic"     // some generic error
	PipelineErrorTypeBadHabit    PipelineErrorType = "bad_habit"   // some bad-habit error
)

type PipelineError struct {
	Type      PipelineErrorType `json:"type"`
	Message   string            `json:"message"`
	IsWarning bool              `json:"is_warning"`
	Data      any               `json:"data"`
}

// Place is where in the config the error is and a page of docs that tells
// more, as far as its data says: of the linter's data as it made it, or as
// the store gave it back, decoded from JSON into a map.
func (e *PipelineError) Place() (file, field, docs string) {
	switch d := e.Data.(type) {
	case *LinterErrorData:
		return d.File, d.Field, ""
	case *CompilerErrorData:
		return d.File, "", ""
	case *DeprecationErrorData:
		return d.File, d.Field, d.Docs
	case *BadHabitErrorData:
		return d.File, d.Field, d.Docs
	case map[string]any:
		file, _ = d["file"].(string)
		field, _ = d["field"].(string)
		docs, _ = d["docs"].(string)
	}
	return file, field, docs
}

// Line is the line in its file that the parser stopped at, 0 of any other error.
func (e *PipelineError) Line() int {
	switch d := e.Data.(type) {
	case *CompilerErrorData:
		return d.Line
	case map[string]any:
		line, _ := d["line"].(float64)
		return int(line)
	}
	return 0
}

func (e *PipelineError) Error() string {
	return fmt.Sprintf("[%s] %s", e.Type, e.Message)
}

type ErrInvalidWorkflowSetup struct {
	Err  error
	Step *backend_types.Step
}

func (e *ErrInvalidWorkflowSetup) Error() string {
	if e.Step != nil {
		return fmt.Sprintf("error in workflow setup step '%s': %v", e.Step.Name, e.Err)
	}
	return fmt.Sprintf("error in workflow setup: %v", e.Err)
}

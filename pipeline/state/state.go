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

package state

import (
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// State is used to signal the current workflow and step state.
// Only steps using the trace func report back what's going on.
// And the workflow is updated alongside it.
type State struct {
	// Global state of the currently running Workflow.
	Workflow Workflow
	// Current step that updates the step and workflow state
	CurrStep *backend_types.Step `json:"step"`
	// Current step state
	CurrStepState backend_types.State
	// CurrStepFinalizer is set when the current step is a finalizer.
	CurrStepFinalizer bool `json:"finalizer,omitempty"`
	// CurrStepAfter is set once the commands of a step with an `after` ended.
	CurrStepAfter *After `json:"after,omitempty"`
}

// AfterRunning is the Status of an After that did not end.
const AfterRunning = "running"

// After is how the commands of a step ended, and what is known of its `after`.
type After struct {
	// The status is success, failure, timeout or killed.
	CommandsStatus   string
	CommandsExitCode int
	CommandsError    string
	CommandsFinished int64
	// Status is that of the `after`: AfterRunning, or as above once it ended. One that
	// was stopped before it began is killed too.
	Status   string
	Started  int64
	Finished int64
	ExitCode int
	Error    string
}

type Workflow struct {
	// Workflow start time
	Started int64 `json:"time"`
	// Current workflow error state
	Error error `json:"error"`
}

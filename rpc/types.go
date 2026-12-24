// Copyright 2025 Woodpecker Authors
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

package rpc

import (
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

type (
	// Filter defines filters for fetching items from the queue.
	Filter struct {
		Labels map[string]string `json:"labels"`
		// Attempts tells that the agent names the attempt of a workflow in
		// what it reports of it.
		Attempts bool `json:"attempts"`
		// Capabilities are what the agent is able to, as CapabilityInputs: from
		// the metadata of its call.
		Capabilities []string `json:"-"`
	}

	// StepState defines the step state.
	StepState struct {
		StepUUID string `json:"step_uuid"`
		Started  int64  `json:"started"`
		Finished int64  `json:"finished"`
		Exited   bool   `json:"exited"`
		ExitCode int    `json:"exit_code"`
		Error    string `json:"error"`
		Canceled bool   `json:"canceled"`
		Skipped  bool   `json:"skipped"`
		// TimedOut tells a timeout, which the exit code cannot: a command may
		// exit 124 by itself. Alone, with Exited, the step ended by its own
		// timeout; with Canceled, the workflow's timeout stopped it. A
		// skipped step never timed out.
		TimedOut bool `json:"timed_out"`
		// BuiltCommit is the commit a clone step that passed left checked out,
		// or backend_types.BuiltCommitUnknown; "" is not told, as by an older
		// agent.
		BuiltCommit string `json:"built_commit,omitempty"`
		// ImageDigest is the digest of the image the step ran in, told with its
		// end, see backend_types.ImageDigester; "" is not told, as by an older
		// agent.
		ImageDigest string `json:"image_digest,omitempty"`
		// After is told once the commands of a step with an after ended: first while the
		// step goes on with it, then with the end of the step.
		After *AfterState `json:"after,omitempty"`
	}

	// AfterState is how the commands of a step with an after ended, and how that did.
	AfterState struct {
		// The statuses are success, failure, timeout or killed.
		CommandsStatus   string `json:"commands_status"`
		CommandsExitCode int    `json:"commands_exit_code"`
		CommandsError    string `json:"commands_error,omitempty"`
		CommandsFinished int64  `json:"commands_finished"`
		// Status is running until the after ended.
		Status   string `json:"status"`
		Started  int64  `json:"started,omitempty"`
		Finished int64  `json:"finished,omitempty"`
		ExitCode int    `json:"exit_code"`
		Error    string `json:"error,omitempty"`
		// LogFrom is the number of its first line in the log of the step.
		LogFrom int `json:"log_from"`
	}

	// WorkflowState defines the workflow state.
	WorkflowState struct {
		Started  int64  `json:"started"`
		Finished int64  `json:"finished"`
		Error    string `json:"error"`
		Canceled bool   `json:"canceled"`
		// TimedOut is set for a workflow ended by its timeout. It implies
		// Canceled: the workflow was stopped, and that is why.
		TimedOut bool `json:"timed_out"`
	}

	// Workflow defines the workflow execution details.
	Workflow struct {
		ID      string                `json:"id"`
		Config  *backend_types.Config `json:"config"`
		Timeout int64                 `json:"timeout"`
		// Attempt is which run of the workflow it is, from 1; 0 from a server
		// that does not tell.
		Attempt int `json:"attempt,omitempty"`
	}

	Version struct {
		GrpcVersion   int32  `json:"grpc_version,omitempty"`
		ServerVersion string `json:"server_version,omitempty"`
	}

	// AgentInfo represents all the metadata that should be known about an agent.
	AgentInfo struct {
		Version      string            `json:"version"`
		Platform     string            `json:"platform"`
		Backend      string            `json:"backend"`
		Capacity     int               `json:"capacity"`
		CustomLabels map[string]string `json:"custom_labels"`
		// Lacks tells of capabilities the agent does not have why, for users.
		Lacks map[string]string `json:"lacks,omitempty"`
	}
)

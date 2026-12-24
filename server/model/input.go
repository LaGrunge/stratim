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

package model

import "go.woodpecker-ci.org/woodpecker/v3/rpc/proto"

// InputState is what became of an input of a step.
type InputState string

const (
	// InputWaiting: the agent of the step that made its files still sends them.
	InputWaiting InputState = "waiting"
	// InputPending: it is known where its files are, the agent did not tell that
	// the step has them.
	InputPending InputState = proto.InputPending
	// InputLocal: its files are in the workspace, a step of the same workflow
	// left them there.
	InputLocal InputState = proto.InputLocal
	// InputDelivered: the step has its files.
	InputDelivered InputState = proto.InputDelivered
	// InputFailed: the step does not have its files, and does not start; the
	// Reason tells why.
	InputFailed InputState = proto.InputFailed
	// InputAbsent: there are no files, and the step starts without, as the input
	// is optional; the Reason tells why.
	InputAbsent InputState = proto.InputAbsent
)

// StepInput is an input of a step, from when its agent asks for it. OutputID
// ties it to the files of one run of the step that made them: the attempts of
// the step after it get the same. What it tells of where it is from stays when
// that is deleted.
type StepInput struct {
	ID         int64 `xorm:"pk autoincr 'id'"`
	PipelineID int64 `xorm:"NOT NULL INDEX 'pipeline_id'"`
	StepID     int64 `xorm:"NOT NULL UNIQUE(step_input) 'step_id'"`
	// Position is which of the inputs of the step it is, from 0.
	Position int    `xorm:"NOT NULL UNIQUE(step_input) 'position'"`
	Name     string `xorm:"NOT NULL VARCHAR(64) 'name'"` // of the output
	// FromWorkflow and FromStep are the names of whose output it is.
	FromWorkflow string `xorm:"TEXT 'from_workflow'"`
	FromStep     string `xorm:"TEXT 'from_step'"`
	// FromPipeline is the number of the pipeline that ran it: an earlier one, if
	// a restart took its workflow over. These are 0 if it is not known.
	FromPipeline   int64 `xorm:"NOT NULL DEFAULT 0 'from_pipeline'"`
	FromPipelineID int64 `xorm:"NOT NULL DEFAULT 0 'from_pipeline_id'"`
	FromStepID     int64 `xorm:"NOT NULL DEFAULT 0 'from_step_id'"`
	FromAttempt    int   `xorm:"NOT NULL DEFAULT 0 'from_attempt'"`
	OutputID       int64 `xorm:"NOT NULL DEFAULT 0 'output_id'"`
	// Path is the directory its files are put in, relative to the base of the
	// workspace: "" for that itself.
	Path   string     `xorm:"TEXT 'path'"`
	State  InputState `xorm:"NOT NULL VARCHAR(10) 'state'"`
	Reason string     `xorm:"TEXT 'reason'"`
	// Digest, Files and Size are those of the output.
	Digest string `xorm:"NOT NULL DEFAULT '' VARCHAR(64) 'digest'"`
	Files  int    `xorm:"NOT NULL DEFAULT 0 'files'"`
	Size   int64  `xorm:"NOT NULL DEFAULT 0 'size'"`
	// TookMS is how long the agent took to get them.
	TookMS  int64 `xorm:"NOT NULL DEFAULT 0 'took_ms'"`
	Created int64 `xorm:"NOT NULL 'created'"`
	Updated int64 `xorm:"NOT NULL 'updated'"`
}

// TableName return database table name for xorm.
func (StepInput) TableName() string { return "step_inputs" }

// InputResult is what an agent tells of an input: that the step has its files,
// or why it does not.
type InputResult struct {
	Position int
	State    InputState
	Reason   string
	TookMS   int64
}

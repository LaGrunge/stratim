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

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ForgeStatus is the status of a workflow its forge last took, or refused
// for good, as ForgeStatusValue gives it.
type ForgeStatus struct {
	WorkflowID int64  `xorm:"pk 'workflow_id'"`
	PipelineID int64  `xorm:"INDEX 'pipeline_id'"`
	Value      string `xorm:"'value'"`
}

// TableName return database table name for xorm.
func (ForgeStatus) TableName() string {
	return "forge_statuses"
}

// ToldState is the state a forge is told of a workflow, by its own and that of its
// pipeline. One that did not run is pending there until the pipeline ends, as the other
// states of a commit are not known before. Then it is canceled if the pipeline was; if
// that passed, so did what it did not need; else it is an error, as a check that is
// required must not pass for a pipeline that did not.
func ToldState(workflow, pipeline StatusValue) StatusValue {
	switch {
	case workflow != StatusSkipped && workflow != StatusBlocked:
		return workflow
	case !pipeline.IsDone():
		if workflow == StatusBlocked {
			return StatusBlocked
		}
		return StatusPending
	case pipeline == StatusKilled || pipeline == StatusCanceled:
		return StatusCanceled
	case pipeline == StatusDeclined:
		return StatusDeclined
	case pipeline == StatusSuccess && workflow == StatusSkipped:
		return StatusSuccess
	}
	return StatusError
}

// ForgeStatusValue is what decides the status a forge shows of a workflow:
// its state, see ToldState, and its status note; and for a deployment, the status of its
// pipeline, which the deployment shows. The rest of what a forge is sent
// (context, link) follows from them or does not change.
//
// The note is in the value whether the forge shows notes or not: a forge
// that shows none is sent the same status again when a note changes, which
// it takes as it took the first.
//
// The store keeps these values: changing what they are made of needs a
// migration rewriting forge_statuses.value, or every status recorded is sent
// again on the next start. A workflow without a note has the value it had
// before notes were.
func ForgeStatusValue(event WebhookEvent, workflowState, pipelineStatus StatusValue, note string) string {
	told := ToldState(workflowState, pipelineStatus)
	value := string(told)
	if workflowState == StatusSkipped && (told == StatusSuccess || told == StatusError) {
		value = "skipped " + string(pipelineStatus) // which its description names
	}
	if event == EventDeploy {
		value += " " + string(pipelineStatus)
	}
	if note = StatusNoteText(note); note != "" {
		// a digest: a note may be longer than forge_statuses.value holds
		sum := sha256.Sum256([]byte(note))
		value += " note:" + hex.EncodeToString(sum[:noteDigestBytes])
	}
	return value
}

// StatusNoteText is a status note as a forge shows it: on one line, its
// spaces collapsed; "" for a blank one.
func StatusNoteText(note string) string {
	return strings.Join(strings.Fields(note), " ")
}

// noteDigestBytes is how much of a note's digest a value keeps: enough that
// two notes of a workflow do not share it by chance.
const noteDigestBytes = 8

// ForgeStatusCandidate is a workflow whose status its forge may not have
// taken: its state and status note, the event and status of its pipeline,
// and the ForgeStatus value recorded ("" if none).
type ForgeStatusCandidate struct {
	WorkflowID     int64        `xorm:"'workflow_id'"`
	PipelineID     int64        `xorm:"'pipeline_id'"`
	State          StatusValue  `xorm:"'state'"`
	StatusNote     string       `xorm:"'status_note'"`
	PipelineEvent  WebhookEvent `xorm:"'pipeline_event'"`
	PipelineStatus StatusValue  `xorm:"'pipeline_status'"`
	Value          string       `xorm:"'value'"`
}

// Unsent tells whether the forge has not taken the current status.
func (c *ForgeStatusCandidate) Unsent() bool {
	return c.Value != ForgeStatusValue(c.PipelineEvent, c.State, c.PipelineStatus, c.StatusNote)
}

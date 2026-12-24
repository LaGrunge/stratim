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

import "slices"

// AttemptEnd is why an attempt of a workflow ended without its end.
type AttemptEnd string //	@name	AttemptEnd

// AttemptAgentLost is an attempt whose agent stopped extending its lease.
const AttemptAgentLost AttemptEnd = "agent_lost"

// MaxAttemptsLost is how many attempts of a workflow may lose their agents:
// one that takes its agent down each time does not run for ever.
const MaxAttemptsLost = 3

// RunsAgain tells that the workflow, once the attempt the task stands for
// lost its agent, is given to another one.
func (t *Task) RunsAgain() bool {
	return t.Lost+1 < MaxAttemptsLost
}

// MayRun tells that the task may be given to the agent. One that does not
// name the attempt it reports (namesAttempt) is told apart by who it is, so
// it never gets a workflow again that it held before without naming it.
func (t *Task) MayRun(agentID int64, namesAttempt bool) bool {
	return namesAttempt || !slices.Contains(t.Holders, agentID)
}

// Lacks gives those of the capabilities a workflow requires that an agent does
// not have.
func Lacks(required, capabilities []string) []string {
	var lacks []string
	for _, r := range required {
		if !slices.Contains(capabilities, r) {
			lacks = append(lacks, r)
		}
	}
	return lacks
}

// NextAttempt is the task of the attempt after the one it stands for, as
// WorkflowAttemptEnd stores it: a copy, as the task given out may be read
// still.
func (t *Task) NextAttempt(attempt int, reason AttemptEnd) *Task {
	next := *t
	next.Attempt = attempt
	if t.AgentID != 0 && !t.NamesAttempt && !slices.Contains(t.Holders, t.AgentID) {
		next.Holders = append(slices.Clone(t.Holders), t.AgentID)
	}
	if reason == AttemptAgentLost {
		next.Lost++
	}
	next.AgentID, next.NamesAttempt = 0, false
	return &next
}

// WorkflowAttempt is an attempt of a workflow that ended without its end, as
// it was then; the workflow and its steps are those of the attempt running.
type WorkflowAttempt struct {
	ID         int64          `xorm:"pk autoincr 'id'"`
	WorkflowID int64          `xorm:"NOT NULL UNIQUE(s) 'workflow_id'"`
	Attempt    int            `xorm:"NOT NULL UNIQUE(s) 'attempt'"`
	PipelineID int64          `xorm:"NOT NULL INDEX 'pipeline_id'"`
	AgentID    int64          `xorm:"NOT NULL DEFAULT 0 'agent_id'"`
	Platform   string         `xorm:"'platform'"`
	Started    int64          `xorm:"NOT NULL DEFAULT 0 'started'"`
	Finished   int64          `xorm:"NOT NULL DEFAULT 0 'finished'"`
	Reason     AttemptEnd     `xorm:"varchar(32) NOT NULL DEFAULT '' 'reason'"`
	Steps      []*StepAttempt `xorm:"json LONGTEXT 'steps'"`
}

// TableName is the table of the attempts that ended.
func (WorkflowAttempt) TableName() string {
	return "workflow_attempts"
}

// StepAttempt is a step of an attempt that ended: only those that started.
type StepAttempt struct {
	StepID int64 `json:"step_id"`
	// Attempt is the step's own, the key of its log.
	Attempt  int         `json:"attempt"`
	State    StatusValue `json:"state"`
	ExitCode int         `json:"exit_code,omitempty"`
	Error    string      `json:"error,omitempty"`
	Started  int64       `json:"started,omitempty"`
	Finished int64       `json:"finished,omitempty"`

	ImageDigest string     `json:"image_digest,omitempty"`
	After       *StepAfter `json:"after,omitempty"`
}

// LogEntryRetried is a line of the log of a step run again: the lines of its
// first attempt are LogEntry, whose table does not name one.
type LogEntryRetried struct {
	ID      int64        `xorm:"pk autoincr 'id'"`
	StepID  int64        `xorm:"NOT NULL UNIQUE(s) 'step_id'"`
	Attempt int          `xorm:"NOT NULL UNIQUE(s) 'attempt'"`
	Line    int          `xorm:"NOT NULL UNIQUE(s) 'line'"`
	Time    int64        `xorm:"'time'"`
	Data    []byte       `xorm:"LONGBLOB"`
	Created int64        `xorm:"created"`
	Type    LogEntryType `xorm:"'type'"`
}

// TableName is the table of the lines of the steps run again.
func (LogEntryRetried) TableName() string {
	return "log_entries_retried"
}

// Copyright 2021 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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

import "math"

// Different ways to handle failure states.
const (
	FailureIgnore = "ignore"
	FailureFail   = "fail"
	FailureCancel = "cancel"
)

// Step represents a process in the pipeline.
type Step struct {
	ID         int64       `json:"id"                   xorm:"pk autoincr 'id'"`
	UUID       string      `json:"uuid"                 xorm:"INDEX 'uuid'"`
	PipelineID int64       `json:"pipeline_id"          xorm:"UNIQUE(s) INDEX 'pipeline_id'"`
	PID        int         `json:"pid"                  xorm:"UNIQUE(s) 'pid'"`
	PPID       int         `json:"ppid"                 xorm:"ppid"`
	Name       string      `json:"name"                 xorm:"name"`
	State      StatusValue `json:"state"                xorm:"state"`
	Error      string      `json:"error,omitempty"      xorm:"TEXT 'error'"`
	Failure    string      `json:"-"                    xorm:"failure"`
	ExitCode   int         `json:"exit_code"            xorm:"exit_code"`
	Started    int64       `json:"started,omitempty"    xorm:"started"`
	Finished   int64       `json:"finished,omitempty"   xorm:"finished"`
	Type       StepType    `json:"type,omitempty"       xorm:"type"`
	DependsOn  []string    `json:"depends_on,omitempty" xorm:"json 'depends_on'"`
	// Finalizer is set for an on_finish step: a cancel leaves it to the
	// agent, which runs it after the other steps were stopped.
	Finalizer bool `json:"finalizer,omitempty" xorm:"NOT NULL DEFAULT false 'finalizer'"`
	// N is the place of the step, from 0, among those of its kind and name in the
	// config of its workflow, with those that did not run for their when.
	N int `json:"-" xorm:"NOT NULL DEFAULT 0 'name_n'"`
	// StallAfter is how many seconds the step may write nothing to its log
	// before the server tells it stalled: 0 is the server's default, and
	// StallNever is a detached step or service, never told stalled.
	StallAfter int64 `json:"stall_after,omitempty" xorm:"NOT NULL DEFAULT 0 'stall_after'"`
	// LogDeleted tells that its log was deleted, so that no line of it is
	// kept any more. Only StepLogForget and StepLogDeleted set it: a write of a Step
	// does not.
	LogDeleted bool `json:"-" xorm:"NOT NULL DEFAULT false 'log_deleted'"`
	// LogExpired is when the server deleted the log as it was kept for long enough,
	// in unix seconds, 0 if it did not. Only StepLogForget sets it.
	LogExpired int64 `json:"-" xorm:"NOT NULL DEFAULT 0 'log_expired'"`
	// LogKeptDays is for how many days the server kept it until then.
	LogKeptDays int `json:"-" xorm:"NOT NULL DEFAULT 0 'log_kept_days'"`
	// LogDeletedBy is the login of who deleted the log, "" if nobody did, and LogDeletedAt
	// when, in unix seconds. Only StepLogDeleted sets them. The next attempt keeps them:
	// they tell of the attempts up to LogDeletedThrough.
	LogDeletedBy string `json:"-" xorm:"varchar(255) NOT NULL DEFAULT '' 'log_deleted_by'"`
	LogDeletedAt int64  `json:"-" xorm:"INDEX NOT NULL DEFAULT 0 'log_deleted_at'"`
	// LogDeletedThrough is the last attempt whose log somebody deleted, with those of the
	// attempts before it, 0 if none. The next attempt has a log of its own: see LogGone.
	LogDeletedThrough int `json:"-" xorm:"NOT NULL DEFAULT 0 'log_deleted_through'"`
	// Attempt counts the runs of the step, from 1: what a run leaves, as its
	// log, is kept by it. It is the step's own number, not its workflow's
	// (see Workflow.Attempt): do not take one for the other. Only
	// WorkflowAttemptEnd raises it: a write of a Step does not.
	Attempt int `json:"attempt" xorm:"NOT NULL DEFAULT 1 'attempt'"`
	// ImageDigest is the digest the image the step ran in has in its registry,
	// told with the end of the step; "" if it is not known.
	ImageDigest string `json:"-" xorm:"varchar(160) NOT NULL DEFAULT '' 'image_digest'"`
	// AfterTimeout is how many seconds the `after` of the step may run, 0 if it has none.
	AfterTimeout int64 `json:"-" xorm:"NOT NULL DEFAULT 0 'after_timeout'"`
	// After is how the commands of a step with an `after` ended, and how that goes: nil
	// until they ended. The step runs until both did.
	After *StepAfter `json:"-" xorm:"json 'step_after'"`
} //	@name	Step

// CommandsEnd is when the commands of the step ended, 0 if they did not: its end, if it has
// no `after`.
func (p *Step) CommandsEnd() int64 {
	if p.After != nil {
		return p.After.CommandsFinished
	}
	return p.Finished
}

// LogGone tells that the log of the attempt of the step was deleted: no line of it is read
// or kept any more, whichever attempt is the current one and whatever is left of it.
func (s *Step) LogGone(attempt int) bool {
	return s.LogDeleted || max(attempt, 1) <= s.LogDeletedThrough
}

// StepPart is a part of a step with an `after`.
type StepPart string //	@name	StepPart

const (
	PartCommands StepPart = "commands"
	PartAfter    StepPart = "after"
)

// FailedPart is the part a step that ended did not pass for: its commands, if those did
// not. "" if it passed, or has no `after`.
func (p *Step) FailedPart() StepPart {
	switch {
	case p.After == nil || !p.State.IsFailure():
		return ""
	case p.After.CommandsState != StatusSuccess:
		return PartCommands
	default:
		return PartAfter
	}
}

// LogPart tells the lines of the part in the log of the step: those from from on, before to,
// counted from 0. Without an `after` that began, all are of the commands.
func (p *Step) LogPart(part StepPart) (from, to int) {
	split := math.MaxInt
	if p.After != nil && p.After.Started > 0 {
		split = p.After.LogFrom
	}
	if part == PartAfter {
		return split, math.MaxInt
	}
	return 0, split
}

// StepAfter is how the commands of a step ended, and what is known of its `after`.
type StepAfter struct {
	CommandsState    StatusValue `json:"commands_state"`
	CommandsExitCode int         `json:"commands_exit_code"`
	CommandsError    string      `json:"commands_error,omitempty"`
	CommandsFinished int64       `json:"commands_finished"`
	// State is running until the `after` ended.
	State    StatusValue `json:"state"`
	Started  int64       `json:"started,omitempty"`
	Finished int64       `json:"finished,omitempty"`
	ExitCode int         `json:"exit_code"`
	Error    string      `json:"error,omitempty"`
	// LogFrom is the number of its first line in the log of the step, from 0.
	LogFrom int `json:"log_from"`
}

// StallNever is the StallAfter of a step never told stalled.
const StallNever = -1

// TableName return database table name for xorm.
func (Step) TableName() string {
	return "steps"
}

// BeforeInsert has a step made without one start at its first attempt.
func (p *Step) BeforeInsert() {
	p.Attempt = max(p.Attempt, 1)
}

// Running returns true if the process state is pending or running.
func (p *Step) Running() bool {
	return p.State == StatusPending || p.State == StatusRunning
}

// Failing returns true if the process state is failed, timed out, killed or error.
func (p *Step) Failing() bool {
	return p.State.IsFailure()
}

// Daemon tells a service, or a detached step: it runs until the others ended,
// and is stopped then.
func (p *Step) Daemon() bool {
	return p.Type == StepTypeService || p.StallAfter == StallNever
}

// StepType identifies the type of step.
type StepType string //	@name	StepType

const (
	StepTypeClone    StepType = "clone"
	StepTypeService  StepType = "service"
	StepTypePlugin   StepType = "plugin"
	StepTypeCommands StepType = "commands"
	StepTypeCache    StepType = "cache"
)

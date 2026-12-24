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

import (
	"slices"
)

// Workflow represents a workflow in the pipeline.
type Workflow struct {
	ID         int64             `json:"id"                   xorm:"pk autoincr 'id'"`
	PipelineID int64             `json:"pipeline_id"          xorm:"UNIQUE(s) INDEX 'pipeline_id'"`
	PID        int               `json:"pid"                  xorm:"UNIQUE(s) 'pid'"`
	Name       string            `json:"name"                 xorm:"name"`
	State      StatusValue       `json:"state"                xorm:"INDEX 'state'"`
	Error      string            `json:"error,omitempty"      xorm:"TEXT 'error'"`
	Started    int64             `json:"started,omitempty"    xorm:"started"`
	Finished   int64             `json:"finished,omitempty"   xorm:"finished"`
	AgentID    int64             `json:"agent_id,omitempty"   xorm:"agent_id"`
	Platform   string            `json:"platform,omitempty"   xorm:"platform"`
	Environ    map[string]string `json:"environ,omitempty"    xorm:"json 'environ'"`
	DependsOn  []string          `json:"depends_on,omitempty" xorm:"json 'depends_on'"`
	AxisID     int               `json:"-"                    xorm:"axis_id"`
	// StatusNote is a short note on the workflow its forge shows with the
	// status, if it shows any (forge.Capabilities): a forge that took a
	// status is sent it again when its note changes.
	StatusNote string `json:"status_note,omitempty" xorm:"TEXT 'status_note'"`
	// SupersededBy is the number of the pipeline that restarted this workflow,
	// 0 if none did: its status is that pipeline's to tell the forge from then
	// on. It has its own writers, CreateRestart and WorkflowsSupersedeUndo.
	SupersededBy int64 `json:"superseded_by,omitempty" xorm:"NOT NULL DEFAULT 0 'superseded_by'"`
	// BuiltCommit is the commit the workflow's clone left checked out, as its
	// agent read it: for a pull request maybe a merge commit, which the
	// pipeline's Commit is not. "" is not told (no clone yet or none at all, a
	// backend that does not tell, a row or an agent from before it),
	// BuiltCommitUnknown stays. Neither is the same as another's: see
	// BuiltCode. It has its own writer, WorkflowBuiltCommit.
	BuiltCommit string `json:"-" xorm:"varchar(64) NOT NULL DEFAULT '' 'built_commit'"`
	// Attempt counts the times the workflow was given to an agent, from 1.
	// With AgentID it tells who runs it: a report of another attempt, or of
	// another agent, changes nothing. Only WorkflowAttemptEnd raises it, and
	// only WorkflowHandOut sets AgentID: a write of a Workflow does neither.
	Attempt int `json:"attempt" xorm:"NOT NULL DEFAULT 1 'attempt'"`
	// NamesAttempt tells that the agent it is given to names the attempt in
	// what it reports: a report that names none is not its. Set with AgentID.
	NamesAttempt bool `json:"-" xorm:"NOT NULL DEFAULT false 'names_attempt'"`
	// Requires are the capabilities its agent has to have, see Task.Requires.
	Requires []string `json:"-" xorm:"json 'requires'"`
	// TimeoutS is how many seconds it may run, 0 for no end; AfterS is how many more all
	// `after` of its steps have together once it was stopped, by that or by a cancel.
	TimeoutS int64 `json:"-" xorm:"NOT NULL DEFAULT 0 'timeout_s'"`
	AfterS   int64 `json:"-" xorm:"NOT NULL DEFAULT 0 'after_s'"`
	// RequeueReason is why the attempt before ended, "" for a first one.
	RequeueReason AttemptEnd `json:"requeue_reason,omitempty" xorm:"varchar(32) NOT NULL DEFAULT '' 'requeue_reason'"`

	// Restart is how it was planned to run again, nil if it was not.
	Restart *WorkflowRestart `json:"-" xorm:"json TEXT 'restart'"`

	// ReusedSteps are the steps it does not run, as they passed in a run before
	// it, which it goes on from, or had no reason to run there. They have no Step
	// rows of its own.
	ReusedSteps []*ReusedStep `json:"-" xorm:"json LONGTEXT 'reused_steps'"`

	Children []*Step `json:"children,omitempty" xorm:"-"`
}

// WorkflowRestart is how a workflow that did not pass runs again.
type WorkflowRestart struct {
	// FromStep is the first step that had to run, but for those asked for; "" if only
	// those did that run every time.
	FromStep string `json:"from_step,omitempty"`
	// Starts are the names of all it goes on from, side by side, FromStep the first.
	Starts []string `json:"starts,omitempty"`
	// WholeReason is why it runs from the start, "" if it goes on, see
	// continuation.WholeCode; Whole tells it in words, WholeOf are the names it has.
	WholeReason string   `json:"whole_reason,omitempty"`
	Whole       string   `json:"whole,omitempty"`
	WholeOf     []string `json:"whole_of,omitempty"`
	// Again are steps that passed and run again, though it goes on from another.
	Again []StepAgain `json:"again,omitempty"`
	// Mind is what the plan could not settle.
	Mind []RestartNote `json:"mind,omitempty"`
}

// StepAgain is a step that passed and runs again: asked, by the request or its config,
// files_gone, as another step needs its files, or judged, as one that did not pass may
// look at what it leaves on the machine. Why tells it in words.
type StepAgain struct {
	Step   string `json:"step"`
	Reason string `json:"reason"`
	Why    string `json:"why"`
}

// RestartNote is a note of the plan of a restart, see continuation.Note.
type RestartNote struct {
	Code string `json:"code"`
	Step string `json:"step,omitempty"`
	Text string `json:"text"`
}

// ReusedStep is a step a workflow took over from the run that ran it, however
// many went on from that since.
type ReusedStep struct {
	// Kind, Name and N name it in its workflow, see compiler.StepRef.
	Kind string `json:"kind"`
	Name string `json:"name"`
	N    int    `json:"n,omitempty"`
	// StepID and PipelineNumber are where it ran, and its log is.
	StepID         int64       `json:"step_id"`
	PipelineNumber int64       `json:"pipeline_number"`
	State          StatusValue `json:"state"`
	Started        int64       `json:"started,omitempty"`
	Finished       int64       `json:"finished,omitempty"`
	// Commit is the BuiltCommit of the workflow it ran in.
	Commit string `json:"commit,omitempty"`
	// Stage is that of the workflow run whole: the steps of one ran at once.
	Stage int `json:"stage,omitempty"`
}

// WorkflowStep is a step of a workflow, whichever run it ran in.
type WorkflowStep struct {
	// ID is that of its row, with its log and its outputs.
	ID    int64
	Name  string
	State StatusValue
	// Reused is where it ran, nil of one this workflow has itself.
	Reused *ReusedStep
}

// AllSteps are the steps of the workflow, its Children loaded: those it took over from
// a run before, and its own. Who asks what a workflow did, not what it runs, asks here.
func (p *Workflow) AllSteps() []WorkflowStep {
	steps := make([]WorkflowStep, 0, len(p.ReusedSteps)+len(p.Children))
	for _, s := range p.ReusedSteps {
		steps = append(steps, WorkflowStep{ID: s.StepID, Name: s.Name, State: s.State, Reused: s})
	}
	for _, s := range p.Children {
		steps = append(steps, WorkflowStep{ID: s.ID, Name: s.Name, State: s.State})
	}
	return steps
}

// TableName return database table name for xorm.
func (Workflow) TableName() string {
	return "workflows"
}

// BeforeInsert has a workflow made without one start at its first attempt.
func (p *Workflow) BeforeInsert() {
	p.Attempt = max(p.Attempt, 1)
}

// Running returns true if the process state is pending or running.
func (p *Workflow) Running() bool {
	return p.State == StatusPending || p.State == StatusRunning
}

// Failing returns true if the process state is failed, timed out, killed or error.
func (p *Workflow) Failing() bool {
	return p.State.IsFailure()
}

// StepsLeft tells that the workflow ended and a step of it, all loaded, did
// not: what its agent told of its steps is still being written.
func (p *Workflow) StepsLeft() bool {
	return !p.Running() && slices.ContainsFunc(p.Children, func(s *Step) bool { return s.Running() })
}

// IsThereRunningStage determine if it contains workflows running or pending to run.
// TODO: return false based on depends_on (https://github.com/woodpecker-ci/woodpecker/pull/730#discussion_r795681697)
func IsThereRunningStage(workflows []*Workflow) bool {
	for _, p := range workflows {
		if p.Running() {
			return true
		}
	}
	return false
}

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

package view

import (
	"slices"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// MaxSummaryInputs are the most inputs a summary of a pipeline tells: those of a
// step are told by the step.
const MaxSummaryInputs = 100

// StepInput is an input of a step: an output of another whose files it has before
// it starts.
type StepInput struct {
	StepID int64 `json:"step_id"`
	// Name is that of the output.
	Name string `json:"name"`
	// State is waiting while the files are still sent by the agent of the step
	// that made them, pending until the agent of this one has them, local for
	// files that are in the workspace already, delivered, failed: the step does
	// not start then, or absent: it is optional, and the step starts without.
	State string `json:"state"`
	// Reason tells why it failed or is absent.
	Reason string    `json:"reason,omitempty"`
	From   InputFrom `json:"from"`
	// Path is the directory the files are put in, relative to the base of the
	// workspace; none for that itself, or local ones.
	Path  string `json:"path,omitempty"`
	Count int    `json:"file_count"`
	Size  int64  `json:"size"`
	// SHA256 is that of the output: the same files have the same.
	SHA256 string `json:"sha256,omitempty"`
	// TookMS is how long the agent took to get the files.
	TookMS  int64  `json:"took_ms,omitempty"`
	Created string `json:"created_at"`
} //	@name	StepInput

// InputFrom is the step that made the files of an input. PipelineID,
// PipelineNumber, StepID and Attempt are left out if it did not run, or was
// deleted before they were known.
type InputFrom struct {
	PipelineID int64 `json:"pipeline_id,omitempty"`
	// PipelineNumber is that of an earlier pipeline if a restart took the workflow
	// over from it.
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Workflow       string `json:"workflow"`
	StepID         int64  `json:"step_id,omitempty"`
	Step           string `json:"step"`
	Attempt        int    `json:"attempt,omitempty"`
} //	@name	InputFrom

// InputsPage are the inputs of a step, in the order of its config.
type InputsPage struct {
	Inputs []StepInput `json:"inputs"`
} //	@name	InputsPage

// InputsOf tells of inputs.
func InputsOf(rows []*model.StepInput) []StepInput {
	inputs := make([]StepInput, 0, len(rows))
	for _, in := range rows {
		inputs = append(inputs, StepInput{
			StepID: in.StepID, Name: in.Name, State: string(in.State), Reason: in.Reason,
			From: InputFrom{
				PipelineID: in.FromPipelineID, PipelineNumber: in.FromPipeline, Workflow: in.FromWorkflow,
				StepID: in.FromStepID, Step: in.FromStep, Attempt: in.FromAttempt,
			},
			Path: in.Path, Count: in.Files, Size: in.Size, SHA256: in.Digest, TookMS: in.TookMS, Created: TimeAt(in.Created),
		})
	}
	return inputs
}

// inputRank has what a reader looks for first: a failed input is why its step did
// not start, one not there yet why it does not.
func inputRank(in *model.StepInput) int {
	switch in.State {
	case model.InputFailed:
		return 0
	case model.InputWaiting, model.InputPending:
		return 1
	}
	return 2 //nolint:mnd
}

// summaryInputs are the inputs of the steps of a pipeline that are not in the
// workspace of the step, those that failed first, then those not there yet. They
// are read only if a workflow has any.
func summaryInputs(s store.Store, p *model.Pipeline) []StepInput {
	some := false
	for _, w := range p.Workflows {
		some = some || len(w.Requires) > 0
	}
	if !some {
		return nil
	}
	rows, err := s.InputsOfPipeline(p.ID)
	if err != nil {
		log.Warn().Err(err).Int64("pipeline", p.ID).Msg("view: cannot read the inputs of the steps")
		return nil
	}
	told := make([]*model.StepInput, 0, len(rows))
	for _, in := range rows {
		if in.State != model.InputLocal {
			told = append(told, in)
		}
	}
	slices.SortStableFunc(told, func(a, b *model.StepInput) int { return inputRank(a) - inputRank(b) })
	return InputsOf(told[:min(len(told), MaxSummaryInputs)])
}

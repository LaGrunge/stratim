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

package woodpecker

import (
	"fmt"
	"net/url"
	"time"
)

const pathRestartPlan = "%s/api/v2/pipelines/%d/restart-plan"

// RestartPlanOptions are what a plan of a restart takes another way than it would by
// itself.
type RestartPlanOptions struct {
	// Run are steps to run though they passed, each by its Ref, or for all it fits
	// by its name or as workflow/step.
	Run []string
	// FromStart plans with the failed workflows run from the start; not with Run.
	FromStart bool
}

// RestartPlan tells what a restart of the failed workflows of a pipeline has to
// do, step by step: the twin of the server's view.RestartPlan.
type RestartPlan struct {
	PipelineID int64 `json:"pipeline_id"`
	// FromID and FromNumber are the pipeline it goes on from.
	FromID     int64 `json:"from_id"`
	FromNumber int64 `json:"from_number"`
	// Key is what PipelineRestartOptions.PlanKey takes, Run the steps asked to run.
	Key string   `json:"key"`
	Run []string `json:"run,omitempty"`
	// FromStart is that of the request; the restart is to be given it as well.
	FromStart bool `json:"from_start,omitempty"`
	// Workflows are those to run, Reused those taken over whole.
	Workflows []RestartPlanWorkflow `json:"workflows"`
	Reused    []ReusedView          `json:"reused,omitempty"`
	// Warnings are those of the config only about inputs, outputs and on_restart, and
	// what else the restart is warned of; ConfigWarnings are how many others it has.
	Warnings       []string `json:"warnings,omitempty"`
	ConfigWarnings int      `json:"config_warnings,omitempty"`
	// PassedIn is the restart of the pipeline that passed already, FurtherIn the canceled
	// one that got further than this one starts, to be restarted instead; nil if none.
	PassedIn  *RestartPlanPipeline `json:"passed_in,omitempty"`
	FurtherIn *RestartPlanPipeline `json:"further_in,omitempty"`
	// EstimateS is about how many seconds the restart takes, WholeS if its workflows ran
	// from the start, and WholePipelineS the whole pipeline; nil if not known.
	EstimateS      *int64 `json:"estimate_s,omitempty"`
	WholeS         *int64 `json:"whole_s,omitempty"`
	WholePipelineS *int64 `json:"whole_pipeline_s,omitempty"`
	// Next tells what a restart does now, and with which config: lines added to it do
	// not count for this pipeline.
	Next string `json:"next"`
}

// RestartPlanPipeline names a pipeline a plan tells of.
type RestartPlanPipeline struct {
	ID     int64 `json:"id"`
	Number int64 `json:"number"`
}

// RestartPlanWorkflow is the plan of a workflow, of a matrix each by itself.
type RestartPlanWorkflow struct {
	WorkflowID     int64  `json:"workflow_id,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Status         string `json:"status,omitempty"`
	Name           string `json:"name"`
	Variant        string `json:"variant,omitempty"`
	// File is the config file it is written in.
	File string `json:"file,omitempty"`
	// FromStep is the first step that has to run, WholeReason a word for why it
	// runs from the start, Whole tells it, and WholeOf are the names it has: of a
	// workflow, variables or steps.
	FromStep    string            `json:"from_step,omitempty"`
	WholeReason string            `json:"whole_reason,omitempty"`
	Whole       string            `json:"whole,omitempty"`
	WholeOf     []string          `json:"whole_of,omitempty"`
	Run         int               `json:"run"`
	Credited    int               `json:"credited"`
	Skipped     int               `json:"skipped,omitempty"`
	Steps       []RestartPlanStep `json:"steps"`
	// EstimateS is about how many seconds the steps that run take, WholeS all of
	// them, if known.
	EstimateS *int64 `json:"estimate_s,omitempty"`
	WholeS    *int64 `json:"whole_s,omitempty"`
	// Mind are what the plan cannot settle.
	Mind []RestartPlanNote `json:"mind,omitempty"`
}

// RestartPlanNote is what the plan of a workflow cannot settle: a word for it, the
// step it is about, a sentence, and what to add to the config of the step, if that is it.
type RestartPlanNote struct {
	Code string `json:"code"`
	Step string `json:"step,omitempty"`
	Text string `json:"text"`
	Add  string `json:"add,omitempty"`
	// Without are the steps before it that do not tell in the config what they leave.
	Without []string `json:"without_outputs,omitempty"`
}

// GoneOutput is an output of a step whose files are not there any more, and when they
// expired, if that is why.
type GoneOutput struct {
	Name      string    `json:"name"`
	ExpiredAt time.Time `json:"expired_at,omitzero"`
}

// RestartPlanStep is what becomes of a step, and why.
type RestartPlanStep struct {
	// Ref names the step in RestartPlanOptions: this one of its variant alone.
	Ref  string `json:"ref"`
	Name string `json:"name"`
	// Kind is clone, service, step or finalizer.
	Kind           string `json:"kind"`
	StepID         int64  `json:"step_id,omitempty"`
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Status         string `json:"status,omitempty"`
	// Action is run, credit or skip, Reason a word for why, Why tells it.
	Action        string `json:"action"`
	Reason        string `json:"reason"`
	Why           string `json:"why"`
	Of            string `json:"of,omitempty"`
	OnlyOnFailure bool   `json:"only_on_failure,omitempty"`
	// Gone is the output it makes again, of files_gone.
	Gone      *GoneOutput `json:"gone,omitempty"`
	EstimateS *int64      `json:"estimate_s,omitempty"`
}

// RestartPlan tells what a restart of the failed workflows of the pipeline with the
// id has to do, and changes nothing. It needs what PipelineRestart does.
func (c *client) RestartPlan(pipelineID int64, opt RestartPlanOptions) (*RestartPlan, error) {
	uri := fmt.Sprintf(pathRestartPlan, c.addr, pipelineID)
	query := url.Values{"run": opt.Run}
	if opt.FromStart {
		query.Set("from_start", "true")
	}
	if query := query.Encode(); query != "" {
		uri += "?" + query
	}
	out := new(RestartPlan)
	return out, c.get(uri, out)
}

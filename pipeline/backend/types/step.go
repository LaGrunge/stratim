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

package types

import (
	"maps"
	"time"
)

// Step defines a container process.
type Step struct {
	Name     string   `json:"name"`
	OrgID    int64    `json:"org_id,omitempty"`
	UUID     string   `json:"uuid"`
	Type     StepType `json:"type,omitempty"`
	Image    string   `json:"image,omitempty"`
	Pull     bool     `json:"pull,omitempty"`
	Detached bool     `json:"detach,omitempty"`
	// Timeout ends a step that is not detached when it runs longer, if set.
	Timeout time.Duration `json:"timeout,omitempty"`
	// StallAfter is how long a step that is not detached may write nothing
	// to its log before the server tells it stalled, if set; the server's
	// default otherwise. The server watches it, the agent does not.
	StallAfter     time.Duration     `json:"stall_after,omitempty"`
	Privileged     bool              `json:"privileged,omitempty"`
	WorkingDir     string            `json:"working_dir,omitempty"`
	WorkspaceBase  string            `json:"workspace_base,omitempty"`
	Environment    map[string]string `json:"environment,omitempty"`
	SecretMapping  map[string]string `json:"secret_mapping,omitempty"`
	Entrypoint     []string          `json:"entrypoint,omitempty"`
	Commands       []string          `json:"commands,omitempty"`
	ExtraHosts     []HostAlias       `json:"extra_hosts,omitempty"`
	Volumes        []string          `json:"volumes,omitempty"`
	Tmpfs          []string          `json:"tmpfs,omitempty"`
	Devices        []string          `json:"devices,omitempty"`
	Networks       []Conn            `json:"networks,omitempty"`
	DNS            []string          `json:"dns,omitempty"`
	DNSSearch      []string          `json:"dns_search,omitempty"`
	DependsOn      []string          `json:"depends_on,omitempty"`
	OnFailure      bool              `json:"on_failure,omitempty"`
	OnSuccess      bool              `json:"on_success,omitempty"`
	Failure        string            `json:"failure,omitempty"`
	AuthConfig     Auth              `json:"auth_config"`
	NetworkMode    string            `json:"network_mode,omitempty"`
	Ports          []Port            `json:"ports,omitempty"`
	BackendOptions map[string]any    `json:"backend_options,omitempty"`
	WorkflowLabels map[string]string `json:"workflow_labels,omitempty"`
	// RunOn lists the outcomes so far the step runs after (the pipeline
	// Status* values; failure covers timeout and killed, skipped is a step
	// of an earlier stage skipped). Empty, OnSuccess and OnFailure decide,
	// which the compiler sets too for agents from before RunOn.
	RunOn []string `json:"run_on,omitempty"`
	// N is the place of the step, from 0, among those of its kind and name in the
	// config, with those its when leaves out. For the server alone: the stored config of a
	// workflow does not have it.
	N int `json:"-"`
	// Checkout tells that it clones a checkout of the config, before the workflow's
	// own repository, as a step of the type clone does: the plan of a restart runs
	// both every time.
	Checkout bool `json:"checkout,omitempty"`
	// Finishes are the steps a finalizer names in its depends_on, which ended or were
	// stopped when it starts. For the server alone.
	Finishes []string `json:"-"`
	// OnRestart is what its config says of a restart, "" if nothing. For the server alone.
	OnRestart string `json:"-"`
	// WantCommit is the commit a clone step has to leave checked out, "" for any: with
	// another it fails, as the steps before it in a restart passed on this one.
	WantCommit string `json:"want_commit,omitempty"`
	// Outputs are the files of the step to keep once it ended.
	Outputs []*Output `json:"outputs,omitempty"`
	// After are the commands that run once those of the step ended, however they did.
	After *After `json:"after,omitempty"`
	// NoOutputs tells that its config says it leaves nothing for others. For the server
	// alone.
	NoOutputs bool `json:"-"`
	// Inputs are outputs of other steps whose files it has before it starts.
	Inputs []*Input `json:"inputs,omitempty"`
	// InputsDeclared tells that its config names inputs, be it none: besides them
	// it needs only what was cloned. The plan of a restart goes by it.
	InputsDeclared bool `json:"inputs_declared,omitempty"`
}

// After are commands that run in a container of their own once those of the step ended,
// were stopped or timed out, with all else that the step has. The step ends with them.
type After struct {
	Commands []string      `json:"commands"`
	Timeout  time.Duration `json:"timeout"`
	// Env is what they are told of how the step ended, beside its environment.
	Env map[string]string `json:"-"`
}

// AfterStep is the step that runs the After, nil if there is none. It is made of the step
// as that is, so that a backend finds it where the step was, and of its UUID.
func (s *Step) AfterStep() *Step {
	if s.After == nil {
		return nil
	}
	after := *s
	after.UUID += "-after"
	after.Commands, after.Timeout = s.After.Commands, s.After.Timeout
	after.Environment = maps.Clone(s.Environment)
	if after.Environment == nil {
		after.Environment = make(map[string]string)
	}
	maps.Copy(after.Environment, s.After.Env)
	after.Pull = false // the image is that the step ran in
	after.After, after.Outputs, after.Inputs, after.InputsDeclared, after.WantCommit = nil, nil, nil, false, ""
	return &after
}

// WithAfter are the step and its AfterStep, if it has one: all that a backend may have
// made for it.
func (s *Step) WithAfter() []*Step {
	if after := s.AfterStep(); after != nil {
		return []*Step{s, after}
	}
	return []*Step{s}
}

// Input is an output of another step of the pipeline.
type Input struct {
	Step   string `json:"step"`
	Output string `json:"output"`
	// Workflow is the workflow of the step, if it is another one, and Environ
	// tells which of its matrix.
	Workflow string            `json:"workflow,omitempty"`
	Environ  map[string]string `json:"environ,omitempty"`
	// Path is where the files are put, relative to the WorkspaceBase, if not
	// where they were.
	Path string `json:"path,omitempty"`
	// Dir is the workflow's working directory, relative to the WorkspaceBase.
	Dir string `json:"dir,omitempty"`
	// Optional tells that the step starts all the same if there are no files.
	Optional bool `json:"optional,omitempty"`
	// Default tells that the step names no inputs, and has this one of its workflow.
	Default bool `json:"default,omitempty"`
}

// InWorkspace tells that the files are in the workspace already: the step that
// left them there is of the same workflow.
func (i *Input) InWorkspace() bool {
	return i.Workflow == "" && i.Path == ""
}

// Output are files of a step to keep, under a name.
type Output struct {
	Name string `json:"name"`
	// Paths are globs of the files and directories, relative to the workflow's
	// working directory; one after a ! leaves out what it matches.
	Paths []string `json:"paths"`
	// Dir is that working directory, relative to the WorkspaceBase.
	Dir string `json:"dir,omitempty"`
	// FromBase tells that Paths are relative to the WorkspaceBase instead.
	FromBase bool `json:"from_base,omitempty"`
	// When is the outcome of the step they are kept after: success, failure,
	// or any if empty.
	When string `json:"when,omitempty"`
	// Keep is for how long they are kept, the server's default if 0.
	Keep time.Duration `json:"keep,omitempty"`
}

// StepType identifies the type of step.
type StepType string

const (
	StepTypeClone    StepType = "clone"
	StepTypeService  StepType = "service"
	StepTypePlugin   StepType = "plugin"
	StepTypeCommands StepType = "commands"
	StepTypeCache    StepType = "cache"
)

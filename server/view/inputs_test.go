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
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

type inputRows struct {
	store.Store
	agents []*model.Agent
	inputs []*model.StepInput
	err    error
	reads  int
	labels map[string]string
	tasks  int
}

func (r *inputRows) TaskGet(id string) (*model.Task, error) {
	r.tasks++
	return &model.Task{ID: id, Labels: r.labels}, nil
}

func (r *inputRows) AgentsConnected(int64) ([]*model.Agent, error) { r.reads++; return r.agents, r.err }

func (r *inputRows) InputsOfPipeline(int64) ([]*model.StepInput, error) {
	r.reads++
	return r.inputs, r.err
}

// A workflow no agent is able to take tells so, once it waits for nothing else.
func TestWaitingOf(t *testing.T) {
	needs := func(state model.StatusValue, dependsOn ...string) *model.Workflow {
		return &model.Workflow{ID: 2, Name: "test", State: state, DependsOn: dependsOn, Requires: []string{"inputs"}}
	}
	unable, able := &model.Agent{ID: 1, Lacks: map[string]string{"inputs": "its disk is full"}}, &model.Agent{ID: 2, Capabilities: []string{"inputs"}}
	const why = "no agent with inputs: of the 1 connected with its labels none is able to: its disk is full"
	for name, c := range map[string]struct {
		workflows []*model.Workflow
		agents    []*model.Agent
		want      string
		reads     int
	}{
		"none is able":        {[]*model.Workflow{needs(model.StatusPending)}, []*model.Agent{unable}, why, 1},
		"one is":              {[]*model.Workflow{needs(model.StatusPending)}, []*model.Agent{unable, able}, "", 1},
		"no agent at all":     {[]*model.Workflow{needs(model.StatusPending)}, nil, "", 1},
		"it runs":             {[]*model.Workflow{needs(model.StatusRunning)}, []*model.Agent{unable}, "", 0},
		"it requires nothing": {[]*model.Workflow{{ID: 2, State: model.StatusPending}}, []*model.Agent{unable}, "", 0},
		"waits for another": {
			[]*model.Workflow{{ID: 1, Name: "pkg", State: model.StatusRunning}, needs(model.StatusPending, "pkg")}, []*model.Agent{unable}, "", 0,
		},
		"the other ended": {
			[]*model.Workflow{{ID: 1, Name: "pkg", State: model.StatusSuccess}, needs(model.StatusPending, "pkg")}, []*model.Agent{unable}, why, 1,
		},
	} {
		rows := &inputRows{agents: c.agents}
		var want *Waiting
		if c.want != "" {
			want = &Waiting{Reason: WaitingNoCapableAgent, Message: c.want}
		}
		assert.Equal(t, want, waitingOf(rows, &model.Pipeline{Workflows: c.workflows}, time.Now())[2], name)
		assert.Equal(t, c.reads, rows.reads, name)
	}
	p := &model.Pipeline{Workflows: []*model.Workflow{needs(model.StatusPending)}}
	assert.Empty(t, waitingOf(&inputRows{err: errors.New("away")}, p, time.Now()), "the summary is told all the same")
	sum := newSummary(&model.Repo{}, p, pipelineInputs{waiting: map[int64]*Waiting{2: {Message: why}}}, 0)
	assert.Equal(t, why, sum.Workflows[0].Waiting.Message)
}

// Only the agents with the labels of a workflow count.
func TestWaitingOfLabels(t *testing.T) {
	p := &model.Pipeline{Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending, Requires: []string{"inputs"}}}}
	agent := func(platform string, capabilities ...string) *model.Agent {
		return &model.Agent{OrgID: model.IDNotSet, Platform: platform, Capabilities: capabilities}
	}
	for name, c := range map[string]struct {
		agents []*model.Agent
		tells  bool
		tasks  int
	}{
		"the unable one has them":  {[]*model.Agent{agent("arm64"), agent("amd64", "inputs")}, true, 1},
		"the able one has them":    {[]*model.Agent{agent("amd64"), agent("arm64", "inputs")}, false, 1},
		"none has them":            {[]*model.Agent{agent("amd64")}, false, 1},
		"all are able: not looked": {[]*model.Agent{agent("amd64", "inputs")}, false, 0},
	} {
		rows := &inputRows{agents: c.agents, labels: map[string]string{"platform": "arm64"}}
		assert.Equal(t, c.tells, waitingOf(rows, p, time.Now())[2] != nil, name)
		assert.Equal(t, c.tasks, rows.tasks, name)
	}
}

func TestSummaryInputs(t *testing.T) {
	some := &model.Pipeline{Workflows: []*model.Workflow{{}, {Requires: []string{"inputs"}}}}
	rows := &inputRows{}
	for range MaxSummaryInputs + 1 {
		rows.inputs = append(rows.inputs, &model.StepInput{
			StepID: 5, Name: "p", State: model.InputDelivered, FromWorkflow: "pkg", FromStep: "build", FromPipeline: 7, FromPipelineID: 70, FromStepID: 3, FromAttempt: 1,
			Files: 2, Size: 9, Digest: "d", TookMS: 4, Path: "src", Created: 1,
		})
	}
	got := summaryInputs(rows, some)
	assert.Len(t, got, MaxSummaryInputs)
	assert.Equal(t, StepInput{
		StepID: 5, Name: "p", State: "delivered", From: InputFrom{PipelineID: 70, PipelineNumber: 7, Workflow: "pkg", StepID: 3, Step: "build", Attempt: 1},
		Path: "src", Count: 2, Size: 9, SHA256: "d", TookMS: 4, Created: TimeAt(1),
	}, got[0])

	rows.inputs = append(rows.inputs, &model.StepInput{Name: "w", State: model.InputWaiting}, &model.StepInput{Name: "f", State: model.InputFailed})
	got = summaryInputs(rows, some)
	assert.Len(t, got, MaxSummaryInputs)
	assert.Equal(t, []string{"f", "w", "p"}, []string{got[0].Name, got[1].Name, got[2].Name}, "why a step does not start is not cut")

	rows.reads = 0
	assert.Empty(t, summaryInputs(rows, &model.Pipeline{Workflows: []*model.Workflow{{}}}))
	assert.Zero(t, rows.reads, "of a pipeline without any")
	rows.err = errors.New("away")
	assert.Empty(t, summaryInputs(rows, some))
}

// Each reason is told once, and not of more than a few.
func TestWhyNot(t *testing.T) {
	var agents []*model.Agent
	for _, why := range []string{"b", "a", "b"} {
		agents = append(agents, &model.Agent{Lacks: map[string]string{"inputs": why}})
	}
	assert.Equal(t, "a; b", whyNot([]string{"inputs"}, agents))
	assert.Equal(t, "a; b; one does not tell why", whyNot([]string{"inputs"}, append(agents, &model.Agent{})))
	for _, why := range []string{"c", "d", "e"} {
		agents = append(agents, &model.Agent{Lacks: map[string]string{"inputs": why}})
	}
	assert.Equal(t, "a; b; c; 2 more reasons", whyNot([]string{"inputs"}, agents))
}

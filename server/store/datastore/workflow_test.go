// Copyright 2022 Woodpecker Authors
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

package datastore

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestWorkflowLoad(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Pipeline), new(model.Workflow))
	defer closer()

	wf := &model.Workflow{
		PipelineID: 1,
		PID:        1,
		Name:       "woodpecker",
		Children: []*model.Step{
			{
				UUID:       "ea6d4008-8ace-4f8a-ad03-53f1756465d9",
				PipelineID: 1,
				PID:        2,
				PPID:       1,
				State:      "success",
			},
			{
				UUID:       "2bf387f7-2913-4907-814c-c9ada88707c0",
				PipelineID: 1,
				PID:        3,
				PPID:       1,
				Name:       "build",
				State:      "success",
			},
		},
	}
	assert.NoError(t, store.WorkflowsCreate([]*model.Workflow{wf}))
	workflowGet, err := store.WorkflowLoad(1)
	assert.NoError(t, err)
	assert.EqualValues(t, 1, workflowGet.PipelineID)
	assert.Equal(t, 1, workflowGet.PID)
	assert.Len(t, workflowGet.Children, 0)
}

func TestWorkflowGetTree(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Pipeline), new(model.Workflow))
	defer closer()

	wf := &model.Workflow{
		PipelineID: 1,
		PID:        1,
		Name:       "woodpecker",
		DependsOn:  []string{"lint"},
		Children: []*model.Step{
			{
				UUID:       "ea6d4008-8ace-4f8a-ad03-53f1756465d9",
				PipelineID: 1,
				PID:        2,
				PPID:       1,
				Name:       "test",
				State:      "success",
			},
			{
				UUID:       "2bf387f7-2913-4907-814c-c9ada88707c0",
				PipelineID: 1,
				PID:        3,
				PPID:       1,
				Name:       "build",
				DependsOn:  []string{"test"},
				State:      "success",
			},
		},
	}
	assert.NoError(t, store.WorkflowsCreate([]*model.Workflow{wf}))

	workflowsGet, err := store.WorkflowGetTree(&model.Pipeline{ID: 1})
	assert.NoError(t, err)
	assert.Len(t, workflowsGet, 1)
	workflowGet := workflowsGet[0]
	assert.Equal(t, "woodpecker", workflowGet.Name)
	assert.Equal(t, []string{"lint"}, workflowGet.DependsOn)
	assert.Len(t, workflowGet.Children, 2)
	assert.Equal(t, 2, workflowGet.Children[0].PID)
	assert.Equal(t, 3, workflowGet.Children[1].PID)
	assert.Equal(t, []string{"test"}, workflowGet.Children[1].DependsOn)
}

func TestWorkflowUpdate(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Pipeline), new(model.Workflow))
	defer closer()

	wf := &model.Workflow{
		PipelineID: 1,
		PID:        1,
		Name:       "woodpecker",
		State:      "pending",
	}
	assert.NoError(t, store.WorkflowsCreate([]*model.Workflow{wf}))
	workflowGet, err := store.WorkflowLoad(1)
	assert.NoError(t, err)

	assert.Equal(t, model.StatusValue("pending"), workflowGet.State)

	wf.State = "success"

	assert.NoError(t, store.WorkflowUpdate(wf))
	workflowGet, err = store.WorkflowLoad(1)
	assert.NoError(t, err)
	assert.Equal(t, model.StatusValue("success"), workflowGet.State)
}

func TestWorkflowBuiltCommit(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Pipeline), new(model.Workflow))
	defer closer()

	const unknown = model.BuiltCommitUnknown
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 40)
	pid := 0
	create := func(commit string) *model.Workflow {
		pid++
		wf := &model.Workflow{PipelineID: 1, PID: pid, State: model.StatusRunning, BuiltCommit: commit}
		assert.NoError(t, store.WorkflowsCreate([]*model.Workflow{wf}))
		return wf
	}
	stored := func(id int64) string {
		got, err := store.WorkflowLoad(id)
		assert.NoError(t, err)
		return got.BuiltCommit
	}
	other := create("")
	for _, c := range []struct {
		name, stored, commit string
		first                bool
		want                 string
	}{
		{"told", "", a, true, a},
		{"told again", a, a, true, a},
		{"told again, the step ended", a, a, false, a},
		{"another commit", a, b, true, unknown},
		{"another commit, the step ended", a, b, false, unknown},
		{"not read", "", unknown, true, unknown},
		{"told, then not read", a, unknown, true, unknown},
		{"none told", "", "", true, ""},
		{"told, then none", a, "", true, unknown},
		{"told, then none, the step ended", a, "", false, unknown},
		{"none told, then one, the step ended", "", a, false, unknown},
		{"none told twice, the step ended", "", "", false, unknown},
		{"unknown stays", unknown, a, true, unknown},
		{"unknown stays, the step ended", unknown, a, false, unknown},
		{"unknown stays, none told", unknown, "", true, unknown},
	} {
		wf := create(c.stored)
		assert.NoError(t, store.WorkflowBuiltCommit(wf.ID, 1, c.commit, c.first), c.name)
		assert.Equal(t, c.want, stored(wf.ID), c.name)
	}
	assert.Empty(t, stored(other.ID), "the others are not written")

	// a copy read before does not clear it
	wf := create("")
	assert.NoError(t, store.WorkflowBuiltCommit(wf.ID, 1, a, true))
	assert.NoError(t, store.WorkflowUpdate(wf))
	assert.Equal(t, a, stored(wf.ID))
}

// What a workflow took over of its run before is stored with it.
func TestWorkflowReusedSteps(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Pipeline), new(model.Workflow))
	defer closer()

	plain := &model.Workflow{PipelineID: 1, PID: 1, Name: "lint"}
	went := &model.Workflow{PipelineID: 1, PID: 2, Name: "pkg", WorkspaceKey: "wp_01jf", WorkspaceKept: true, ReusedSteps: []*model.ReusedStep{
		{Kind: "clone", Name: "clone", StepID: 7, PipelineNumber: 3, State: model.StatusSuccess, Started: 10, Finished: 20},
		{Kind: "step", Name: "сборка", N: 1, StepID: 8, PipelineNumber: 3, State: model.StatusSkipped},
	}}
	assert.NoError(t, store.WorkflowsCreate([]*model.Workflow{plain, went}))
	stored, err := store.WorkflowLoad(went.ID)
	assert.NoError(t, err)
	assert.Equal(t, "wp_01jf", stored.WorkspaceKey)
	assert.True(t, stored.WorkspaceKept)
	assert.Equal(t, went.ReusedSteps, stored.ReusedSteps)
	stored, err = store.WorkflowLoad(plain.ID)
	assert.NoError(t, err)
	assert.Empty(t, stored.WorkspaceKey)
	assert.False(t, stored.WorkspaceKept)
	assert.Empty(t, stored.ReusedSteps)
}

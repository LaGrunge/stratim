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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// The third try of a pipeline tells of those before it: how they ended, from which
// steps it goes on and what that saves, not of a restart beside them.
func TestRestartOf(t *testing.T) {
	s := datastore.NewTestStore(t)
	require.NoError(t, s.CreateRepo(&model.Repo{UserID: 1, ForgeRemoteID: "r", Owner: "o", Name: "r", FullName: "o/r", IsActive: true}))
	make := func(p *model.Pipeline, steps ...*model.Step) *model.Pipeline {
		t.Helper()
		p.RepoID, p.Commit, p.Event = 1, "aaaa", model.EventPush
		require.NoError(t, s.CreatePipeline(p))
		w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "pkg", State: p.Status}
		for i, step := range steps {
			step.PipelineID, step.PID, step.PPID, step.UUID = p.ID, i+2, 1, p.Message+step.Name
		}
		w.Children = steps
		require.NoError(t, s.WorkflowsCreate([]*model.Workflow{w}))
		return p
	}
	failed := func(name string) *model.Step {
		return &model.Step{Name: name, State: model.StatusFailure, Failure: model.FailureFail, Error: "exit 1"}
	}
	restart := func(of *model.Pipeline, status model.StatusValue, message string) *model.Pipeline {
		return &model.Pipeline{Status: status, Parent: of.Number, FirstNumber: 1, PartialRestart: true, Message: message}
	}
	first := make(&model.Pipeline{Status: model.StatusFailure, Started: 100, Finished: 200, Message: "1"}, &model.Step{Name: "build", State: model.StatusSuccess}, failed("mtr"))
	beside := make(restart(first, model.StatusCanceled, "2"))
	second := make(restart(first, model.StatusFailure, "3"), failed("mtr"))
	third := make(restart(second, model.StatusRunning, "4"), &model.Step{Name: "mtr", State: model.StatusRunning})

	none, err := restartOf(s, first)
	require.NoError(t, err)
	assert.Nil(t, none)

	credited := func(name string, stage int, started, finished int64) *model.ReusedStep {
		return &model.ReusedStep{Name: name, State: "success", Stage: stage, Started: started, Finished: finished, PipelineNumber: 1}
	}
	skipped := credited("late", 3, 0, 0)
	skipped.State = model.StatusSkipped
	third.Workflows = []*model.Workflow{
		{Name: "pkg", Restart: &model.WorkflowRestart{FromStep: "mtr", Starts: []string{"mtr", "perf"}}, ReusedSteps: []*model.ReusedStep{
			credited("smoke", 1, 220, 250), credited("build", 1, 10, 30), credited("unit", 2, 60, 70), skipped,
		}},
		{Name: "rpm", Restart: &model.WorkflowRestart{FromStep: "mtr", Starts: []string{"mtr"}}, ReusedSteps: []*model.ReusedStep{credited("build", 1, 10, 40)}},
		{Name: "deb", Restart: &model.WorkflowRestart{FromStep: "clone", WholeReason: "undeclared"}},
	}
	assert.Equal(t, 4, stepsCredited(third.Workflows))
	r, err := restartOf(s, third)
	require.NoError(t, err)
	assert.Equal(t, 3, r.TriesTotal)
	require.Len(t, r.Tries, 3)
	for i, want := range []*model.Pipeline{first, second, third} {
		assert.Equal(t, want.ID, r.Tries[i].ID)
		assert.Equal(t, string(want.Status), r.Tries[i].Status)
		assert.NotEqual(t, beside.ID, r.Tries[i].ID)
	}
	require.Len(t, r.Tries[0].FailedSteps, 1)
	assert.Equal(t, "mtr", r.Tries[0].FailedSteps[0].Name)
	assert.Empty(t, r.Tries[0].FailedSteps[0].Error)
	assert.Empty(t, r.Tries[2].FailedSteps)
	assert.Equal(t, []string{"mtr", "perf"}, r.FromSteps)
	assert.EqualValues(t, 40, r.SavedS, "of pkg: smoke, beside build in another run, and unit")

	// of more the newest are told
	last := third
	for i := range 9 {
		last = make(restart(last, model.StatusFailure, fmt.Sprint(5+i)), failed("mtr"))
	}
	r, err = restartOf(s, last)
	require.NoError(t, err)
	assert.Equal(t, 12, r.TriesTotal)
	require.Len(t, r.Tries, MaxRestartTries)
	assert.Equal(t, last.ID, r.Tries[MaxRestartTries-1].ID)
	assert.Equal(t, third.ID, r.Tries[0].ID)

	// one that ran whole starts anew
	whole := make(&model.Pipeline{Status: model.StatusFailure, Parent: first.Number, FirstNumber: 1, Message: "whole"}, failed("mtr"))
	r, err = restartOf(s, make(restart(whole, model.StatusRunning, "of whole")))
	require.NoError(t, err)
	assert.Equal(t, 2, r.TriesTotal)
	assert.Equal(t, whole.ID, r.Tries[0].ID)
	assert.False(t, r.EarlierDeleted)

	// one in the middle is not there any more: what it went on from is not known
	ids := func(p *model.Pipeline) (ids []int64, deleted bool) {
		t.Helper()
		r, err := restartOf(s, p)
		require.NoError(t, err)
		for _, try := range r.Tries {
			ids = append(ids, try.ID)
		}
		return ids, r.EarlierDeleted
	}
	told, deleted := ids(third)
	assert.Equal(t, []int64{first.ID, second.ID, third.ID}, told)
	assert.False(t, deleted)
	require.NoError(t, s.DeletePipeline(second))
	told, deleted = ids(third)
	assert.Equal(t, []int64{third.ID}, told)
	assert.True(t, deleted)
	told, deleted = ids(last)
	assert.Equal(t, []int64{third.ID, third.ID + 1}, told[:2])
	assert.True(t, deleted)
}

// A workflow taken over tells whether the pipeline it ran in is still there.
func TestGoneOf(t *testing.T) {
	s := datastore.NewTestStore(t)
	require.NoError(t, s.CreateRepo(&model.Repo{UserID: 1, ForgeRemoteID: "r", Owner: "o", Name: "r", FullName: "o/r", IsActive: true}))
	var made []*model.Pipeline
	for range 2 {
		p := &model.Pipeline{RepoID: 1, Commit: "aaaa", Event: model.EventPush, Status: model.StatusFailure}
		require.NoError(t, s.CreatePipeline(p))
		made = append(made, p)
	}
	p := &model.Pipeline{RepoID: 1, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "deb", PipelineNumber: made[0].Number},
		nil,
		{Name: "rpm", PipelineNumber: made[1].Number},
		{Name: "docs", PipelineNumber: made[1].Number},
		{Name: "new"},
	}}
	assert.Empty(t, goneOf(s, p))
	assert.Nil(t, goneOf(s, &model.Pipeline{RepoID: 1}))

	require.NoError(t, s.DeletePipeline(made[0]))
	gone := goneOf(s, p)
	assert.Equal(t, map[int64]bool{made[0].Number: true}, gone)

	var told []bool
	for _, r := range newSummary(&model.Repo{ID: 1}, p, pipelineInputs{gone: gone}, 0).Reused {
		told = append(told, r.PipelineDeleted)
	}
	assert.Equal(t, []bool{true, false, false, false}, told)
}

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

	// one in the middle is not there any more: those before it are told all the same
	ids := func(p *model.Pipeline) (ids []int64) {
		t.Helper()
		r, err := restartOf(s, p)
		require.NoError(t, err)
		for _, try := range r.Tries {
			ids = append(ids, try.ID)
		}
		assert.Equal(t, len(ids), r.TriesTotal)
		return ids
	}
	beside.CancelInfo = &model.CancelInfo{CanceledByUser: "u"}
	require.NoError(t, s.UpdatePipeline(beside))
	other := make(&model.Pipeline{Status: model.StatusFailure, Message: "other"}, failed("mtr"))
	again := make(&model.Pipeline{
		Status: model.StatusFailure, Parent: other.Number, FirstNumber: other.Number, PartialRestart: true, Message: "again",
	}, failed("mtr"))
	more := make(restart(second, model.StatusFailure, "more"), failed("mtr"))
	next := make(restart(more, model.StatusFailure, "next"), failed("mtr"))
	require.NoError(t, s.DeletePipeline(more))
	require.NoError(t, s.DeletePipeline(second))
	assert.Equal(t, []int64{first.ID, third.ID}, ids(third))
	r, err = restartOf(s, next)
	require.NoError(t, err)
	assert.Equal(t, 12, r.TriesTotal)
	for _, try := range r.Tries {
		assert.NotContains(t, []int64{other.ID, again.ID}, try.ID, "of the same commit, but no try of this")
	}
	require.NoError(t, s.DeletePipeline(first))
	assert.Equal(t, []int64{third.ID}, ids(third))
	assert.Equal(t, []int64{third.ID + 1, third.ID + 2}, ids(last)[1:3])
}

// What a deleted pipeline went on from is told only if that is known.
func TestWentOnFrom(t *testing.T) {
	red, green := model.StatusFailure, model.StatusSuccess
	whole := func(number int64, status model.StatusValue) *model.Pipeline {
		return &model.Pipeline{Number: number, Status: status, Parent: 1, FirstNumber: 1}
	}
	part := func(number, parent int64, status model.StatusValue) *model.Pipeline {
		return &model.Pipeline{Number: number, Status: status, Parent: parent, FirstNumber: 1, PartialRestart: true}
	}
	first := &model.Pipeline{Number: 1, Status: red}
	canceled := part(3, 1, model.StatusCanceled)
	canceled.CancelInfo = &model.CancelInfo{CanceledByUser: "u"}
	for name, tt := range map[string]struct {
		restart *model.Pipeline
		chain   []*model.Pipeline
		want    int64
	}{
		"it is there":                       {part(4, 2, red), []*model.Pipeline{whole(3, green), part(2, 1, red), first}, 2},
		"a whole restart since that passed": {part(4, 2, red), []*model.Pipeline{whole(3, green), first}, 1},
		"one before it that passed":         {part(5, 4, red), []*model.Pipeline{whole(3, green), part(2, 1, red), first}, 2},
		"a canceled one before it":          {part(5, 4, red), []*model.Pipeline{canceled, part(2, 1, red), first}, 2},
		"a whole restart before it":         {part(5, 4, red), []*model.Pipeline{whole(3, red), part(2, 1, red), first}, 0},
		"the first":                         {part(3, 1, red), []*model.Pipeline{part(2, 1, red)}, 0},
		"none is left":                      {part(3, 2, red), nil, 0},
	} {
		got := wentOnFrom(append([]*model.Pipeline{tt.restart}, tt.chain...), tt.restart)
		if tt.want == 0 {
			assert.Nil(t, got, name)
		} else if assert.NotNil(t, got, name) {
			assert.Equal(t, tt.want, got.Number, name)
		}
	}
}

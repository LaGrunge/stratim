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

package restarts

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// rows are a store of the pipelines of one commit, oldest first, and of their
// workflows.
type rows struct {
	pipelines []*model.Pipeline
	finds     int
}

func (r *rows) PipelineFind(_ int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	r.finds++
	var found []*model.Pipeline
	for _, p := range slices.Backward(r.pipelines) {
		if p.ID > q.After && (q.Before == 0 || p.ID < q.Before) && (q.Limit == 0 || len(found) < q.Limit) && (q.IDs == nil || slices.Contains(q.IDs, p.ID)) {
			if q.Bare {
				p = &model.Pipeline{ID: p.ID, Number: p.Number, PartialRestart: p.PartialRestart}
			}
			found = append(found, p)
		}
	}
	return found, nil
}

func (r *rows) WorkflowsByID(ids ...int64) (map[int64]*model.Workflow, error) {
	byID := make(map[int64]*model.Workflow)
	for _, p := range r.pipelines {
		for _, w := range p.Workflows {
			for _, id := range ids {
				if w.ID == id {
					byID[id] = w
				}
			}
		}
	}
	return byID, nil
}

func (r *rows) WorkflowList(p *model.Pipeline) ([]*model.Workflow, error) { return p.Workflows, nil }

func wf(id int64, state model.StatusValue, supersededBy int64) *model.Workflow {
	return &model.Workflow{ID: id, Name: string(rune('a' + id%10)), State: state, SupersededBy: supersededBy}
}

func taken(from int64, w *model.Workflow) *model.ReusedWorkflow {
	return &model.ReusedWorkflow{Name: w.Name, WorkflowID: w.ID, PipelineNumber: from, State: w.State}
}

// chain is #1, whose a failed and was restarted in #2, and whose b failed since
// and was restarted, with the red a of #2, in #3.
func chain() (*rows, *model.Pipeline, *model.Pipeline, *model.Pipeline) {
	a, b := wf(10, model.StatusFailure, 2), wf(11, model.StatusFailure, 3)
	first := &model.Pipeline{ID: 101, Number: 1, Status: model.StatusFailure, Workflows: []*model.Workflow{a, b, wf(12, model.StatusSuccess, 0)}}
	second := &model.Pipeline{
		ID: 102, Number: 2, Parent: 1, PartialRestart: true, Status: model.StatusFailure,
		Workflows: []*model.Workflow{wf(20, model.StatusFailure, 3)}, ReusedWorkflows: []*model.ReusedWorkflow{taken(1, b)},
	}
	third := &model.Pipeline{
		ID: 103, Number: 3, Parent: 2, PartialRestart: true, Status: model.StatusRunning,
		Workflows: []*model.Workflow{wf(30, model.StatusRunning, 0), wf(31, model.StatusRunning, 0)},
	}
	return &rows{pipelines: []*model.Pipeline{first, second, third}}, first, second, third
}

func TestRead(t *testing.T) {
	r, first, second, third := chain()
	states, err := Read(r, first, second, third)
	require.NoError(t, err)
	assert.Equal(t, 2, r.finds, "all of the commit, and the restarts among them")
	assert.Equal(t, map[int64]int64{10: 2, 11: 3}, states[101].In)
	assert.Equal(t, map[int64]int64{20: 3, 11: 3}, states[102].In)
	assert.Equal(t, []*model.Pipeline{third, third, nil}, []*model.Pipeline{states[101].By, states[102].By, states[103].By}, "the end of the chain")

	// a workflow that passed, told to run still
	stale := *first
	stale.Workflows = append(slices.Clone(first.Workflows[:2]), &model.Workflow{ID: 12, State: model.StatusRunning})
	states, err = Read(r, &stale)
	require.NoError(t, err)
	assert.Equal(t, third, states[101].By)

	first.Status = model.StatusRunning
	states, err = Read(r, first)
	require.NoError(t, err)
	assert.Nil(t, states[101].By, "it runs on")

	// canceled, the third counts no more: b waits to be restarted
	first.Status = model.StatusFailure
	third.Status, third.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "ann"}
	states, err = Read(r, first, second)
	require.NoError(t, err)
	assert.Equal(t, map[int64]int64{10: 2}, states[101].In)
	assert.Nil(t, states[101].By)
	assert.Empty(t, states[102].In)

	third.CancelInfo = &model.CancelInfo{CanceledByStep: "lint"}
	states, err = Read(r, second)
	require.NoError(t, err)
	assert.Equal(t, third, states[102].By, "it ended red by itself")

	// one that failed and nobody restarted
	r, first, second, _ = chain()
	first.Workflows[1].SupersededBy = 0
	states, err = Read(r, first, second)
	require.NoError(t, err)
	assert.Nil(t, states[101].By)
	assert.Nil(t, states[102].By)

	// one with nothing failed reads nothing
	r = &rows{}
	states, err = Read(r, &model.Pipeline{ID: 1, Status: model.StatusSuccess, Workflows: []*model.Workflow{wf(1, model.StatusSuccess, 0)}})
	require.NoError(t, err)
	assert.Empty(t, states)
	assert.Zero(t, r.finds)
}

// The state of a workflow taken over is that of its row.
func TestReadTakenOver(t *testing.T) {
	r, first, second, _ := chain()
	second.Status, second.ReusedWorkflows[0].State = model.StatusRunning, model.StatusRunning
	first.Workflows[1].SupersededBy = 0
	states, err := Read(r, second)
	require.NoError(t, err)
	assert.Equal(t, model.StatusFailure, states[102].Reused[0].State)
	assert.Equal(t, model.StatusRunning, second.ReusedWorkflows[0].State, "not changed")
}

func TestRestartCounts(t *testing.T) {
	for _, tt := range []struct {
		p    model.Pipeline
		want bool
	}{
		{model.Pipeline{Status: model.StatusRunning}, true},
		{model.Pipeline{Status: model.StatusError}, true},
		{model.Pipeline{Status: model.StatusError, Errors: []*errors.PipelineError{{IsWarning: true}}}, true},
		{model.Pipeline{Status: model.StatusError, Errors: []*errors.PipelineError{{Message: "no config"}}}, false},
		{model.Pipeline{Status: model.StatusError, Errors: []*errors.PipelineError{{Message: "lost"}}, Workflows: []*model.Workflow{{State: model.StatusError}}}, false},
		{model.Pipeline{Status: model.StatusError, Errors: []*errors.PipelineError{{Message: "lost"}}, Workflows: []*model.Workflow{{State: model.StatusError}, {State: model.StatusSuccess, Started: 1}}}, true},
		{model.Pipeline{Status: model.StatusKilled, CancelInfo: &model.CancelInfo{SupersededBy: 4}}, false},
		{model.Pipeline{Status: model.StatusKilled, CancelInfo: &model.CancelInfo{CanceledByStep: "lint"}}, true},
	} {
		assert.Equal(t, tt.want, tt.p.RestartCounts(), "%+v", tt.p)
	}
}

func TestAnnotate(t *testing.T) {
	r, first, _, third := chain()
	Annotate(r, first)
	assert.Nil(t, first.Restarted, "it ended: all of it can be restarted")
	first.Status = model.StatusRunning
	Annotate(r, first)
	assert.Equal(t, map[int64]int64{10: 2, 11: 3}, first.Restarted)
	third.Status, third.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "ann"}
	Annotate(r, first)
	assert.Equal(t, map[int64]int64{10: 2}, first.Restarted)
}

// Of a commit with more pipelines than are read at once, none is taken for
// deleted.
func TestLaterOfMany(t *testing.T) {
	first := &model.Pipeline{ID: 1, Number: 1, Status: model.StatusFailure, Workflows: []*model.Workflow{wf(10, model.StatusFailure, 3)}}
	other := &model.Pipeline{ID: 2, Number: 2, Status: model.StatusFailure}
	second := &model.Pipeline{ID: 3, Number: 3, Parent: 1, PartialRestart: true, Status: model.StatusFailure}
	r := &rows{pipelines: []*model.Pipeline{first, other, second}}
	for id := int64(4); id < commitPage+100; id++ {
		r.pipelines = append(r.pipelines, &model.Pipeline{ID: id, Number: id, Status: model.StatusSuccess})
	}
	ofOther := &model.Pipeline{ID: 9000, Number: 9000, Parent: 2, PartialRestart: true, Status: model.StatusRunning}
	third := &model.Pipeline{ID: 9001, Number: 9001, Parent: 3, PartialRestart: true, Status: model.StatusRunning}
	r.pipelines = append(r.pipelines, ofOther, third)
	later, unplaced, err := Later(r, first, []int64{3})
	require.NoError(t, err)
	assert.Equal(t, []*model.Pipeline{second, third}, later)
	assert.Empty(t, unplaced)
}

// What a restart not ended may be of: #1, whose restart #2 was deleted.
func TestLaterUnplaced(t *testing.T) {
	first := &model.Pipeline{ID: 1, Number: 1, Status: model.StatusFailure, DeployTo: "a", Workflows: []*model.Workflow{wf(10, model.StatusFailure, 2)}}
	restart := func(number, parent int64, deployTo string, ran ...int64) *model.Pipeline {
		p := &model.Pipeline{ID: number, Number: number, Parent: parent, PartialRestart: true, DeployTo: deployTo, Status: model.StatusRunning}
		for _, n := range ran {
			p.ReusedWorkflows = append(p.ReusedWorkflows, &model.ReusedWorkflow{Name: "x", PipelineNumber: n})
		}
		return p
	}
	push := func(number int64) *model.Pipeline {
		return &model.Pipeline{ID: number, Number: number, DeployTo: "a", Status: model.StatusFailure}
	}
	for _, tt := range []struct {
		name            string
		made            []*model.Pipeline
		later, unplaced []int64
	}{
		{"made out of the one deleted", []*model.Pipeline{restart(4, 2, "a")}, []int64{4}, nil},
		{"made out of another deleted", []*model.Pipeline{restart(4, 3, "a")}, nil, []int64{4}},
		{"it deploys to another place", []*model.Pipeline{restart(4, 3, "b")}, nil, nil},
		{"made out of another run", []*model.Pipeline{push(3), restart(4, 3, "a")}, nil, nil},
		{"made out of a restart of another run", []*model.Pipeline{push(3), restart(4, 3, "a"), restart(5, 4, "a")}, nil, nil},
		{"it took over from another run", []*model.Pipeline{push(3), restart(5, 4, "a", 3)}, nil, nil},
		{"it took over from a restart of another run", []*model.Pipeline{push(3), restart(4, 3, "a"), restart(6, 5, "a", 4)}, nil, nil},
		{"it took over from one not placed", []*model.Pipeline{restart(4, 3, "a"), restart(6, 5, "a", 4)}, nil, []int64{4, 6}},
		{"made out of one not placed", []*model.Pipeline{restart(4, 3, "a"), restart(5, 4, "a")}, nil, []int64{4, 5}},
		{"it took over from one before", []*model.Pipeline{restart(4, 3, "a", 0)}, nil, []int64{4}},
	} {
		later, unplaced, err := Later(&rows{pipelines: append([]*model.Pipeline{first}, tt.made...)}, first, []int64{2})
		require.NoError(t, err, tt.name)
		numbers := func(ps []*model.Pipeline) (n []int64) {
			for _, p := range ps {
				n = append(n, p.Number)
			}
			return n
		}
		assert.Equal(t, tt.later, numbers(later), tt.name)
		assert.Equal(t, tt.unplaced, numbers(unplaced), tt.name)
	}
}

// One made out of a restart that is placed only by the workflows of another is
// placed with it.
func TestLaterPlacedWithItsParent(t *testing.T) {
	first := &model.Pipeline{ID: 1, Number: 1, Status: model.StatusFailure, Workflows: []*model.Workflow{wf(10, model.StatusFailure, 2), wf(11, model.StatusFailure, 3)}}
	// #3 of the chain ran one again that #4, deleted since, restarted
	third := &model.Pipeline{ID: 3, Number: 3, Parent: 1, PartialRestart: true, Status: model.StatusFailure, Workflows: []*model.Workflow{wf(30, model.StatusFailure, 4)}}
	fifth := &model.Pipeline{ID: 5, Number: 5, Parent: 4, PartialRestart: true, Status: model.StatusFailure}
	sixth := &model.Pipeline{ID: 6, Number: 6, Parent: 5, PartialRestart: true, Status: model.StatusRunning}
	later, unplaced, err := Later(&rows{pipelines: []*model.Pipeline{first, third, fifth, sixth}}, first, []int64{2, 3})
	require.NoError(t, err)
	assert.Equal(t, []*model.Pipeline{third, fifth, sixth}, later)
	assert.Empty(t, unplaced)
}

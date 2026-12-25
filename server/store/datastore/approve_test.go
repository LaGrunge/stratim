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

package datastore

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// dropWorkflows deletes the workflows of a pipeline, as an approval does.
func dropWorkflows(t *testing.T, store *storage, p *model.Pipeline) {
	t.Helper()
	sess := store.engine.NewSession()
	defer sess.Close()
	require.NoError(t, store.workflowsDelete(sess, p.ID))
}

func newHeldStore(t *testing.T) *storage {
	t.Helper()
	store, closer := newTestStore(t, new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.LogEntry), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried),
		new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	t.Cleanup(closer)
	createTestRepo(t, store)
	return store
}

// held is a pipeline that waits for an approval, with a workflow of a step.
func held(t *testing.T, store *storage, number int64) *model.Pipeline {
	t.Helper()
	p := &model.Pipeline{
		RepoID: 1, Number: number, Status: model.StatusBlocked,
		Approval: &model.PipelineApproval{RequiredFor: model.RequireApprovalForks, Level: model.SettingsRepo},
	}
	require.NoError(t, store.CreatePipeline(p))
	require.NoError(t, store.WorkflowsCreate(workflowOf(p, "held", model.StatusBlocked)))
	return p
}

func workflowOf(p *model.Pipeline, name string, state model.StatusValue) []*model.Workflow {
	return []*model.Workflow{{PipelineID: p.ID, PID: 1, Name: name, State: state, Children: []*model.Step{
		{PipelineID: p.ID, PID: 2, PPID: 1, Name: "test", UUID: fmt.Sprintf("%s-%d", name, p.ID), State: state},
	}}}
}

func TestPipelineApprove(t *testing.T) {
	store := newHeldStore(t)
	p := held(t, store, 1)

	approved := *p
	approved.Status, approved.Reviewer, approved.Reviewed, approved.Branch = model.StatusPending, "anna", 7, "stale"
	won, err := store.PipelineApprove(&approved, workflowOf(p, "built", model.StatusPending))
	require.NoError(t, err)
	assert.True(t, won)

	got, err := store.GetPipeline(p.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatusPending, got.Status)
	assert.Equal(t, "anna", got.Reviewer)
	assert.EqualValues(t, 7, got.Reviewed)
	assert.Empty(t, got.Branch, "what an approval does not change stays")
	assert.Equal(t, p.Approval, got.Approval, "why it waited is kept")
	tree, err := store.WorkflowGetTree(got)
	require.NoError(t, err)
	require.Len(t, tree, 1)
	assert.Equal(t, "built", tree[0].Name)
	require.Len(t, tree[0].Children, 1)
	assert.Equal(t, model.StatusPending, tree[0].Children[0].State)

	// too late
	declined := *p
	declined.Status, declined.Reviewer = model.StatusDeclined, "bert"
	won, err = store.PipelineDecline(&declined)
	require.NoError(t, err)
	assert.False(t, won)
	won, err = store.PipelineApprove(&approved, workflowOf(p, "again", model.StatusPending))
	require.NoError(t, err)
	assert.False(t, won)
	tree, err = store.WorkflowGetTree(got)
	require.NoError(t, err)
	require.Len(t, tree, 1)
	assert.Equal(t, "built", tree[0].Name, "its workflows stay")
	assert.Equal(t, model.StatusPending, tree[0].State)
}

func TestPipelineDecline(t *testing.T) {
	store := newHeldStore(t)
	p, other := held(t, store, 1), held(t, store, 2)

	declined := *p
	declined.Status, declined.Reviewer, declined.Reviewed = model.StatusDeclined, "bert", 9
	won, err := store.PipelineDecline(&declined)
	require.NoError(t, err)
	assert.True(t, won)

	for id, want := range map[int64]model.StatusValue{p.ID: model.StatusDeclined, other.ID: model.StatusBlocked} {
		got, err := store.GetPipeline(id)
		require.NoError(t, err)
		assert.Equal(t, want, got.Status)
		tree, err := store.WorkflowGetTree(got)
		require.NoError(t, err)
		require.Len(t, tree, 1)
		assert.Equal(t, want, tree[0].State)
		assert.Equal(t, want, tree[0].Children[0].State)
	}
}

// Of approvals, declines and a cancel at once one wins, and what is stored is
// what it wrote.
func TestDecideHeldAtOnce(t *testing.T) {
	store := newHeldStore(t)
	for number := range int64(8) {
		p := held(t, store, number+1)
		var wins atomic.Int32
		var winner atomic.Value
		var all sync.WaitGroup
		for i := range 5 {
			all.Go(func() {
				mine := *p
				mine.Reviewer = fmt.Sprintf("user-%d", i)
				var won bool
				var err error
				switch {
				case i == 4:
					mine.Status, mine.CancelInfo, mine.Reviewer = model.StatusCanceled, &model.CancelInfo{CanceledByUser: "carl"}, ""
					won, err = store.PipelineCancel(&mine)
				case i%2 == 0:
					mine.Status = model.StatusPending
					won, err = store.PipelineApprove(&mine, workflowOf(p, fmt.Sprintf("by-%d", i), model.StatusPending))
				default:
					mine.Status = model.StatusDeclined
					won, err = store.PipelineDecline(&mine)
				}
				assert.NoError(t, err)
				if won {
					// a cancel may win after an approval: it cancels what was to run
					if wins.Add(1); mine.CancelInfo == nil {
						winner.Store(&mine)
					}
				}
			})
		}
		all.Wait()
		got, err := store.GetPipeline(p.ID)
		require.NoError(t, err)
		if w, ok := winner.Load().(*model.Pipeline); ok {
			assert.Equal(t, w.Reviewer, got.Reviewer)
			if got.CancelInfo == nil {
				assert.EqualValues(t, 1, wins.Load())
				assert.Equal(t, w.Status, got.Status)
			} else {
				assert.EqualValues(t, 2, wins.Load())
				assert.Equal(t, model.StatusPending, w.Status, "one declined is not canceled")
			}
		} else {
			assert.EqualValues(t, 1, wins.Load())
			assert.Equal(t, model.StatusCanceled, got.Status)
		}
		tree, err := store.WorkflowGetTree(got)
		require.NoError(t, err)
		assert.Len(t, tree, 1)
	}
}

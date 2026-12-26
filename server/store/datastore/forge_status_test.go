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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func candidateIDs(t *testing.T, s *storage, since, before int64, limit int) []int64 {
	t.Helper()
	candidates, err := s.ForgeStatusCandidates(since, before, limit)
	require.NoError(t, err)
	ids := make([]int64, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.WorkflowID)
	}
	return ids
}

func TestForgeStatusCandidates(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	defer closer()

	old := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusSuccess}
	recent := &model.Pipeline{RepoID: 1, Number: 2, Status: model.StatusFailure, Event: model.EventDeploy}
	for _, p := range []*model.Pipeline{old, recent} {
		_, err := store.engine.Insert(p)
		require.NoError(t, err)
	}
	// created is set by xorm on insert
	const since = 1_700_000_000
	_, err := store.engine.Exec("UPDATE pipelines SET created = ? WHERE id = ?", since-1, old.ID)
	require.NoError(t, err)
	_, err = store.engine.Exec("UPDATE pipelines SET created = ? WHERE id = ?", since, recent.ID)
	require.NoError(t, err)

	workflows := []*model.Workflow{
		{PipelineID: old.ID, PID: 1, Name: "old", State: model.StatusSuccess},
		{PipelineID: recent.ID, PID: 1, Name: "never-taken", State: model.StatusFailure},
		{PipelineID: recent.ID, PID: 2, Name: "taken", State: model.StatusSuccess},
	}
	require.NoError(t, store.WorkflowsCreate(workflows))
	never, taken := workflows[1], workflows[2]

	set := func(w *model.Workflow, value string) {
		require.NoError(t, store.ForgeStatusSet(&model.ForgeStatus{WorkflowID: w.ID, PipelineID: w.PipelineID, Value: value}))
	}
	set(taken, "running running")
	set(taken, "success failure") // replaces the one before
	set(taken, "success failure") // the same again

	assert.Equal(t, []int64{taken.ID, never.ID}, candidateIDs(t, store, since, 0, 100), "newest first; created at since is in, before it out")
	assert.Equal(t, []int64{taken.ID}, candidateIDs(t, store, since, 0, 1))
	assert.Equal(t, []int64{never.ID}, candidateIDs(t, store, since, taken.ID, 100), "below before")
	assert.Len(t, candidateIDs(t, store, since-1, 0, 100), 3, "old pipeline in")
	assert.Empty(t, candidateIDs(t, store, since+1, 0, 100), "no pipeline created since")

	got, err := store.ForgeStatusCandidates(since, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, []*model.ForgeStatusCandidate{
		{WorkflowID: taken.ID, PipelineID: recent.ID, State: model.StatusSuccess, PipelineEvent: model.EventDeploy, PipelineStatus: model.StatusFailure, Value: "success failure"},
		{WorkflowID: never.ID, PipelineID: recent.ID, State: model.StatusFailure, PipelineEvent: model.EventDeploy, PipelineStatus: model.StatusFailure},
	}, got)
	assert.False(t, got[0].Unsent())
	assert.True(t, got[1].Unsent())

	// not for a workflow that is not there
	require.NoError(t, store.ForgeStatusSet(&model.ForgeStatus{WorkflowID: 999999, PipelineID: recent.ID, Value: "success success"}))
	exist, err := store.engine.ID(int64(999999)).Exist(new(model.ForgeStatus))
	require.NoError(t, err)
	assert.False(t, exist)

	// deleting the workflows of a pipeline forgets their statuses
	dropWorkflows(t, store, recent)
	count, err := store.engine.Count(new(model.ForgeStatus))
	require.NoError(t, err)
	assert.Zero(t, count)
}

// TestForgeStatusCandidatesNote: a status taken is unsent again when the
// note of its workflow changes, and not while the note stays.
func TestForgeStatusCandidatesNote(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	defer closer()

	p := &model.Pipeline{RepoID: 1, Number: 1, Status: model.StatusFailure, Event: model.EventPush}
	_, err := store.engine.Insert(p)
	require.NoError(t, err)
	w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "test", State: model.StatusFailure}
	require.NoError(t, store.WorkflowsCreate([]*model.Workflow{w}))

	// what the sender does when the forge took the status of w
	took := func() {
		require.NoError(t, store.ForgeStatusSet(&model.ForgeStatus{
			WorkflowID: w.ID, PipelineID: p.ID, Value: model.ForgeStatusValue(p.Event, w.State, p.Status, w.StatusNote),
		}))
	}
	unsent := func() bool {
		got, err := store.ForgeStatusCandidates(0, 0, 100)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, w.StatusNote, got[0].StatusNote, "note read")
		return got[0].Unsent()
	}

	took()
	assert.False(t, unsent(), "taken, no note")
	assert.Equal(t, "failure", model.ForgeStatusValue(p.Event, w.State, p.Status, ""), "a value without a note is as it was before notes")

	w.StatusNote = "3 tests failed since abc123"
	require.NoError(t, store.WorkflowUpdate(w))
	assert.True(t, unsent(), "a note given: sent again")
	took()
	assert.False(t, unsent(), "the same note: not again")

	w.StatusNote = "4 tests failed since abc123"
	require.NoError(t, store.WorkflowUpdate(w))
	assert.True(t, unsent(), "the note changed: sent again")
	took()
	assert.False(t, unsent())

	w.StatusNote = strings.Repeat("ё", 1000) // longer than a value holds
	require.NoError(t, store.WorkflowUpdate(w))
	assert.True(t, unsent())
	took()
	assert.False(t, unsent(), "a long note is recorded")

	w.StatusNote = ""
	require.NoError(t, store.WorkflowUpdate(w))
	assert.True(t, unsent(), "the note dropped: sent again")
}

func TestPipelinesOfCommit(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step))
	defer closer()
	add := func(p model.Pipeline, names ...string) *model.Pipeline {
		_, err := store.engine.Insert(&p)
		require.NoError(t, err)
		var workflows []*model.Workflow
		for i, name := range names {
			workflows = append(workflows, &model.Workflow{PipelineID: p.ID, PID: i + 1, AxisID: i, Name: name, State: model.StatusSkipped})
		}
		require.NoError(t, store.WorkflowsCreate(workflows))
		return &p
	}
	push := func(repo, number int64, commit string) model.Pipeline {
		return model.Pipeline{RepoID: repo, Number: number, Event: model.EventPush, Commit: commit}
	}
	older := add(push(1, 1, "a"), "test")
	p := add(push(1, 2, "a"), "test")
	add(push(1, 3, "b"), "test")
	add(push(2, 1, "a"), "test")
	add(model.Pipeline{RepoID: 1, Number: 4, Event: model.EventManual, Commit: "a"}, "test")
	bare := add(push(1, 5, "a"))
	full := push(1, 6, "a")
	full.Status, full.Branch, full.Ref, full.Refspec = model.StatusFailure, "main", "refs/heads/main", "x:y"
	full.Cron, full.SelectedWorkflow, full.ForgeURL = "nightly", "w", "https://forge/1"
	full.CancelInfo, full.ReusedWorkflows = &model.CancelInfo{CanceledByUser: "ann"}, []*model.ReusedWorkflow{{Name: "slow", WorkflowID: 7}}
	newest := add(full, "test", "build")

	got, err := store.PipelinesOfCommit(p)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []int64{newest.ID, bare.ID, older.ID}, []int64{got[0].ID, got[1].ID, got[2].ID})
	n := got[0]
	assert.Equal(t, []any{full.Status, full.Branch, full.Ref, full.Refspec, full.Cron, full.SelectedWorkflow, full.ForgeURL, full.Event, full.CancelInfo, full.ReusedWorkflows},
		[]any{n.Status, n.Branch, n.Ref, n.Refspec, n.Cron, n.SelectedWorkflow, n.ForgeURL, n.Event, n.CancelInfo, n.ReusedWorkflows})
	require.Len(t, n.Workflows, 2)
	assert.Equal(t, []any{"build", 1}, []any{n.Workflows[1].Name, n.Workflows[1].AxisID})
	assert.Empty(t, got[1].Workflows)

	for i := range int64(maxOfCommit) {
		add(push(1, 10+i, "a"))
	}
	got, err = store.PipelinesOfCommit(p)
	require.NoError(t, err)
	assert.Len(t, got, maxOfCommit)
	assert.Greater(t, got[maxOfCommit-1].ID, newest.ID, "the newest")
}

// A skipped workflow that restarts took over is unsent by how the last of them ended.
func TestForgeStatusOfTheTakenOver(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.ForgeStatus))
	defer closer()
	add := func(number int64, status model.StatusValue, change func(*model.Pipeline)) *model.Pipeline {
		p := &model.Pipeline{RepoID: 1, Number: number, Status: status, Event: model.EventPush, Commit: "a"}
		change(p)
		_, err := store.engine.Insert(p)
		require.NoError(t, err)
		return p
	}
	original := add(1, model.StatusFailure, func(*model.Pipeline) {})
	workflows := []*model.Workflow{
		{PipelineID: original.ID, PID: 1, Name: "alarm", State: model.StatusSkipped},
		{PipelineID: original.ID, PID: 2, Name: "slow", State: model.StatusFailure},
		{PipelineID: original.ID, PID: 3, Name: "left", State: model.StatusSkipped},
	}
	require.NoError(t, store.WorkflowsCreate(workflows))
	takes := func(p *model.Pipeline) {
		p.PartialRestart, p.CancelInfo = true, &model.CancelInfo{CanceledByUser: "ann"}
		p.ReusedWorkflows = []*model.ReusedWorkflow{{WorkflowID: workflows[0].ID}, {WorkflowID: workflows[1].ID}}
	}
	add(2, model.StatusFailure, takes)
	third := add(3, model.StatusSuccess, takes)
	add(4, model.StatusSuccess, func(p *model.Pipeline) { p.PartialRestart, p.Commit = true, "b" })
	add(5, model.StatusSuccess, func(*model.Pipeline) {})

	restarts, err := store.PipelinesOfCommit(original)
	require.NoError(t, err)
	assert.Equal(t, third.ID, model.TookOver(restarts, workflows[0].ID).ID)
	assert.Nil(t, model.TookOver(restarts, workflows[2].ID))

	candidates, err := store.ForgeStatusCandidates(0, 0, 100)
	require.NoError(t, err)
	by := make(map[int64]model.StatusValue)
	for _, c := range candidates {
		by[c.WorkflowID] = c.PipelineStatus
	}
	assert.Equal(t, map[int64]model.StatusValue{
		workflows[0].ID: model.StatusSuccess, workflows[1].ID: model.StatusFailure, workflows[2].ID: model.StatusFailure,
	}, by)
}

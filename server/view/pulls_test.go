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
)

func TestBucketOf(t *testing.T) {
	assert.Equal(t, BucketRerunCI, bucketOf(nil, nil), "no pipeline on the head")
	for status, want := range map[model.StatusValue]Bucket{
		model.StatusFailure:  BucketFixCI,
		model.StatusTimeout:  BucketFixCI,
		model.StatusError:    BucketFixCI,
		model.StatusBlocked:  BucketApprove,
		model.StatusPending:  BucketRunning,
		model.StatusRunning:  BucketRunning,
		model.StatusCreated:  BucketRunning,
		model.StatusSuccess:  BucketGreen,
		model.StatusKilled:   BucketRerunCI,
		model.StatusCanceled: BucketRerunCI,
		model.StatusDeclined: BucketRerunCI,
		model.StatusSkipped:  BucketRerunCI,
	} {
		assert.Equal(t, want, bucketOf(nil, &model.Pipeline{ID: 7, Status: status}), status)
		assert.Equal(t, want, bucketOf(&model.Pull{HeadPipelineID: 7}, &model.Pipeline{ID: 7, Status: status}), status)
	}
}

// TestBucketOfFailing: a head that fails while it runs is to be fixed since then,
// and its end moves neither.
func TestBucketOfFailing(t *testing.T) {
	row := &model.Pull{HeadPipelineID: 7, HeadFailingAt: 50}
	for status, want := range map[model.StatusValue]Bucket{
		model.StatusPending: BucketFixCI,
		model.StatusRunning: BucketFixCI,
		model.StatusFailure: BucketFixCI,
		model.StatusKilled:  BucketRerunCI,
		model.StatusSuccess: BucketGreen,
	} {
		p := &model.Pipeline{ID: 7, Status: status, Created: 10}
		if status.IsDone() {
			p.Finished = 90
		}
		assert.Equal(t, want, bucketOf(row, p), status)
		if want == BucketFixCI {
			assert.Equal(t, TimeAt(50), sinceOf(row, p), status)
		} else {
			assert.Equal(t, TimeAt(90), sinceOf(row, p), status)
		}
	}
	assert.Equal(t, BucketRunning, bucketOf(row, &model.Pipeline{ID: 8, Status: model.StatusRunning}), "of an older one")
}

func TestChipsOf(t *testing.T) {
	var ws []*model.Workflow
	for i := range 15 {
		ws = append(ws, &model.Workflow{Name: fmt.Sprintf("ok%d", i), State: model.StatusSuccess})
	}
	ws = append(ws, &model.Workflow{Name: "run", State: model.StatusRunning}, &model.Workflow{Name: "bad", State: model.StatusFailure})
	chips := chipsOf(ws)
	require.Len(t, chips, MaxChipWorkflows)
	assert.Equal(t, WorkflowChip{Name: "bad", Status: "failure"}, chips[0])
	assert.Equal(t, WorkflowChip{Name: "run", Status: "running"}, chips[1])
	assert.Equal(t, "ok0", chips[2].Name, "the rest in their order")
}

// Those whose failure is ignored are not among the failed steps of a cell.
func TestCellsOfFailedSteps(t *testing.T) {
	cells := cellsOf([]*model.Workflow{{Name: "web", State: model.StatusFailure, Children: []*model.Step{
		{ID: 1, Name: "lint", State: model.StatusFailure, Failure: model.FailureIgnore},
		{ID: 2, Name: "e2e-2", State: model.StatusFailure},
		{ID: 3, Name: "build", State: model.StatusSuccess},
		{ID: 4, Name: "e2e-3", State: model.StatusFailure},
	}}}, nil)
	require.Len(t, cells, 1)
	assert.Equal(t, []string{"e2e-2", "e2e-3"}, cells[0].FailedStepNames)
	assert.Equal(t, &FailedStepRef{ID: 2, Name: "e2e-2"}, cells[0].FailedStep)
}

func TestSuperseded(t *testing.T) {
	killed := &model.Pipeline{ID: 2, Commit: "b", Status: model.StatusKilled}
	restart := &model.Pipeline{ID: 3, Commit: "b", Status: model.StatusSuccess}
	pushed := &model.Pipeline{ID: 4, Commit: "c", Status: model.StatusSuccess}
	before := &model.Pipeline{ID: 1, Commit: "a", Status: model.StatusSuccess}
	assert.False(t, superseded(killed, []*model.Pipeline{killed, before}))
	assert.False(t, superseded(killed, []*model.Pipeline{restart, killed, before}), "a restart runs only a part of it")
	assert.True(t, superseded(killed, []*model.Pipeline{pushed, restart, killed, before}))
	assert.False(t, superseded(restart, []*model.Pipeline{pushed, restart}), "it ended")
	byPush := &model.Pipeline{ID: 2, Commit: "b", Status: model.StatusCanceled, CancelInfo: &model.CancelInfo{SupersededBy: 9}}
	assert.True(t, superseded(byPush, []*model.Pipeline{byPush}))

	// stopped after one of its checks passed, then restarted from what failed
	commits := groupByCommit([]*model.Pipeline{
		{ID: 3, Commit: "b", Status: model.StatusSuccess, Workflows: []*model.Workflow{{Name: "binaries", State: model.StatusSuccess}}},
		{ID: 2, Commit: "b", Status: model.StatusKilled, Workflows: []*model.Workflow{
			{Name: "docs", State: model.StatusFailure}, {Name: "binaries", State: model.StatusKilled},
		}},
	}, "b", func(p *model.Pipeline) PipelineView { return PipelineView{ID: p.ID} }, nil)
	assert.False(t, commits[0].Attempts[0].Superseded)
	assert.Equal(t, []string{"docs", "binaries"}, rowsOf(commits))
}

func TestRunningCellWithFailedStep(t *testing.T) {
	red := &FailedStepRef{ID: 7, Name: "build-tarball"}
	commits := []PullCommit{{IsHead: true, Attempts: []PullAttempt{{Workflows: []WorkflowCell{
		{Name: "docs", Status: "success"},
		{Name: "test", Status: "running"},
		{Name: "binaries", Status: "running", FailedStep: red},
		{Name: "web", Status: "killed", FailedStep: red},
	}}}}}
	assert.Equal(t, []string{"binaries", "docs", "test", "web"}, rowsOf(commits), "a failure goes first before its workflow ends")

	// a restart runs only some of them: the others count by the attempt before
	commits[0].Attempts = append(commits[0].Attempts,
		PullAttempt{Workflows: []WorkflowCell{{Name: "binaries", Status: "success"}, {Name: "test", Status: "failure"}}},
		PullAttempt{Workflows: []WorkflowCell{{Name: "test", Status: "killed"}}, Superseded: true})
	assert.Equal(t, []string{"test", "docs", "binaries", "web"}, rowsOf(commits))
	commits[0].Attempts = append(commits[0].Attempts, PullAttempt{Workflows: []WorkflowCell{{Name: "docs", Status: "success"}}})
	assert.Equal(t, []string{"test", "docs", "binaries", "web"}, rowsOf(commits))

	attempts := []PullAttempt{
		{Workflows: []WorkflowCell{{Name: "binaries", Status: "running", FailedStep: red}, {Name: "test", Status: "running"}}},
		{Workflows: []WorkflowCell{{Name: "binaries", Status: "success"}, {Name: "test", Status: "success"}}},
	}
	markFlaky(attempts)
	assert.True(t, attempts[1].Workflows[0].Flaky)
	assert.False(t, attempts[1].Workflows[1].Flaky)
}

func TestSortPulls(t *testing.T) {
	items := []PullView{
		{Repo: "a", Number: 1, Bucket: BucketGreen, Since: "2026-12-01T10:00:00Z"},
		{Repo: "a", Number: 2, Bucket: BucketFixCI, Since: "2026-12-01T10:00:00Z"},
		{Repo: "a", Number: 3, Bucket: BucketFixCI, Since: "2026-11-30T10:00:00Z"},
		{Repo: "a", Number: 4, Bucket: BucketFixCI},
		{Repo: "a", Number: 5, Bucket: BucketRerunCI, Since: "2026-11-01T10:00:00Z"},
	}
	sortPulls(items)
	var got []int64
	for _, v := range items {
		got = append(got, v.Number)
	}
	assert.Equal(t, []int64{3, 2, 4, 5, 1}, got, "by bucket, the longest waiting first, none last")
}

func TestMarkFlaky(t *testing.T) {
	cells := func(statuses ...string) []WorkflowCell {
		out := make([]WorkflowCell, len(statuses))
		for i, s := range statuses {
			out[i] = WorkflowCell{Name: fmt.Sprintf("w%d", i), Status: s}
		}
		return out
	}
	attempts := []PullAttempt{
		{Workflows: cells("failure", "success", "error")},
		{Workflows: cells("success", "success", "failure")},
		{Workflows: cells("success", "success", "success")},
	}
	markFlaky(attempts)
	flaky := func(a PullAttempt) []bool {
		out := make([]bool, len(a.Workflows))
		for i, c := range a.Workflows {
			out[i] = c.Flaky
		}
		return out
	}
	assert.Equal(t, []bool{false, false, false}, flaky(attempts[0]))
	assert.Equal(t, []bool{true, false, false}, flaky(attempts[1]))
	assert.Equal(t, []bool{true, false, true}, flaky(attempts[2]))
}

func TestNewHeadViewStates(t *testing.T) {
	run := func(id int64, status model.StatusValue) *model.Pipeline {
		return &model.Pipeline{ID: id, Number: id, Status: status}
	}
	for _, tt := range []struct {
		name      string
		runs      []*model.Pipeline // newest first
		state     string
		redSince  int64
		lastGreen int64
	}{
		{"none", nil, HeadNone, 0, 0},
		{"green", []*model.Pipeline{run(2, model.StatusSuccess), run(1, model.StatusFailure)}, HeadGreen, 0, 0},
		{"red since", []*model.Pipeline{run(4, model.StatusFailure), run(3, model.StatusKilled), run(2, model.StatusError), run(1, model.StatusSuccess)}, HeadRed, 2, 1},
		{"red, never green", []*model.Pipeline{run(2, model.StatusFailure), run(1, model.StatusFailure)}, HeadRed, 1, 0},
		{"running on red", []*model.Pipeline{run(3, model.StatusRunning), run(2, model.StatusFailure), run(1, model.StatusSuccess)}, HeadRunning, 2, 1},
		{"running on green", []*model.Pipeline{run(2, model.StatusPending), run(1, model.StatusSuccess)}, HeadRunning, 0, 0},
		{"only killed", []*model.Pipeline{run(1, model.StatusKilled)}, HeadNone, 0, 0},
		{"created on green", []*model.Pipeline{run(2, model.StatusCreated), run(1, model.StatusSuccess)}, HeadRunning, 0, 0},
		{"waiting for an approval on red", []*model.Pipeline{run(2, model.StatusBlocked), run(1, model.StatusFailure)}, HeadRunning, 1, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := newHeadView(HeadView{}, tt.runs, nil)
			assert.Equal(t, tt.state, v.State)
			assert.Len(t, v.Runs, len(tt.runs))
			if tt.redSince == 0 {
				assert.Nil(t, v.RedSince)
			} else if assert.NotNil(t, v.RedSince) {
				assert.Equal(t, tt.redSince, v.RedSince.ID)
			}
			if tt.lastGreen == 0 {
				assert.Nil(t, v.LastGreen)
			} else if assert.NotNil(t, v.LastGreen) {
				assert.Equal(t, tt.lastGreen, v.LastGreen.ID)
			}
		})
	}
}

// TestHeadLink: the links are of what is told, not kept with the rows.
func TestHeadLink(t *testing.T) {
	row := HeadView{
		Commit: &HeadCommit{SHA: "c4"},
		Break: newHeadBreak(&model.MainBreak{
			Red: &model.BreakRun{Number: 4, Commit: "c4"}, Green: &model.BreakRun{Number: 1, Commit: "c1"},
			Suspects: []*model.Suspect{{Commit: "c4"}, {Commit: "c3"}}, SuspectsTotal: 2,
		}),
	}
	links := repoLinks{
		commitURL:  func(r *model.Repo, sha string) string { return r.ForgeURL + "/commit/" + sha },
		compareURL: func(r *model.Repo, from, to string) string { return r.ForgeURL + "/compare/" + from + "..." + to },
	}
	repo := &model.Repo{ForgeURL: "f"}
	v := row
	v.link(repo, &links)
	assert.Equal(t, []string{"f/commit/c4", "f/compare/c1...c4", "f/commit/c4", "f/commit/c1", "f/commit/c3"},
		[]string{v.Commit.URL, v.Break.CompareURL, v.Break.RedSince.CommitURL, v.Break.LastGreen.CommitURL, v.Break.Suspects[1].CommitURL})
	assert.Empty(t, row.Commit.URL)
	assert.Equal(t, newHeadBreak(&model.MainBreak{
		Red: &model.BreakRun{Number: 4, Commit: "c4"}, Green: &model.BreakRun{Number: 1, Commit: "c1"},
		Suspects: []*model.Suspect{{Commit: "c4"}, {Commit: "c3"}}, SuspectsTotal: 2,
	}), row.Break)

	v = row
	v.link(repo, &repoLinks{})
	assert.Equal(t, row, v, "a forge without pages")

	same := HeadView{Break: newHeadBreak(&model.MainBreak{Red: &model.BreakRun{Commit: "c1"}, Green: &model.BreakRun{Commit: "c1"}})}
	same.link(repo, &links)
	assert.Empty(t, same.Break.CompareURL, "of one commit")
	never := HeadView{Break: newHeadBreak(&model.MainBreak{Red: &model.BreakRun{Commit: "c1"}})}
	never.link(repo, &links)
	assert.Nil(t, never.Break.LastGreen)
	assert.Empty(t, never.Break.CompareURL)
}

// TestHeadFailedSteps: a row tells of no more than MaxHeadFailedSteps, and how
// many there are.
func TestHeadFailedSteps(t *testing.T) {
	w := &model.Workflow{Name: "test"}
	for range MaxHeadFailedSteps + 3 {
		w.Children = append(w.Children, &model.Step{State: model.StatusFailure})
	}
	w.Children = append(w.Children, &model.Step{State: model.StatusSuccess})
	v := newHeadView(HeadView{}, []*model.Pipeline{{ID: 1, Status: model.StatusFailure, Commit: "c", Author: "anna", Message: "Fix\n\nit", Workflows: []*model.Workflow{w}}}, nil)
	assert.Len(t, v.FailedSteps, MaxHeadFailedSteps)
	assert.Equal(t, MaxHeadFailedSteps+3, v.FailedStepsTotal)
	assert.Equal(t, &HeadCommit{SHA: "c", Author: "anna", Title: "Fix"}, v.Commit)
}

func TestDropSuperseded(t *testing.T) {
	runs := []*model.Pipeline{
		{ID: 4},
		{ID: 3, Status: model.StatusKilled, CancelInfo: &model.CancelInfo{SupersededBy: 4}},
		{ID: 2, Status: model.StatusKilled},
		{ID: 1},
	}
	kept := dropSuperseded(runs, 2)
	assert.Equal(t, []int64{4, 2}, []int64{kept[0].ID, kept[1].ID}, "killed by a person stays; n at most")
}

func TestSortHeads(t *testing.T) {
	items := []HeadView{
		{Repo: "b", Kind: HeadBranch, Name: "main", State: HeadGreen},
		{Repo: "a", Kind: HeadCron, Name: "nightly", State: HeadGreen},
		{Repo: "a", Kind: HeadBranch, Name: "main", State: HeadGreen},
		{Repo: "c", Kind: HeadCron, Name: "asan", State: HeadRunning},
		{Repo: "d", Kind: HeadBranch, Name: "main", State: HeadRed},
		{Repo: "a", Kind: HeadCron, Name: "off", State: HeadNone, Disabled: true},
		{Repo: "f", Kind: HeadBranch, Name: "red before", State: HeadRunning, RedSince: &PipelineRef{}},
		{Repo: "e", Kind: HeadCron, Name: "late", State: HeadGreen, Missed: &HeadMissed{}},
	}
	sortHeads(items)
	var got []string
	for _, v := range items {
		got = append(got, v.Repo+" "+v.Name)
	}
	assert.Equal(t, []string{"d main", "f red before", "e late", "c asan", "a main", "a nightly", "b main", "a off"}, got)
}

func TestAdoptHeadAvatar(t *testing.T) {
	head := &PipelineView{Author: "me", AuthorAvatar: "https://avatars.example.test/me"}
	for _, tt := range []struct {
		name string
		pull PullView
		head *PipelineView
		want string
	}{
		{"the forge's own wins", PullView{Author: "me", AuthorAvatar: "https://forge.example.test/me"}, head, "https://forge.example.test/me"},
		{"the head's, of the same author", PullView{Author: "me"}, head, "https://avatars.example.test/me"},
		{"not of someone else's push", PullView{Author: "anna"}, head, ""},
		{"not without an author", PullView{}, &PipelineView{AuthorAvatar: "https://avatars.example.test/x"}, ""},
		{"no head", PullView{Author: "me"}, nil, ""},
	} {
		v := tt.pull
		v.adoptHead(tt.head)
		assert.Equal(t, tt.want, v.AuthorAvatar, tt.name)
	}
}

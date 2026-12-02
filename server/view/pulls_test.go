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
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

func TestBucketOf(t *testing.T) {
	assert.Equal(t, BucketRerunCI, bucketOf(nil), "no pipeline on the head")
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
		assert.Equal(t, want, bucketOf(&model.Pipeline{Status: status}), status)
	}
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

func TestReadAllPulls(t *testing.T) {
	repo := &model.Repo{ID: 1}
	page := func(n int) []*model.PullRequest {
		out := make([]*model.PullRequest, n)
		for i := range out {
			out[i] = &model.PullRequest{Index: model.ForgeRemoteID(strconv.Itoa(i))}
		}
		return out
	}
	var asked []int
	all, err := readAllPulls(t.Context(), nil, func(_ context.Context, _ store.Store, _ *model.Repo, p, perPage int) ([]*model.PullRequest, error) {
		asked = append(asked, p)
		assert.Equal(t, pullsPerPage, perPage)
		if p < 3 {
			return page(pullsPerPage), nil
		}
		if p == 3 {
			return page(5), nil
		}
		return nil, nil
	}, repo)
	require.NoError(t, err)
	assert.Len(t, all, 2*pullsPerPage+5)
	assert.Equal(t, []int{1, 2, 3, 4}, asked, "until a page is empty")

	// a forge whose pages hold 50 at most: 120 in three pages
	asked = nil
	all, err = readAllPulls(t.Context(), nil, func(_ context.Context, _ store.Store, _ *model.Repo, p, _ int) ([]*model.PullRequest, error) {
		asked = append(asked, p)
		return page(max(0, min(50, 120-50*(p-1)))), nil
	}, repo)
	require.NoError(t, err)
	assert.Len(t, all, 120, "a short page is not the last")
	assert.Equal(t, []int{1, 2, 3, 4}, asked)

	all, err = readAllPulls(t.Context(), nil, func(context.Context, store.Store, *model.Repo, int, int) ([]*model.PullRequest, error) {
		return page(pullsPerPage), nil
	}, repo)
	require.NoError(t, err)
	assert.Len(t, all, MaxPullsPerRepo, "at most")

	all, err = readAllPulls(t.Context(), nil, func(context.Context, store.Store, *model.Repo, int, int) ([]*model.PullRequest, error) {
		return nil, forge_types.ErrNotImplemented
	}, repo)
	require.NoError(t, err, "a forge that cannot list them lists none")
	assert.Empty(t, all)

	_, err = readAllPulls(t.Context(), nil, func(context.Context, store.Store, *model.Repo, int, int) ([]*model.PullRequest, error) {
		return nil, errors.New("down")
	}, repo)
	assert.Error(t, err)
}

func onePage(read func() ([]*model.PullRequest, error)) PageReader {
	return func(_ context.Context, _ store.Store, _ *model.Repo, page, _ int) ([]*model.PullRequest, error) {
		if page > 1 {
			return nil, nil
		}
		return read()
	}
}

func TestPullSourceKeeps(t *testing.T) {
	var reads atomic.Int32
	read := onePage(func() ([]*model.PullRequest, error) {
		reads.Add(1)
		return []*model.PullRequest{{Index: "1"}}, nil
	})
	src := NewPullSource(read, time.Minute)
	repo := &model.Repo{ID: 7}
	for range 3 {
		got, err := src.Open(t.Context(), nil, repo)
		require.NoError(t, err)
		assert.Len(t, got, 1)
	}
	assert.EqualValues(t, 1, reads.Load(), "kept")

	src.ttl = time.Nanosecond
	time.Sleep(time.Millisecond)
	_, err := src.Open(t.Context(), nil, repo)
	require.NoError(t, err)
	assert.EqualValues(t, 2, reads.Load(), "read again once old")

	_, err = src.Open(t.Context(), nil, &model.Repo{ID: 8})
	require.NoError(t, err)
	assert.EqualValues(t, 3, reads.Load(), "by repo")
}

func TestPullSourceKeepsAFailureAWhile(t *testing.T) {
	var reads atomic.Int32
	src := NewPullSource(onePage(func() ([]*model.PullRequest, error) {
		reads.Add(1)
		return nil, errors.New("down")
	}), time.Minute)
	assert.Equal(t, pullsFailTTL, src.failTTL, "shorter than what was read")
	repo := &model.Repo{ID: 9}
	for range 3 {
		_, err := src.Open(t.Context(), nil, repo)
		assert.Error(t, err)
	}
	assert.EqualValues(t, 1, reads.Load(), "a forge that did not answer is not asked again at once")

	src.failTTL = time.Nanosecond
	time.Sleep(time.Millisecond)
	_, err := src.Open(t.Context(), nil, repo)
	assert.Error(t, err)
	assert.EqualValues(t, 2, reads.Load(), "asked again later")

	assert.Zero(t, NewPullSource(nil, 0).failTTL, "no longer than what was read")
}

// TestPullSourceReaderLeaves: the read is not the first reader's: when it
// leaves, the others waiting on the read still get the pull requests.
func TestPullSourceReaderLeaves(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	src := NewPullSource(func(ctx context.Context, _ store.Store, _ *model.Repo, page, _ int) ([]*model.PullRequest, error) {
		if page > 1 {
			return nil, nil
		}
		close(started)
		<-release
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []*model.PullRequest{{Index: "1"}}, nil
	}, time.Minute)
	repo := &model.Repo{ID: 3}
	first, leave := context.WithCancelCause(t.Context())
	firstDone := make(chan error, 1)
	go func() {
		_, err := src.Open(first, nil, repo)
		firstDone <- err
	}()
	<-started
	second := make(chan []*model.PullRequest, 1)
	go func() {
		got, err := src.Open(t.Context(), nil, repo)
		assert.NoError(t, err)
		second <- got
	}()
	leave(nil)
	time.Sleep(10 * time.Millisecond) // the second waits on the read
	close(release)
	assert.NoError(t, <-firstDone, "the read goes on")
	assert.Len(t, <-second, 1)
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
	}
	sortHeads(items)
	var got []string
	for _, v := range items {
		got = append(got, v.Repo+" "+v.Name)
	}
	assert.Equal(t, []string{"d main", "c asan", "a main", "a nightly", "b main"}, got)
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
		v.adoptHeadAvatar(tt.head)
		assert.Equal(t, tt.want, v.AuthorAvatar, tt.name)
	}
}

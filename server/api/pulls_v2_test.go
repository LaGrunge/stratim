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

//go:build test

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// listForge is a forge that lists the open pull requests of a repo as told,
// and ended ones by number.
type listForge struct {
	forge.Forge
	open  func(*model.Repo) ([]*model.PullRequest, error)
	ended map[int64]*forge_types.PullRequest
}

func (f *listForge) PullRequests(_ context.Context, _ *model.User, r *model.Repo, p *model.ListOptions) ([]*model.PullRequest, error) {
	if f.open == nil || p.Page > 1 {
		return nil, nil
	}
	return f.open(r)
}

func (f *listForge) Repo(context.Context, *model.User, model.ForgeRemoteID, string, string) (*model.Repo, error) {
	return new(model.Repo), nil
}

func (f *listForge) PullRequest(_ context.Context, _ *model.User, _ *model.Repo, number int64) (*forge_types.PullRequest, error) {
	if pr, ok := f.ended[number]; ok {
		return pr, nil
	}
	return nil, errors.New("the forge fails")
}

// syncPulls takes the pull requests the forge tells of every repo into the
// store, as the server does in the background.
func (env *eventsV2Env) syncPulls(t *testing.T, ended map[int64]*forge_types.PullRequest) {
	t.Helper()
	f := &listForge{open: env.forgePulls, ended: ended}
	var changed func(int64)
	if env.views.Board != nil {
		changed = env.views.Board.Changed
	}
	forgeOf := func(*model.Repo) (forge.Forge, error) { return f, nil }
	syncer := pulls.New(env.store, forgeOf, pulls.NewWriter(env.store, forgeOf, nil, changed))
	repos, err := env.store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	for _, repo := range repos {
		_, err := env.store.PullSyncAsk(&model.PullAsk{RepoID: repo.ID, Number: 0, AskedAt: time.Now().Unix()}, 0) // due now
		require.NoError(t, err)
		_, err = syncer.Sync(t.Context(), repo.ID)
		require.NoError(t, err)
	}
}

// pulls takes the pull requests of the forge and fetches a list of them; a
// board may tell those it read just before for a moment.
func (env *eventsV2Env) pulls(t *testing.T, path string) view.PullList {
	t.Helper()
	env.syncPulls(t, nil)
	var list view.PullList
	require.Eventually(t, func() bool {
		list = fetchJSON[view.PullList](t, env, path)
		return !slices.ContainsFunc(list.Errors, func(e view.RepoError) bool { return e.Code == "warming" })
	}, 5*time.Second, 5*time.Millisecond, "the pull requests of %s are never told", path)
	return list
}

// wf is a workflow of a pipeline made for a test: its one step has its
// status.
type wf struct {
	name   string
	status model.StatusValue
}

// makePipeline stores a pipeline of the repo with its workflows, each with
// one step named "test".
func (env *eventsV2Env) makePipeline(t *testing.T, repo *model.Repo, p model.Pipeline, workflows ...wf) *model.Pipeline {
	t.Helper()
	p.RepoID = repo.ID
	if p.Started == 0 {
		p.Started, p.Finished = 1000, 1600
	}
	require.NoError(t, env.store.CreatePipeline(&p))
	ws := make([]*model.Workflow, 0, len(workflows))
	for i, w := range workflows {
		pid := 2*i + 1
		ws = append(ws, &model.Workflow{
			PipelineID: p.ID, PID: pid, Name: w.name, State: w.status, Started: 1000, Finished: 1300,
			Children: []*model.Step{{
				UUID: fmt.Sprintf("%d-%d", p.ID, pid+1), PipelineID: p.ID, PID: pid + 1, PPID: pid, Name: "test",
				State: w.status, Started: 1000, Finished: 1300, Failure: model.FailureFail,
			}},
		})
	}
	if len(ws) > 0 {
		require.NoError(t, env.store.WorkflowsCreate(ws))
	}
	p.Workflows = ws
	return &p
}

func pullPipeline(number, commit string, status model.StatusValue) model.Pipeline {
	return model.Pipeline{
		Event: model.EventPull, Branch: "main", Commit: commit, Ref: "refs/pull/" + number + "/head",
		Refspec: "feat/x:main", PullRequest: number, Status: status, Message: "commit " + commit + "\n\nbody",
		Title: "Pull " + number, Author: "me", Avatar: "https://avatars.example.test/me",
	}
}

// seedPulls stores pull request 10 of me/mine with three commits and five
// pipelines, and pull request 12 running on its head; the forge lists 10, 11
// (no pipeline on its head) and 12.
func (env *eventsV2Env) seedPulls(t *testing.T) map[string]*model.Pipeline {
	t.Helper()
	ok, fail := model.StatusSuccess, model.StatusFailure
	ps := map[string]*model.Pipeline{
		"c1":       env.makePipeline(t, env.mine, pullPipeline("10", "c1", ok), wf{"build", ok}, wf{"mtr", ok}),
		"c2":       env.makePipeline(t, env.mine, pullPipeline("10", "c2", fail), wf{"build", ok}, wf{"mtr", fail}),
		"c2 again": env.makePipeline(t, env.mine, pullPipeline("10", "c2", ok), wf{"build", ok}, wf{"mtr", ok}),
		"c3 old":   env.makePipeline(t, env.mine, pullPipeline("10", "c3", model.StatusKilled), wf{"build", model.StatusKilled}),
		"c3":       env.makePipeline(t, env.mine, pullPipeline("10", "c3", fail), wf{"build", ok}, wf{"lint", fail}),
		"d1":       env.makePipeline(t, env.mine, pullPipeline("12", "d1", model.StatusRunning), wf{"build", model.StatusRunning}),
		"closed":   env.makePipeline(t, env.mine, pullPipeline("99", "e1", ok), wf{"build", ok}),
	}
	env.forgePulls = func(repo *model.Repo) ([]*model.PullRequest, error) {
		if repo.ID != env.mine.ID {
			return nil, errors.New("forge down")
		}
		return []*model.PullRequest{
			{Index: "10", Title: "Fix the join", Author: "me", HeadSHA: "c3", SourceBranch: "feat/x", TargetBranch: "main", URL: "https://forge.example.test/me/mine/pull/10", UpdatedAt: 500},
			{Index: "11", Title: "Bump a pin", Author: "anna", HeadSHA: "c9", UpdatedAt: 400},
			{Index: "12", Title: "Spill", Author: "me", AuthorAvatar: "https://forge.example.test/avatars/me", HeadSHA: "d1", UpdatedAt: 300},
		}, nil
	}
	return ps
}

func TestPullsV2(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seedPulls(t)

	list := env.pulls(t, "/api/v2/pulls?repo=me/mine&author=me")
	require.Len(t, list.Items, 2, "the author's only")
	fix, running := list.Items[0], list.Items[1]
	assert.Equal(t, view.PullCounts{FixCI: 1, RerunCI: 1, Running: 1, Total: 3}, list.Counts, "of every author")
	assert.Empty(t, list.Errors)

	assert.EqualValues(t, 10, fix.Number)
	assert.Equal(t, view.BucketFixCI, fix.Bucket)
	assert.Equal(t, "Fix the join", fix.Title)
	assert.Equal(t, "me/mine", fix.Repo)
	assert.Equal(t, 2, fix.Attempt, "two pipelines on the head")
	require.NotNil(t, fix.Head)
	assert.Equal(t, ps["c3"].ID, fix.Head.ID, "the newest on the head")
	assert.Equal(t, []view.WorkflowChip{{Name: "lint", Status: "failure"}, {Name: "build", Status: "success"}}, fix.Workflows, "the worst first")
	require.Len(t, fix.Head.FailedSteps, 1)
	assert.Equal(t, "lint", fix.Head.FailedSteps[0].Workflow)
	assert.Equal(t, view.TimeAt(ps["c3"].Finished), fix.Since)

	assert.EqualValues(t, 12, running.Number)
	assert.Equal(t, view.BucketRunning, running.Bucket)

	// the author's picture: the forge's, else that of the head pipeline's author
	assert.Equal(t, "https://avatars.example.test/me", fix.Head.AuthorAvatar)
	assert.Equal(t, "https://avatars.example.test/me", fix.AuthorAvatar, "the forge told none")
	assert.Equal(t, "https://forge.example.test/avatars/me", running.AuthorAvatar)

	all := env.pulls(t, "/api/v2/pulls?repo=me/mine")
	require.Len(t, all.Items, 3)
	assert.Equal(t, []view.Bucket{view.BucketFixCI, view.BucketRerunCI, view.BucketRunning},
		[]view.Bucket{all.Items[0].Bucket, all.Items[1].Bucket, all.Items[2].Bucket}, "in the order of the buckets")
	rerun := all.Items[1]
	assert.EqualValues(t, 11, rerun.Number)
	assert.Nil(t, rerun.Head, "no pipeline on its head")
	assert.Zero(t, rerun.Attempt)
	assert.Equal(t, []view.WorkflowChip{}, rerun.Workflows)
	assert.Equal(t, view.TimeAt(400), rerun.Since, "since it was updated")
}

// TestPullsV2BusyPull: a pull request with many newer pipelines does not
// leave out the head pipeline of another, whether the forge tells the heads
// or not; a pipeline of one pull request on another's head commit (stacked
// branches) is not the other's.
func TestPullsV2BusyPull(t *testing.T) {
	for _, tc := range []struct {
		name   string
		headOf func(sha string) string
	}{
		{"heads told", func(sha string) string { return sha }},
		{"heads not told", func(string) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newEventsV2Env(t)
			ok := model.StatusSuccess
			quiet := env.makePipeline(t, env.mine, pullPipeline("20", "q1", ok), wf{"build", ok})
			// 21 stacks on 20's head; its newer pipeline there is not 20's
			env.makePipeline(t, env.mine, pullPipeline("21", "q1", model.StatusFailure), wf{"build", model.StatusFailure})
			for range 120 {
				env.makePipeline(t, env.mine, pullPipeline("21", "b1", model.StatusFailure), wf{"build", model.StatusFailure})
			}
			env.forgePulls = func(*model.Repo) ([]*model.PullRequest, error) {
				return []*model.PullRequest{
					{Index: "20", Author: "me", HeadSHA: tc.headOf("q1")},
					{Index: "21", Author: "me", HeadSHA: tc.headOf("b1")},
				}, nil
			}
			list := env.pulls(t, "/api/v2/pulls?repo=me/mine")
			require.Len(t, list.Items, 2)
			byNumber := make(map[int64]view.PullView)
			for _, p := range list.Items {
				byNumber[p.Number] = p
			}
			q := byNumber[20]
			assert.Equal(t, view.BucketGreen, q.Bucket, "its head pipeline is found")
			require.NotNil(t, q.Head)
			assert.Equal(t, quiet.ID, q.Head.ID)
			assert.Equal(t, 1, q.Attempt, "21's pipeline on the same commit is not 20's")
			busy := byNumber[21]
			assert.Equal(t, view.BucketFixCI, busy.Bucket)
			assert.Equal(t, 120, busy.Attempt, "all its pipelines on its head")
		})
	}
}

func TestPullsV2ForgeDown(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	path := "/api/v2/pulls?repo=me/mine&repo=other/open"
	list := fetchJSON[view.PullList](t, env, path)
	assert.Empty(t, list.Items)
	assert.Equal(t, []view.RepoError{{Repo: "me/mine", Code: "warming"}, {Repo: "other/open", Code: "warming"}}, list.Errors, "not read yet")

	list = env.pulls(t, path)
	assert.Len(t, list.Items, 3, "the repos that answered")
	assert.Equal(t, []view.RepoError{{Repo: "other/open", Code: "forge_unavailable"}}, list.Errors, "never read")

	// the forge of both fails once they were read: they are told as read
	env.forgePulls = func(*model.Repo) ([]*model.PullRequest, error) { return nil, errors.New("forge down") }
	list = env.pulls(t, "/api/v2/pulls?repo=me/mine")
	assert.Len(t, list.Items, 3)
	assert.Empty(t, list.Errors)
	sync, err := env.store.PullSyncGet(env.mine.ID)
	require.NoError(t, err)
	assert.Equal(t, "forge down", sync.Error)
}

// keepPull stores a pull request of me/mine, its open ones last read at.
func (env *eventsV2Env) keepPull(t *testing.T, pr model.Pull, at int64) {
	t.Helper()
	_, is, err := env.store.PullApply(env.mine, pr.Number, 0, func(row *model.Pull) bool {
		*row = pr
		return true
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, is)
	_, err = env.store.PullSyncSave(env.mine, &model.PullSync{SeededAt: at, ListSyncedAt: at})
	require.NoError(t, err)
}

func TestPullsV2Stale(t *testing.T) {
	env := newEventsV2Env(t)
	at := time.Now().Add(-pulls.StaleAfter).Unix()
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Kept"}, at)
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	assert.Equal(t, []view.RepoError{{Repo: "me/mine", Code: "stale"}}, list.Errors, "not read for long")
	require.Len(t, list.Items, 1, "still told")
	assert.Equal(t, view.TimeAt(at), list.Items[0].SyncedAt)
	assert.Equal(t, "open", list.Items[0].State)
}

// TestPullsV2ETag: a read of the forge that tells nothing new changes no
// ETag, only when the pull requests were last read.
func TestPullsV2ETag(t *testing.T) {
	env := newEventsV2Env(t)
	at := time.Now().Add(-5 * time.Minute).Unix()
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Kept"}, at)
	get := func(path, tag string) (int, string) {
		header := userAuth(t, env.user)
		header.Set("If-None-Match", tag)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.srv.URL+path, nil)
		require.NoError(t, err)
		req.Header = header
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("ETag")
	}
	paths := []string{"/api/v2/pulls?repo=me/mine", "/api/v2/pulls/me/mine/3"}
	tags := make(map[string]string)
	for _, path := range paths {
		var status int
		status, tags[path] = get(path, "")
		require.Equal(t, http.StatusOK, status)
	}
	_, err := env.store.PullSyncSave(env.mine, &model.PullSync{SeededAt: at, ListSyncedAt: at + 60})
	require.NoError(t, err)
	for _, path := range paths {
		status, _ := get(path, tags[path])
		assert.Equal(t, http.StatusNotModified, status, path)
	}
}

// TestPullsV2NotActive: the pull requests of a repo not active are not read:
// it is told so, not as warming, which it would be for ever, and those kept
// are not told open.
func TestPullsV2NotActive(t *testing.T) {
	env := newEventsV2Env(t)
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Kept"}, time.Now().Unix())
	env.keepPull(t, model.Pull{Number: 4, State: model.PullMerged, Title: "Ended"}, time.Now().Unix())
	env.mine.IsActive = false
	require.NoError(t, env.store.UpdateRepo(env.mine))
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	assert.Empty(t, list.Items)
	assert.Zero(t, list.Counts.Total)
	assert.Equal(t, []view.RepoError{{Repo: "me/mine", Code: "inactive"}}, list.Errors)
	assert.Equal(t, "unknown", fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3").Pull.State)
	assert.Equal(t, "merged", fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/4").Pull.State)
}

// TestPullsV2Unlisted: a pull request the lists leave out while the forge does
// not tell how it ended keeps the time it was last told of, and makes the list
// stale once that is long ago.
func TestPullsV2Unlisted(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	last := now - 5*60
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Listed", SyncedAt: 1}, now)
	env.keepPull(t, model.Pull{Number: 4, State: model.PullOpen, Title: "Left out", SyncedAt: 1, UnlistedAt: last}, now)
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	require.Len(t, list.Items, 2)
	synced := map[int64]string{list.Items[0].Number: list.Items[0].SyncedAt, list.Items[1].Number: list.Items[1].SyncedAt}
	assert.Equal(t, map[int64]string{3: view.TimeAt(now), 4: view.TimeAt(last)}, synced)
	assert.Empty(t, list.Errors)

	old := now - int64(pulls.StaleAfter/time.Second)
	env.keepPull(t, model.Pull{Number: 5, State: model.PullOpen, Title: "Left out long ago", UnlistedAt: old}, now)
	list = fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	assert.Len(t, list.Items, 3, "still told")
	assert.Equal(t, []view.RepoError{{Repo: "me/mine", Code: "stale"}}, list.Errors)
}

// TestPullsV2PermissionTaken: the pull requests kept are told by the user's
// permission of now, whatever they read before.
func TestPullsV2PermissionTaken(t *testing.T) {
	env := newEventsV2Env(t)
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Kept"}, time.Now().Unix())
	env.withBoard(t)
	require.Len(t, fetchJSON[view.PullList](t, env, "/api/v2/pulls").Items, 1)
	fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3")

	env.perm(t, env.mine, false)
	assert.Empty(t, fetchJSON[view.PullList](t, env, "/api/v2/pulls").Items)
	for _, path := range []string{"/api/v2/pulls?repo=me/mine", "/api/v2/pulls/me/mine/3"} {
		resp := env.fetch(t, path)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}

// TestPullsV2Reviews: the reviews of a pull request are told in the list and on
// its page to who may read its repo only; when they were read alone is no
// change, and nothing is told of those not read yet.
func TestPullsV2Reviews(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	reviewed := model.Pull{
		Number: 3, State: model.PullOpen, Title: "Kept", ReviewOf: 5, ReviewReadAt: now - 60, OpenThreads: 2,
		Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown, ConflictSince: 50,
		Reviewers: []model.PullReviewer{
			{Login: "o/team", Team: true, Requested: true},
			{Login: "asked", Requested: true},
			{Login: "asks", UnansweredSince: 4},
			{Login: "approver", State: model.PullReviewApproved, StateAt: 60},
			{Login: "objector", State: model.PullReviewChangesRequested, StateAt: 70, Requested: true},
		},
	}
	env.keepPull(t, reviewed, now)
	env.keepPull(t, model.Pull{Number: 4, State: model.PullOpen, Title: "Not read", BaseRef: "main"}, now)
	// as of a forge that never tells whether one merges: a push makes that no news
	reset, err := env.store.PullsBasePushed(env.mine, "main", now)
	require.NoError(t, err)
	require.EqualValues(t, 1, reset)
	env.withBoard(t)

	pull := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3").Pull
	assert.Equal(t, []view.PullReviewer{
		{Login: "objector", State: "changes_requested", ReviewedAt: view.TimeAt(70), Requested: true},
		{Login: "approver", State: "approved", ReviewedAt: view.TimeAt(60)},
		{Login: "asked", Requested: true},
		{Login: "o/team", Team: true, Requested: true},
	}, pull.Reviewers)
	require.NotNil(t, pull.ThreadsOpen)
	assert.Equal(t, 2, *pull.ThreadsOpen)
	assert.Equal(t, []string{"unknown", "unknown", view.TimeAt(50), view.TimeAt(now - 60)},
		[]string{pull.Mergeable, pull.MergeState, pull.ConflictSince, pull.ReviewsReadAt})
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls")
	require.Len(t, list.Items, 2)
	for _, p := range list.Items {
		if p.Number == 4 {
			assert.Zero(t, p.PullReviewView)
		} else {
			assert.Equal(t, pull.PullReviewView, p.PullReviewView)
		}
	}

	raw := fetchJSON[struct {
		Items []map[string]any `json:"items"`
	}](t, env, "/api/v2/pulls")
	for _, p := range raw.Items {
		_, told := p["threads_open"]
		assert.Equal(t, p["number"] == 3.0, told, "what is not known is not told to be none")
		for _, field := range []string{"mergeable", "merge_state"} {
			_, told := p[field]
			assert.Equal(t, p["number"] == 3.0, told, field)
		}
	}

	env.perm(t, env.mine, false)
	assert.Empty(t, fetchJSON[view.PullList](t, env, "/api/v2/pulls").Items)
	resp := env.fetch(t, "/api/v2/pulls/me/mine/3")
	resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// TestPullsV2Turn: of an open pull request it is told what it waits for and who
// owes what, in the list and on its page; person keeps those one has to do with.
func TestPullsV2Turn(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	turn := model.PullTurn{
		Group: model.PullGroupAwaitingReview, MoverRole: model.PullRoleReviewer, Movers: []string{"Bert"}, WaitingSince: 60,
		Also: []model.PullTag{model.PullTagBehind}, Tasks: []model.PullTask{{Login: "Bert", Kind: model.PullTaskReReview, Since: 60}, {Login: "carl", Kind: model.PullTaskReview}},
		Reviews: model.PullReviewsRead, FlipAt: now + 60,
	}
	env.keepPull(t, model.Pull{
		Number: 3, State: model.PullOpen, Title: "Kept", Author: "anna", ReviewOf: 5, ReviewReadAt: now, PullTurn: turn,
		Reviewers: []model.PullReviewer{
			{Login: "Bert", State: model.PullReviewCommented, StateAt: 50},
			{Login: "carl", Requested: true},
			{Login: "eve", Avatar: "pic", UnansweredSince: 80},
			{Login: "fred", State: model.PullReviewChangesRequested, UnansweredSince: 70},
		},
	}, now)
	env.keepPull(t, model.Pull{
		Number: 4, State: model.PullOpen, Title: "Bump", Author: "dep[bot]",
		Reviews: model.PullReviewsUnread, Group: model.PullGroupReadyRed, MoverRole: model.PullRoleAuthor, Orphan: model.PullOrphanBotAuthor, WaitingSince: 40,
	}, now)
	env.keepPull(t, model.Pull{Number: 5, State: model.PullMerged, Title: "Ended", Author: "anna", PullTurn: turn}, now)
	env.withBoard(t)

	pull := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3").Pull
	assert.Equal(t, view.PullTurnView{
		Group: "awaiting_review", MoverRole: "reviewer", Movers: []string{"Bert"}, WaitingSince: view.TimeAt(60), Also: []string{"behind"},
		Unanswered: []view.PullUnanswered{{Login: "fred", Since: view.TimeAt(70)}, {Login: "eve", Avatar: "pic", Since: view.TimeAt(80)}},
	}, pull.PullTurnView)
	tasks := make(map[string][2]string)
	for _, r := range pull.Reviewers {
		tasks[r.Login] = [2]string{r.Task, r.TaskSince}
	}
	assert.Equal(t, map[string][2]string{"Bert": {"re_review", view.TimeAt(60)}, "carl": {"review", ""}, "fred": {}}, tasks)
	ended := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/5").Pull
	assert.Zero(t, ended.PullTurnView, "it waits for nothing")
	assert.Empty(t, ended.Reviews)

	numbers := func(query string) (numbers []int64) {
		list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?"+query)
		assert.Equal(t, 2, list.Counts.Total)
		assert.EqualValues(t, 2*24*60*60, list.ReviewersSilentAfterS)
		for _, p := range list.Items {
			numbers = append(numbers, p.Number)
			if p.Number == 3 {
				assert.Equal(t, pull.PullTurnView, p.PullTurnView)
				assert.False(t, p.AuthorBot)
				assert.Equal(t, "read", p.Reviews)
			} else {
				assert.True(t, p.AuthorBot, "by its name")
				assert.Equal(t, "unread", p.Reviews)
				assert.Equal(t, "bot_author", p.Orphan)
			}
		}
		slices.Sort(numbers)
		return numbers
	}
	assert.Equal(t, []int64{3, 4}, numbers(""))
	for _, login := range []string{"anna", "bert", "carl", "eve", "FRED", "@bert", "%20Bert%20"} {
		assert.Equal(t, []int64{3}, numbers("person="+login), login)
	}
	assert.Equal(t, []int64{3}, numbers("author=@ANNA"))
	assert.Empty(t, numbers("person=dora"))
	assert.Empty(t, numbers("person=eve&author=dep[bot]"))

	// of who asks, whatever they ask for
	moves := func(query string) int { return fetchJSON[view.PullList](t, env, "/api/v2/pulls?"+query).Moves }
	assert.Zero(t, moves(""))
	for _, query := range []string{"", "author=anna", "person=dora"} {
		assert.Equal(t, 1, fetchJSON[view.PullList](t, env, "/api/v2/pulls?"+query).Nobody, "of all in scope: %s", query)
	}
	owed := turn
	owed.Tasks = []model.PullTask{{Login: "ME", Kind: model.PullTaskReview}}
	env.keepPull(t, model.Pull{Number: 6, State: model.PullOpen, Title: "Asked", Author: "anna", PullTurn: owed}, now)
	env.keepPull(t, model.Pull{
		Number: 7, State: model.PullOpen, Title: "Mine", Author: "me", Group: model.PullGroupConflicts, MoverRole: model.PullRoleAuthor, Movers: []string{"me"},
	}, now)
	env.keepPull(t, model.Pull{
		Number: 8, State: model.PullOpen, Title: "Waits", Author: "anna", Group: model.PullGroupMainRed, MoverRole: model.PullRoleMainOwner, Movers: []string{"me"},
	}, now)
	env.views.Board.Changed(env.mine.ID)
	require.Eventually(t, func() bool { return moves("") == 2 }, 5*time.Second, 5*time.Millisecond)
	for _, query := range []string{"author=anna", "person=dora", "number=3"} {
		assert.Equal(t, 2, moves(query), query)
	}

	silent := turn
	silent.Reviews = model.PullReviewsUnsupported
	env.keepPull(t, model.Pull{Number: 9, State: model.PullOpen, Title: "Elsewhere", Author: "anna", PullTurn: silent}, now)
	silent.Reviews = model.PullReviewsUnread
	env.keepPull(t, model.Pull{Number: 10, State: model.PullOpen, Title: "New", Author: "anna", PullTurn: silent}, now)
	env.views.Board.Changed(env.mine.ID)
	require.Eventually(t, func() bool {
		all := fetchJSON[view.PullList](t, env, "/api/v2/pulls")
		of := make(map[model.PullReviews]int)
		for _, p := range all.Items {
			of[model.PullReviews(p.Reviews)]++
		}
		mine := fetchJSON[view.PullList](t, env, "/api/v2/pulls?person=me")
		return of[model.PullReviewsUnsupported] == 1 && of[model.PullReviewsUnread] > 0 &&
			mine.ReviewsUnsupported == 1 && mine.ReviewsUnread == len(all.Items)-1-of[model.PullReviewsRead]
	}, 5*time.Second, 5*time.Millisecond, "whatever is asked for")
}

// TestPullsV2ReviewStale: that one pull request is told as it was a while ago,
// the reads going well, is told of it, not of its repo.
func TestPullsV2ReviewStale(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	old := now - int64(pulls.StaleAfter/time.Second) - 1
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, Title: "Computed for long", ReviewOf: 5, ReviewReadAt: now, MergeResetAt: old}, now)
	env.keepPull(t, model.Pull{Number: 4, State: model.PullOpen, Title: "Known", ReviewOf: 5, ReviewReadAt: now}, now)
	require.NoError(t, env.store.PullReviewSyncSave(env.mine, &model.PullReviewSync{RepoID: env.mine.ID, Asks: 1, DueAt: now + 60, MergesAt: now}, now))
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls")
	assert.Empty(t, list.Errors)
	require.Len(t, list.Items, 2)
	for _, p := range list.Items {
		assert.Equal(t, p.Number == 3, p.ReviewsStale, p.Number)
		assert.Equal(t, p.ReviewsStale, fetchJSON[view.PullDetail](t, env, fmt.Sprintf("/api/v2/pulls/me/mine/%d", p.Number)).Pull.ReviewsStale)
	}
}

// TestPullsV2ReviewsStale: a repo whose reviews the forge fails to tell for long
// is told so, its pull requests still listed; whether one merges is told though
// its reviews are not known.
func TestPullsV2ReviewsStale(t *testing.T) {
	env := newEventsV2Env(t)
	now := time.Now().Unix()
	env.keepPull(t, model.Pull{
		Number: 3, State: model.PullOpen, Title: "Kept", ConflictSince: 50, BehindSince: 60,
		Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts, SyncedAt: now,
	}, now)
	sync := &model.PullReviewSync{RepoID: env.mine.ID, Asks: 1, DueAt: now + 60, MergesAt: now, Error: "no", ErrorAt: now - 60}
	require.NoError(t, env.store.PullReviewSyncSave(env.mine, sync, now))
	env.withBoard(t)
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls")
	assert.Empty(t, list.Errors)
	require.Len(t, list.Items, 1)
	assert.Equal(t, view.PullReviewView{
		Mergeable: "no", MergeState: "conflicts", ConflictSince: view.TimeAt(50), BehindSince: view.TimeAt(60),
	}, list.Items[0].PullReviewView)

	sync.ErrorAt = now - int64(pulls.StaleAfter/time.Second)
	require.NoError(t, env.store.PullReviewSyncSave(env.mine, sync, now))
	env.views.Board.Changed(env.mine.ID)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		list := fetchJSON[view.PullList](t, env, "/api/v2/pulls")
		assert.Equal(c, []view.RepoError{{Repo: "me/mine", Code: "reviews_stale"}}, list.Errors)
		assert.Len(c, list.Items, 1)
	}, 5*time.Second, 10*time.Millisecond)
}

// TestPullsV2Failing: a pull request whose head fails while it runs is to be fixed since
// it was seen to, in the list, its counts, on its page and in the counts of its repo; the
// end of the run moves none of it.
func TestPullsV2Failing(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seedPulls(t)
	env.pulls(t, "/api/v2/pulls?repo=me/mine") // read from the forge
	was := fetchJSON[view.RepoStateList](t, env, "/api/v2/repos/state?repo=me/mine").Items[0]
	require.Equal(t, []int{3, 1}, []int{*was.PullsOpen, *was.PullsRed})

	step := ps["d1"].Workflows[0].Children[0]
	step.State = model.StatusFailure
	require.NoError(t, env.store.StepUpdate(step))
	env.observeHead(env.mine, ps["d1"])
	row, err := env.store.PullFind(env.mine.ID, 12)
	require.NoError(t, err)
	require.NotZero(t, row.HeadFailingAt)
	_, _, err = env.store.PullApply(env.mine, 12, 0, func(row *model.Pull) bool {
		row.HeadFailingAt = 5000 // no other time of it
		return true
	}, nil)
	require.NoError(t, err)

	told := func(also []string) {
		t.Helper()
		list := env.pulls(t, "/api/v2/pulls?repo=me/mine")
		assert.Equal(t, view.PullCounts{FixCI: 2, RerunCI: 1, Total: 3}, list.Counts)
		i := slices.IndexFunc(list.Items, func(p view.PullView) bool { return p.Number == 12 })
		page := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/12").Pull
		for of, p := range map[string]view.PullView{"the list": list.Items[i], "its page": page} {
			assert.Equal(t, []any{view.BucketFixCI, view.TimeAt(5000), "ready_red"}, []any{p.Bucket, p.Since, p.Group}, of)
			assert.Equal(t, also, p.Also, of)
		}
		state := fetchJSON[view.RepoStateList](t, env, "/api/v2/repos/state?repo=me/mine").Items[0]
		assert.Equal(t, []int{3, 2}, []int{*state.PullsOpen, *state.PullsRed})
	}
	told([]string{"ci_running"})

	ps["d1"].Status, ps["d1"].Finished = model.StatusFailure, 9000
	require.NoError(t, env.store.UpdatePipeline(ps["d1"]))
	env.observeHead(env.mine, ps["d1"])
	told(nil)
}

func TestPullsV2OfTheUsersRepos(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	list := env.pulls(t, "/api/v2/pulls")
	// those the user has a permission on: mine
	assert.Len(t, list.Items, 3)
	assert.Empty(t, list.Errors)

	resp := env.fetch(t, "/api/v2/pulls?repo=other/theirs")
	resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a repo the user may not read")
}

func TestPullV2(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seedPulls(t)
	env.pulls(t, "/api/v2/pulls?repo=me/mine") // read from the forge

	d := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/10")
	assert.Equal(t, "open", d.Pull.State)
	assert.Equal(t, view.BucketFixCI, d.Pull.Bucket)
	assert.Equal(t, 2, d.Pull.Attempt)
	require.Len(t, d.Commits, 3)
	shas := []string{d.Commits[0].SHA, d.Commits[1].SHA, d.Commits[2].SHA}
	assert.Equal(t, []string{"c1", "c2", "c3"}, shas, "the oldest first, the head last")
	assert.True(t, d.Commits[2].IsHead)
	assert.False(t, d.Commits[1].IsHead)
	assert.Equal(t, "commit c2", d.Commits[1].Title)

	c2 := d.Commits[1].Attempts
	require.Len(t, c2, 2)
	assert.Equal(t, []int{1, 2}, []int{c2[0].Attempt, c2[1].Attempt})
	assert.Equal(t, ps["c2"].ID, c2[0].Pipeline.ID)
	mtr := c2[1].Workflows[1]
	assert.Equal(t, "mtr", mtr.Name)
	assert.True(t, mtr.Flaky, "failed, then passed on the same commit")
	assert.False(t, c2[0].Workflows[1].Flaky)
	require.NotNil(t, c2[0].Workflows[1].FailedStep)
	assert.Equal(t, "test", c2[0].Workflows[1].FailedStep.Name)
	assert.Equal(t, []string{"test"}, c2[0].Workflows[1].FailedStepNames)
	require.NotNil(t, c2[0].Workflows[1].DurationS)
	assert.EqualValues(t, 300, *c2[0].Workflows[1].DurationS)

	c3 := d.Commits[2].Attempts
	require.Len(t, c3, 2)
	assert.False(t, c3[0].Superseded, "killed, then run again on the same commit: no push replaced it")
	assert.False(t, c3[1].Superseded)

	assert.Equal(t, []string{"lint", "build", "mtr"}, d.Rows, "what fails on the head first")

	// the author's picture: none from the forge, so the head pipeline's (its author is the pull request's)
	assert.Equal(t, "https://avatars.example.test/me", d.Pull.AuthorAvatar)
	running := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/12")
	assert.Equal(t, "https://forge.example.test/avatars/me", running.Pull.AuthorAvatar, "the forge's own")
}

func TestPullV2HeadWithoutPipelines(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	env.pulls(t, "/api/v2/pulls?repo=me/mine") // read from the forge
	d := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/11")
	assert.Equal(t, view.BucketRerunCI, d.Pull.Bucket)
	require.Len(t, d.Commits, 1)
	assert.Equal(t, view.PullCommit{SHA: "c9", IsHead: true, Attempts: []view.PullAttempt{}}, d.Commits[0])
	assert.Equal(t, []string{}, d.Rows)
}

func TestPullV2NotOpen(t *testing.T) {
	env := newEventsV2Env(t)
	ps := env.seedPulls(t)
	d := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/99")
	assert.Equal(t, "unknown", d.Pull.State, "only its pipelines tell of it")
	assert.Equal(t, "Pull 99", d.Pull.Title)
	assert.Equal(t, "me", d.Pull.Author)
	assert.Equal(t, "https://avatars.example.test/me", d.Pull.AuthorAvatar, "its newest pipeline's author's")
	assert.Equal(t, "e1", d.Pull.HeadSHA)
	assert.Equal(t, "feat/x", d.Pull.SourceBranch)
	assert.Equal(t, view.BucketGreen, d.Pull.Bucket)
	require.NotNil(t, d.Pull.Head)
	assert.Equal(t, ps["closed"].ID, d.Pull.Head.ID)

	for path, code := range map[string]int{
		"/api/v2/pulls/me/mine/98":      http.StatusNotFound,
		"/api/v2/pulls/me/mine/x":       http.StatusBadRequest,
		"/api/v2/pulls/me/mine/0":       http.StatusBadRequest,
		"/api/v2/pulls/other/theirs/10": http.StatusNotFound,
		"/api/v2/pulls/me/nothere/10":   http.StatusNotFound,
	} {
		resp := env.fetch(t, path)
		resp.Body.Close()
		assert.Equal(t, code, resp.StatusCode, path)
	}
}

// TestPullV2Ended: a pull request that was open keeps its page once it is
// not, with how it ended, and leaves the list.
func TestPullV2Ended(t *testing.T) {
	env := newEventsV2Env(t)
	env.seedPulls(t)
	require.Len(t, env.pulls(t, "/api/v2/pulls?repo=me/mine").Items, 3)

	env.forgePulls = func(*model.Repo) ([]*model.PullRequest, error) { return nil, nil }
	env.syncPulls(t, map[int64]*forge_types.PullRequest{
		10: {PullRequest: model.PullRequest{Index: "10", Title: "Fix the join", HeadSHA: "c3", UpdatedAt: 600}, State: model.PullMerged, MergedAt: 600, ClosedAt: 600},
		11: {PullRequest: model.PullRequest{Index: "11", Title: "Bump a pin", HeadSHA: "c9", UpdatedAt: 600}, State: model.PullClosed, ClosedAt: 600},
	})
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	require.Len(t, list.Items, 1)
	assert.EqualValues(t, 12, list.Items[0].Number, "the forge does not tell how it ended: open still")
	for number, state := range map[int]string{10: "merged", 11: "closed", 12: "open"} {
		d := fetchJSON[view.PullDetail](t, env, fmt.Sprintf("/api/v2/pulls/me/mine/%d", number))
		assert.Equal(t, state, d.Pull.State, number)
		assert.NotEmpty(t, d.Pull.SyncedAt, number)
	}
	merged := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/10")
	assert.Len(t, merged.Commits, 3, "with its pipelines")

	env.forgePulls = func(*model.Repo) ([]*model.PullRequest, error) {
		return []*model.PullRequest{{Index: "12", Title: "Spill", Author: "me", Draft: true, HeadSHA: "d1", UpdatedAt: 700}}, nil
	}
	env.syncPulls(t, nil)
	draft := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/12")
	assert.Equal(t, "open", draft.Pull.State)
	assert.True(t, draft.Pull.Draft)
}

// TestPullV2NestedOwner: the owner of a repo may hold slashes, as GitLab's
// groups do.
func TestPullV2NestedOwner(t *testing.T) {
	env := newEventsV2Env(t)
	nested := &model.Repo{
		UserID: env.user.ID, ForgeRemoteID: "r-nested", Owner: "grp/sub", Name: "proj",
		FullName: "grp/sub/proj", IsActive: true, ForgeVisibility: model.VisibilityPrivate,
	}
	require.NoError(t, env.store.CreateRepo(nested))
	env.perm(t, nested, true)
	ok := model.StatusSuccess
	p := env.makePipeline(t, nested, pullPipeline("5", "n1", ok), wf{"build", ok})
	d := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/grp/sub/proj/5")
	assert.Equal(t, "grp/sub/proj", d.Pull.Repo)
	require.NotNil(t, d.Pull.Head)
	assert.Equal(t, p.ID, d.Pull.Head.ID)

	for _, path := range []string{"/api/v2/pulls/proj/5", "/api/v2/pulls/5", "/api/v2/pulls/grp//proj/5"} {
		resp := env.fetch(t, path)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}

func TestHeadsV2(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	ok, fail := model.StatusSuccess, model.StatusFailure
	push := func(commit string, status model.StatusValue) model.Pipeline {
		return model.Pipeline{Event: model.EventPush, Branch: "main", Commit: commit, Status: status, Message: "push " + commit}
	}
	green := env.makePipeline(t, env.mine, push("a1", ok), wf{"build", ok})
	firstRed := env.makePipeline(t, env.mine, push("a2", fail), wf{"build", fail})
	superseded := push("a3", model.StatusKilled)
	superseded.CancelInfo = &model.CancelInfo{SupersededBy: 99}
	env.makePipeline(t, env.mine, superseded, wf{"build", model.StatusKilled})
	newest := env.makePipeline(t, env.mine, push("a4", fail), wf{"build", ok}, wf{"mtr", fail})
	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventPush, Branch: "dev", Commit: "b1", Status: fail}, wf{"build", fail})
	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventPull, Branch: "main", Commit: "b2", Status: fail, PullRequest: "3"}, wf{"build", fail})

	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true, NextExec: 2000}, model.ChangedBy{}))
	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "off", RepoID: env.mine.ID, Schedule: "@daily", Enabled: false}, model.ChangedBy{}))
	off := env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "off", Branch: "main", Commit: "a1", Status: fail}, wf{"build", fail})
	nightly := env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "nightly", Branch: "main", Commit: "a4", Status: ok}, wf{"build", ok})

	list := fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine")
	require.Len(t, list.Items, 3, "the branch and the crons")
	branch, cron := list.Items[0], list.Items[1]
	assert.False(t, cron.Disabled)

	assert.Equal(t, view.HeadBranch, branch.Kind)
	assert.Equal(t, "main", branch.Name)
	assert.Equal(t, view.HeadRed, branch.State)
	ids := make([]int64, 0, len(branch.Runs))
	for _, r := range branch.Runs {
		ids = append(ids, r.ID)
	}
	assert.Equal(t, []int64{green.ID, firstRed.ID, newest.ID}, ids, "the pushes to main, the oldest first, without the superseded one")
	require.NotNil(t, branch.RedSince)
	assert.Equal(t, firstRed.ID, branch.RedSince.ID)
	require.NotNil(t, branch.LastGreen)
	assert.Equal(t, green.ID, branch.LastGreen.ID)
	require.Len(t, branch.FailedSteps, 1)
	assert.Equal(t, "mtr", branch.FailedSteps[0].Workflow)
	assert.Equal(t, "push a4", branch.Runs[2].Title)
	require.NotNil(t, branch.Runs[2].DurationS)
	assert.EqualValues(t, 600, *branch.Runs[2].DurationS)

	assert.Equal(t, view.HeadCron, cron.Kind)
	assert.Equal(t, "nightly", cron.Name)
	assert.Equal(t, "main", cron.Branch, "the repo's default branch")
	assert.Empty(t, cron.Schedule, "the user may only read: no schedule")
	assert.Empty(t, cron.NextAt)
	assert.Equal(t, view.HeadGreen, cron.State)
	assert.Nil(t, cron.RedSince)
	require.Len(t, cron.Runs, 1)
	assert.Equal(t, nightly.ID, cron.Runs[0].ID)
	assert.Equal(t, []view.StepView{}, cron.FailedSteps)
	assert.Equal(t, &view.HeadCommit{SHA: "a4", Author: branch.Commit.Author, Title: "push a4"}, branch.Commit)
	assert.Nil(t, branch.Break, "not judged yet")

	disabled := list.Items[2]
	assert.Equal(t, []any{"off", true, view.HeadNone, off.ID}, []any{disabled.Name, disabled.Disabled, disabled.State, disabled.Runs[0].ID}, "neither red nor gone")
	assert.Nil(t, disabled.RedSince)
	assert.Nil(t, disabled.Missed)
	assert.Empty(t, disabled.FailedSteps)
	assert.Zero(t, disabled.FailedStepsTotal)
}

// TestHeadsV2Waiting: the newest run of a row tells since when it waits for an
// agent, as the queue tells it.
func TestHeadsV2Waiting(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	run := func(status model.StatusValue) (*model.Pipeline, view.HeadView) {
		p := env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventPush, Branch: "main", Commit: "c", Status: status}, wf{"build", status})
		list := fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine")
		require.Len(t, list.Items, 1)
		return p, list.Items[0]
	}
	p, row := run(model.StatusPending)
	assert.Equal(t, view.HeadRunning, row.State)
	assert.Empty(t, row.WaitingSince, "no queue says that it waits for an agent")

	waits := make(agentWaits)
	env.views.AgentWaits = waits
	_, row = run(model.StatusPending)
	assert.Empty(t, row.WaitingSince, "it waits for something else")
	queued := time.Unix(p.Created+60, 0)
	for id := p.ID; id < p.ID+10; id++ {
		waits[id] = queued
	}
	_, row = run(model.StatusPending)
	assert.Equal(t, view.TimeAt(queued.Unix()), row.WaitingSince, "since the queue says")
	for _, status := range []model.StatusValue{model.StatusBlocked, model.StatusRunning, model.StatusSuccess} {
		_, row = run(status)
		assert.Empty(t, row.WaitingSince, status)
	}

	nightly := &model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true, NextExec: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, env.store.CronCreate(nightly, model.ChangedBy{}))
	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "nightly", Branch: "main", Commit: "c", Status: model.StatusPending}, wf{"build", model.StatusPending})
	cron := func() view.HeadView {
		for _, h := range fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine").Items {
			if h.Kind == view.HeadCron {
				return h
			}
		}
		return view.HeadView{}
	}
	assert.NotEmpty(t, cron().WaitingSince)
	nightly.Enabled = false
	require.NoError(t, env.store.CronUpdate(env.mine, nightly.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *nightly; return nil }))
	assert.True(t, cron().Disabled)
	assert.Empty(t, cron().WaitingSince, "one that is off")
}

// agentWaits are the pipelines that wait for an agent, as the queue tells them.
type agentWaits map[int64]time.Time

func (agentWaits) Waits(int64) *queue.Waits { return nil }

func (w agentWaits) WaitingForAgent(pipelineIDs []int64) map[int64]time.Time {
	found := make(map[int64]time.Time)
	for _, id := range pipelineIDs {
		if since, ok := w[id]; ok {
			found[id] = since
		}
	}
	return found
}

// TestHeadsV2Break: the red rows tell how they are broken, the default branch and
// each cron on its own, until they are green.
func TestHeadsV2Break(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	run := func(event model.WebhookEvent, commit, by string, status model.StatusValue) *model.Pipeline {
		p := model.Pipeline{Event: event, Branch: "main", Commit: commit, Status: status, Message: "Fix " + commit + " (#7)", Author: by, Sender: by}
		if event == model.EventCron {
			p.Cron, p.Message = "nightly", ""
		}
		return env.makePipeline(t, env.mine, p, wf{"build", status})
	}
	ok, fail := model.StatusSuccess, model.StatusFailure
	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true}, model.ChangedBy{}))
	run(model.EventPush, "a1", "anna", ok)
	green := run(model.EventCron, "a1", "", ok)
	run(model.EventPush, "a2", "bert", ok)
	red := run(model.EventCron, "a2", "", fail)
	moves := 0
	heads := func() (nightly, main view.HeadView) {
		_, err := env.store.PullMainJudge(env.mine)
		require.NoError(t, err)
		list := fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine")
		require.Len(t, list.Items, 2)
		moves = list.Moves
		if list.Items[0].Kind == view.HeadBranch {
			return list.Items[1], list.Items[0]
		}
		return list.Items[0], list.Items[1]
	}
	nightly, main := heads()
	assert.Nil(t, main.Break)
	require.NotNil(t, nightly.Break)
	b := nightly.Break
	assert.Equal(t, []any{"bert", false, red.ID, green.ID, int64(1)}, []any{b.Owner, b.Confirmed, b.RedSince.ID, b.LastGreen.ID, b.SuspectsTotal})
	require.Len(t, b.Suspects, 1)
	assert.Equal(t, []any{"a2", "bert", "Fix a2 (#7)", int64(7)}, []any{b.Suspects[0].Commit, b.Suspects[0].Author, b.Suspects[0].Title, b.Suspects[0].PullRequest})

	run(model.EventPush, "a3", "carl", fail)
	run(model.EventPush, "a4", "dora", fail)
	nightly, main = heads()
	assert.Equal(t, "dora", nightly.Break.Owner)
	assert.Equal(t, []any{"dora", true}, []any{main.Break.Owner, main.Break.Confirmed})

	assert.Zero(t, moves, "of others")
	run(model.EventPush, "a5", "Me", fail)
	nightly, main = heads()
	assert.Equal(t, []string{"Me", "Me"}, []string{nightly.Break.Owner, main.Break.Owner})
	assert.Equal(t, 2, moves, "of who asks")

	run(model.EventCron, "a5", "", ok)
	nightly, _ = heads()
	assert.Nil(t, nightly.Break)
	assert.Equal(t, 1, moves)
}

// TestHeadsV2OldRestart: a restart of an old push is as old as that: it neither
// makes a repaired branch red nor hides what broke since. A cron named as the
// branch is not mistaken for it.
func TestHeadsV2OldRestart(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	ok, fail := model.StatusSuccess, model.StatusFailure
	run := func(commit string, status model.StatusValue, parent *model.Pipeline) *model.Pipeline {
		p := model.Pipeline{Event: model.EventPush, Branch: "main", Commit: commit, Status: status, Author: "anna", Sender: "anna"}
		if parent != nil {
			p.Parent = parent.Number
		}
		return env.makePipeline(t, env.mine, p, wf{"build", status})
	}
	heads := func() map[string]view.HeadView {
		_, err := env.store.PullMainJudge(env.mine)
		require.NoError(t, err)
		of := make(map[string]view.HeadView)
		for _, h := range fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine").Items {
			of[h.Kind] = h
		}
		return of
	}
	run("a1", ok, nil)
	a2 := run("a2", fail, nil)
	a3 := run("a3", ok, nil)
	run("a2", fail, a2)
	main := heads()[view.HeadBranch]
	assert.Equal(t, []any{view.HeadGreen, "a3"}, []any{main.State, main.Commit.SHA})
	assert.Nil(t, main.RedSince)
	assert.Equal(t, a3.ID, main.Runs[len(main.Runs)-1].ID)

	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "main", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true}, model.ChangedBy{}))
	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "main", Branch: "main", Commit: "a3", Status: ok}, wf{"build", ok})
	a4 := run("a4", fail, nil)
	run("a2", ok, a2)
	of := heads()
	main = of[view.HeadBranch]
	assert.Equal(t, []any{view.HeadRed, a4.ID, a3.ID}, []any{main.State, main.RedSince.ID, main.LastGreen.ID})
	require.NotNil(t, main.Break)
	assert.Equal(t, "a4", main.Break.RedSince.Commit)
	assert.Equal(t, view.HeadGreen, of[view.HeadCron].State)
	assert.Nil(t, of[view.HeadCron].Break)

	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "main", Branch: "main", Commit: "a3", Status: fail}, wf{"build", fail})
	of = heads()
	assert.Equal(t, "a4", of[view.HeadBranch].Break.RedSince.Commit)
	require.NotNil(t, of[view.HeadCron].Break)
	assert.Equal(t, "a3", of[view.HeadCron].Break.RedSince.Commit)

	// the red ones are more than are read, and the last green run is a restart
	a5 := run("a5", fail, nil)
	a6 := run("a6", fail, nil)
	for range 60 {
		run("b", fail, nil)
	}
	green := run("a5", ok, a5)
	run("a2", fail, a2)
	for range 60 {
		run("c", fail, nil)
	}
	main = heads()[view.HeadBranch]
	assert.Equal(t, []any{a6.ID, green.ID, a6.ID}, []any{main.RedSince.ID, main.LastGreen.ID, main.Break.RedSince.ID})
}

// A cron's schedule and next run are told to those who may push, as its
// settings are; its row and runs to every reader.
// TestHeadsV2LongRedStreak: a red streak longer than the runs a row reads
// starts where it started, after the newest green run.
func TestHeadsV2LongRedStreak(t *testing.T) {
	env := newEventsV2Env(t)
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	push := func(status model.StatusValue) model.Pipeline {
		return model.Pipeline{Event: model.EventPush, Branch: "main", Commit: "c", Status: status}
	}
	env.makePipeline(t, env.mine, push(model.StatusFailure))
	green := env.makePipeline(t, env.mine, push(model.StatusSuccess))
	env.makePipeline(t, env.mine, push(model.StatusKilled))
	first := env.makePipeline(t, env.mine, push(model.StatusFailure))
	for range 70 {
		env.makePipeline(t, env.mine, push(model.StatusFailure))
	}
	list := fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine")
	require.Len(t, list.Items, 1)
	row := list.Items[0]
	assert.Equal(t, view.HeadRed, row.State)
	assert.Len(t, row.Runs, view.HeadRuns)
	require.NotNil(t, row.RedSince)
	assert.Equal(t, first.ID, row.RedSince.ID, "the first red after the newest green, beyond the runs read")
	require.NotNil(t, row.LastGreen)
	assert.Equal(t, green.ID, row.LastGreen.ID)

	// never green: the first red ever
	env2 := newEventsV2Env(t)
	env2.mine.Branch = "main"
	require.NoError(t, env2.store.UpdateRepo(env2.mine))
	oldest := env2.makePipeline(t, env2.mine, push(model.StatusError))
	for range 60 {
		env2.makePipeline(t, env2.mine, push(model.StatusFailure))
	}
	list = fetchJSON[view.HeadList](t, env2, "/api/v2/heads?repo=me/mine")
	require.Len(t, list.Items, 1)
	require.NotNil(t, list.Items[0].RedSince)
	assert.Equal(t, oldest.ID, list.Items[0].RedSince.ID)
	assert.Nil(t, list.Items[0].LastGreen)
}

func TestHeadsV2CronScheduleForPushers(t *testing.T) {
	env := newEventsV2Env(t)
	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "nightly", RepoID: env.mine.ID, Schedule: "@daily", Enabled: true, NextExec: 2000}, model.ChangedBy{}))
	env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventCron, Cron: "nightly", Commit: "a1", Status: model.StatusSuccess}, wf{"build", model.StatusSuccess})

	cronOf := func(header http.Header) view.HeadView {
		t.Helper()
		status, body := env.call(t, http.MethodGet, "/api/v2/heads?repo=me/mine", header, nil)
		require.Equal(t, http.StatusOK, status, string(body))
		var list view.HeadList
		require.NoError(t, json.Unmarshal(body, &list))
		require.Len(t, list.Items, 1)
		require.Len(t, list.Items[0].Runs, 1, "the runs to every reader")
		return list.Items[0]
	}
	reader := cronOf(userAuth(t, env.user))
	assert.Equal(t, "nightly", reader.Name)
	assert.Empty(t, reader.Schedule, "a reader")
	assert.Empty(t, reader.NextAt)

	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Push: true, Synced: env.synced()}))
	pusher := cronOf(userAuth(t, env.user))
	assert.Equal(t, "@daily", pusher.Schedule, "one who may push")
	assert.Equal(t, view.TimeAt(2000), pusher.NextAt)

	require.NoError(t, env.store.CronCreate(&model.Cron{Name: "off", RepoID: env.mine.ID, Schedule: "@weekly", NextExec: 2000}, model.ChangedBy{}))
	off := fetchJSON[view.HeadList](t, env, "/api/v2/heads?repo=me/mine").Items[1]
	assert.Equal(t, []string{"off", "@weekly", ""}, []string{off.Name, off.Schedule, off.NextAt}, "one that is off has no next run")
	crons, err := env.store.CronList(env.mine, &model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	require.NoError(t, env.store.CronDelete(env.mine, crons[slices.IndexFunc(crons, func(c *model.Cron) bool { return c.Name == "off" })].ID, model.ChangedBy{}))

	readBot := env.createBot(t, BotTokenRequest{Name: "reader", Scopes: []model.BotScope{model.BotScopeRead}})
	assert.Equal(t, "@daily", cronOf(botAuth(readBot.Token)).Schedule, "a bot token of one who may push, whatever its scopes")
}

// TestPullsV2AvatarOfAnotherPusher: a pull request by anna whose head
// pipeline someone else pushed does not take that someone's picture, and one
// without an author takes none.
func TestPullsV2AvatarOfAnotherPusher(t *testing.T) {
	env := newEventsV2Env(t)
	env.makePipeline(t, env.mine, pullPipeline("13", "f1", model.StatusSuccess), wf{"build", model.StatusSuccess})
	nobody := pullPipeline("14", "g1", model.StatusSuccess)
	nobody.Author, nobody.Avatar = "", "https://avatars.example.test/nobody"
	env.makePipeline(t, env.mine, nobody, wf{"build", model.StatusSuccess})
	env.forgePulls = func(*model.Repo) ([]*model.PullRequest, error) {
		return []*model.PullRequest{{Index: "13", Author: "anna", HeadSHA: "f1"}, {Index: "14", HeadSHA: "g1"}}, nil
	}
	list := env.pulls(t, "/api/v2/pulls?repo=me/mine")
	require.Len(t, list.Items, 2)
	for _, p := range list.Items {
		require.NotNil(t, p.Head, p.Number)
		assert.Empty(t, p.AuthorAvatar, p.Number)
	}
	d := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/13")
	assert.Empty(t, d.Pull.AuthorAvatar)
}

// TestPullsV2DeletedPipeline: once the newest pipeline of a head is deleted, the
// list and the page tell of the one before, with the same number of attempts.
func TestPullsV2DeletedPipeline(t *testing.T) {
	env := newEventsV2Env(t)
	reader := pulls.New(env.store, noForge, pulls.NewWriter(env.store, noForge, env.hub, nil))
	was := server.Config.Services.Pulls
	server.Config.Services.Pulls = reader
	t.Cleanup(func() { server.Config.Services.Pulls = was })
	run := func(status model.StatusValue) *model.Pipeline {
		return env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventPull, PullRequest: "3", Commit: "c", Status: status})
	}
	green, red := run(model.StatusSuccess), run(model.StatusFailure)
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, HeadSHA: "c"}, time.Now().Unix())
	require.NoError(t, pipeline.Delete(env.store, env.mine, red))
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	detail := fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3")
	require.Len(t, list.Items, 1)
	for _, v := range []view.PullView{list.Items[0], detail.Pull} {
		require.NotNil(t, v.Head)
		assert.Equal(t, green.ID, v.Head.ID)
		assert.Equal(t, 1, v.Attempt)
		assert.Equal(t, view.BucketGreen, v.Bucket)
	}
}

// TestPullsV2ManyAttempts: the page of a pull request counts the attempts on its
// head as the list does, more than it shows too.
func TestPullsV2ManyAttempts(t *testing.T) {
	env := newEventsV2Env(t)
	const attempts = view.MaxPullPipelines + 1
	for range attempts {
		env.makePipeline(t, env.mine, model.Pipeline{Event: model.EventPull, PullRequest: "3", Commit: "c", Status: model.StatusFailure})
	}
	env.keepPull(t, model.Pull{Number: 3, State: model.PullOpen, HeadSHA: "c"}, time.Now().Unix())
	list := fetchJSON[view.PullList](t, env, "/api/v2/pulls?repo=me/mine")
	require.Len(t, list.Items, 1)
	assert.Equal(t, attempts, list.Items[0].Attempt)
	assert.Equal(t, attempts, fetchJSON[view.PullDetail](t, env, "/api/v2/pulls/me/mine/3").Pull.Attempt)
}

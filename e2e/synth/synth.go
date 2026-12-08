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

// Package synth fills a store with what a busy CI server holds, for the speed
// gates and the load test: repos with their history, open pull requests with
// their head pipelines, a pipeline of hundreds of steps and a step with a big
// log.
package synth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Spec is how much is made.
type Spec struct {
	// Repos are made besides the first, which is given; every other one is
	// private, read by a stored permission.
	Repos int
	// Pipelines are made across the repos, most in the first.
	Pipelines int
	// PullsPerRepo are the open pull requests of each repo, each with a head
	// pipeline.
	PullsPerRepo int
	// BigSteps are the steps of the big pipeline, BigLogLines the lines of
	// the log of its first failed step.
	BigSteps    int
	BigLogLines int
}

// PR is the scale of a pull request's speed gates: about a minute to make
// on MariaDB.
var PR = Spec{Repos: 20, Pipelines: 10_000, PullsPerRepo: 15, BigSteps: 200, BigLogLines: 300_000}

// Full is the scale of the nightly run: the big log of 300 MB.
var Full = Spec{Repos: 20, Pipelines: 10_000, PullsPerRepo: 15, BigSteps: 200, BigLogLines: 3_000_000}

// World is what was made.
type World struct {
	Repos []*model.Repo
	// Pulls are the open pull requests of each repo, for the forge to list.
	Pulls map[int64][]*model.PullRequest
	// Big is the pipeline of Spec.BigSteps steps, BigStep its failed step
	// with the big log.
	Big     *model.Pipeline
	BigStep *model.Step
	// Took is how long it took to make.
	Took time.Duration
}

const (
	logBatch = 5_000
	// one in failEvery pipelines failed
	failEvery = 7
	// branches of the first repo's pushes
	branches = 50
	// lineBytes are the bytes of a log line, as a test runner writes them
	lineBytes = 100
)

// Seed makes spec in st. first is the repo the server's fixtures made,
// owner its owner.
func Seed(ctx context.Context, t testing.TB, st store.Store, owner *model.User, first *model.Repo, spec Spec) *World {
	t.Helper()
	started := time.Now()
	w := &World{Repos: []*model.Repo{first}, Pulls: make(map[int64][]*model.PullRequest)}
	for i := range spec.Repos {
		name := fmt.Sprintf("synth-%02d", i)
		repo := &model.Repo{
			ForgeID: first.ForgeID, ForgeRemoteID: model.ForgeRemoteID(fmt.Sprintf("synth-%d", i)), UserID: owner.ID, OrgID: first.OrgID,
			FullName: owner.Login + "/" + name, Owner: owner.Login, Name: name, Branch: "main", IsActive: true, AllowPull: true,
			Visibility: model.VisibilityPrivate, IsSCMPrivate: true,
		}
		require.NoError(t, st.CreateRepo(repo))
		require.NoError(t, st.PermUpsert(&model.Perm{UserID: owner.ID, RepoID: repo.ID, Pull: true, Push: i%2 == 0, Synced: time.Now().Unix()}))
		w.Repos = append(w.Repos, repo)
	}

	// most of the history is the first repo's, the rest spread evenly
	perRepo := spec.Pipelines / (2 * len(w.Repos))
	n := 0
	for ri, repo := range w.Repos {
		count := perRepo
		if ri == 0 {
			count = spec.Pipelines - perRepo*(len(w.Repos)-1)
		}
		for i := range count {
			seedPipeline(t, st, repo, n, i)
			n++
		}
		w.Pulls[repo.ID] = seedPulls(t, st, repo, spec.PullsPerRepo)
	}

	w.Big, w.BigStep = seedBig(t, st, first, spec.BigSteps)
	seedLog(ctx, t, st, w.BigStep, spec.BigLogLines)
	w.Took = time.Since(started)
	return w
}

// seedPipeline makes the i-th pipeline of a repo, n-th of all: pushes to
// many branches and the default one, some pull requests, some failed, every
// hundredth with a workflow of two steps.
func seedPipeline(t testing.TB, st store.Store, repo *model.Repo, n, i int) {
	t.Helper()
	now := time.Now().Unix()
	p := &model.Pipeline{
		RepoID: repo.ID, Event: model.EventPush, Branch: fmt.Sprintf("branch-%d", i%branches),
		Commit: fmt.Sprintf("%040x", n), Ref: "refs/heads/main", Status: model.StatusSuccess,
		Created: now - int64(10*(n+1)), Started: now - int64(10*(n+1)), Finished: now - int64(10*n), Message: "a commit",
	}
	switch {
	case i%10 == 0:
		p.Event, p.Ref, p.PullRequest = model.EventPull, fmt.Sprintf("refs/pull/%d/head", i%500), fmt.Sprint(i%500)
	case i%5 == 0:
		p.Branch = "main"
	}
	if i%failEvery == 0 {
		p.Status = model.StatusFailure
	}
	require.NoError(t, st.CreatePipeline(p))
	if i%100 == 0 {
		seedWorkflow(t, st, p, 2, p.Status)
	}
}

// seedPulls makes the open pull requests of a repo, numbered from 1000,
// each with a pipeline on its head: some green, some red, some running.
func seedPulls(t testing.TB, st store.Store, repo *model.Repo, count int) []*model.PullRequest {
	t.Helper()
	now := time.Now().Unix()
	pulls := make([]*model.PullRequest, 0, count)
	for i := range count {
		number := fmt.Sprint(1000 + i)
		head := fmt.Sprintf("%x%036x", repo.ID, 1000+i)
		status := []model.StatusValue{model.StatusSuccess, model.StatusFailure, model.StatusRunning}[i%3]
		p := &model.Pipeline{
			RepoID: repo.ID, Event: model.EventPull, Branch: "main", Commit: head, Ref: "refs/pull/" + number + "/head",
			Refspec: "feature-" + number + ":main", PullRequest: number, SourceBranch: "feature-" + number,
			Status: status, Created: now - 60, Started: now - 60, Message: "a change",
		}
		if status != model.StatusRunning {
			p.Finished = now - 10
		}
		require.NoError(t, st.CreatePipeline(p))
		seedWorkflow(t, st, p, 3, status)
		pulls = append(pulls, &model.PullRequest{
			Index: model.ForgeRemoteID(number), Title: "change " + number, Author: "author-" + fmt.Sprint(i%4),
			HeadSHA: head, SourceBranch: "feature-" + number, TargetBranch: "main", CreatedAt: now - 3600, UpdatedAt: now - 60,
		})
	}
	return pulls
}

// seedWorkflow gives a pipeline a workflow of steps ended as status; the
// last one fails when it failed.
func seedWorkflow(t testing.TB, st store.Store, p *model.Pipeline, steps int, status model.StatusValue) *model.Workflow {
	t.Helper()
	workflow := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: status, Started: p.Started, Finished: p.Finished}
	for s := range steps {
		state := model.StatusSuccess
		if s == steps-1 && status != model.StatusSuccess {
			state = status
		}
		workflow.Children = append(workflow.Children, &model.Step{
			UUID: fmt.Sprintf("%d-%d", p.ID, s), PipelineID: p.ID, PID: s + 2, PPID: 1, Name: fmt.Sprintf("step-%d", s),
			State: state, Started: p.Started, Finished: p.Finished,
		})
	}
	require.NoError(t, st.WorkflowsCreate([]*model.Workflow{workflow}))
	return workflow
}

// seedBig makes a failed pipeline on the default branch of steps steps in
// workflows of 40, as a big matrix runs them; its first failed step is the
// tenth.
func seedBig(t testing.TB, st store.Store, repo *model.Repo, steps int) (*model.Pipeline, *model.Step) {
	t.Helper()
	now := time.Now().Unix()
	p := &model.Pipeline{
		RepoID: repo.ID, Event: model.EventPush, Branch: "main", Commit: fmt.Sprintf("%040x", 1<<40), Ref: "refs/heads/main",
		Status: model.StatusFailure, Created: now - 900, Started: now - 900, Finished: now - 5, Message: "the big one",
	}
	require.NoError(t, st.CreatePipeline(p))
	const perWorkflow = 40
	var workflows []*model.Workflow
	pid := 1
	for wi := 0; wi*perWorkflow < steps; wi++ {
		wf := &model.Workflow{PipelineID: p.ID, PID: pid, Name: fmt.Sprintf("matrix-%d", wi), State: model.StatusSuccess, Started: p.Started, Finished: p.Finished}
		pid++
		workflows = append(workflows, wf)
		for s := wi * perWorkflow; s < min(steps, (wi+1)*perWorkflow); s++ {
			state := model.StatusSuccess
			if s == 9 || s%67 == 0 && s > 0 {
				state, wf.State = model.StatusFailure, model.StatusFailure
			}
			wf.Children = append(wf.Children, &model.Step{
				UUID: fmt.Sprintf("big-%d", s), PipelineID: p.ID, PPID: wf.PID, Name: fmt.Sprintf("test-%03d", s),
				State: state, Started: p.Started, Finished: p.Finished, ExitCode: map[bool]int{true: 1}[state == model.StatusFailure],
			})
		}
	}
	for _, wf := range workflows {
		for _, step := range wf.Children {
			step.PID = pid
			pid++
		}
	}
	require.NoError(t, st.WorkflowsCreate(workflows))
	tree, err := st.WorkflowGetTree(p)
	require.NoError(t, err)
	for _, wf := range tree {
		for _, step := range wf.Children {
			if step.Name == "test-009" {
				return p, step
			}
		}
	}
	require.FailNow(t, "the failed step of the big pipeline is not stored")
	return nil, nil
}

// seedLog writes lines lines of 100 bytes to the step's log, an assertion
// failing near the end, as a long test run's log ends.
func seedLog(ctx context.Context, t testing.TB, st store.Store, step *model.Step, lines int) {
	t.Helper()
	batch := make([]*model.LogEntry, 0, logBatch)
	for i := range lines {
		text := fmt.Sprintf("%09d synthetic test output line padded to one hundred bytes ", i)
		if i == lines-lines/50 {
			text = "FAIL: TestSynthetic: expected 1, got 2 "
		}
		for len(text) < lineBytes-1 {
			text += "."
		}
		batch = append(batch, &model.LogEntry{StepID: step.ID, Line: i, Time: int64(i / 1000), Data: []byte(text)})
		if len(batch) == logBatch || i == lines-1 {
			require.NoError(t, st.LogAppend(ctx, step, batch))
			batch = batch[:0]
		}
	}
}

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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

func failingPipeline(steps int, name string) *model.Pipeline {
	w := &model.Workflow{ID: 10, Name: name}
	for i := range steps {
		w.Children = append(w.Children, &model.Step{
			ID: int64(100 + i), Name: name, State: model.StatusFailure, Started: 100, Finished: 160, ExitCode: 2,
			Error: strings.Repeat("e", 500),
		})
	}
	w.Children = append(w.Children, &model.Step{ID: 99, Name: "flaky", State: model.StatusFailure, Failure: model.FailureIgnore})
	return &model.Pipeline{ID: 1, Number: 3, Event: model.EventPush, Status: model.StatusFailure, Workflows: []*model.Workflow{w}}
}

func TestPipelineViewFailed(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r", ForgeURL: "https://forge.example.test/o/r"}
	v := newPipelineView(repo, failingPipeline(8, "test"), pipelineInputs{links: repoLinks{host: "https://ci"}, now: time.Now()})
	assert.Equal(t, 8, v.StepsFailed, "every failure counted")
	require.Len(t, v.FailedSteps, MaxFailedSteps, "the first of them told")
	assert.Equal(t, int64(100), v.FailedSteps[0].ID)
	assert.Empty(t, v.FailedSteps[0].Error, "without its error")
	assert.Equal(t, 2, *v.FailedSteps[0].ExitCode)
	assert.Equal(t, int64(60), *v.FailedSteps[0].DurationS)
	assert.Equal(t, "https://ci/r/o/r/p/3", v.URL)
	old := newPipelineView(repo, failingPipeline(1, "test"), pipelineInputs{links: repoLinks{host: "https://ci", old: true}, now: time.Now()})
	assert.Equal(t, "https://ci/legacy/repos/7/pipeline/3", old.URL, "the old UI's page when the new one is not served")
	nested := &model.Repo{ID: 8, FullName: "grp/sub/r"}
	assert.Equal(t, "https://ci/r/grp%2Fsub/r/p/3", newPipelineView(nested, failingPipeline(1, "test"), pipelineInputs{links: repoLinks{host: "https://ci"}, now: time.Now()}).URL,
		"an owner with slashes")
	assert.Empty(t, v.CommitURL, "a forge that tells no links")
	assert.Empty(t, v.PullRequestURL, "not a pull request")

	sum := newSummary(repo, failingPipeline(1, "test"), pipelineInputs{now: time.Now()}, 42)
	assert.Equal(t, int64(42), sum.EventID)
	steps := sum.Workflows[0].Steps
	require.Len(t, steps, 2)
	assert.Len(t, []rune(steps[0].Error), MaxText, "the error cut")
	assert.True(t, steps[1].Ignored)
}

func TestSummaryPIDs(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	// the pids of a pipeline whose workflow 2 was not selected
	p := &model.Pipeline{ID: 1, Number: 3, Status: model.StatusSuccess, Workflows: []*model.Workflow{
		{ID: 10, PID: 1, Name: "build", Children: []*model.Step{{ID: 100, PID: 2, PPID: 1, Name: "compile"}}},
		{ID: 11, PID: 3, Name: "test", Children: []*model.Step{
			{ID: 101, PID: 5, PPID: 3, Name: "unit"}, {ID: 102, PID: 4, PPID: 3, Name: "clone"},
		}},
	}}
	sum := newSummary(repo, p, pipelineInputs{now: time.Now()}, 1)
	require.Len(t, sum.Workflows, 2)
	assert.Equal(t, []int{1, 3}, []int{sum.Workflows[0].PID, sum.Workflows[1].PID})
	require.Len(t, sum.Workflows[1].Steps, 2)
	assert.Equal(t, 2, sum.Workflows[0].Steps[0].PID)
	assert.Equal(t, []int{5, 4}, []int{sum.Workflows[1].Steps[0].PID, sum.Workflows[1].Steps[1].PID}, "as the workflow lists them")

	body, err := json.Marshal(sum.Workflows[1])
	require.NoError(t, err)
	assert.Contains(t, string(body), `"pid":3`)
	assert.Contains(t, string(body), `"pid":5`)
}

// A workflow tells its agent, and that it is stopping from the cancel of its
// pipeline until it ends.
func TestSummaryAgentAndStopping(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	summaryOf := func(status model.StatusValue) []WorkflowView {
		p := &model.Pipeline{ID: 1, Status: status, Finished: 1000, Workflows: []*model.Workflow{
			{ID: 10, State: model.StatusRunning, AgentID: 4},
			{ID: 11, State: model.StatusPending},
			{ID: 12, State: model.StatusKilled, AgentID: 5},
		}}
		return newSummary(repo, p, pipelineInputs{now: time.Now(), agents: map[int64]string{4: "amd64-1"}}, 1).Workflows
	}
	for _, status := range []model.StatusValue{model.StatusKilled, model.StatusCanceled} {
		w := summaryOf(status)
		assert.Equal(t, &AgentView{ID: 4, Name: "amd64-1"}, w[0].Agent)
		assert.Nil(t, w[1].Agent, "no agent took it")
		assert.Equal(t, &AgentView{ID: 5}, w[2].Agent, "an agent gone")
		assert.Equal(t, []bool{true, true, false}, []bool{w[0].Stopping, w[1].Stopping, w[2].Stopping})
		assert.Equal(t, TimeAt(1000), w[0].StoppingSince)
		assert.Empty(t, w[2].StoppingSince)
	}
	for _, w := range summaryOf(model.StatusRunning) {
		assert.False(t, w.Stopping, "not canceled")
	}
}

type agentNameReads struct {
	names map[int64]string
	err   error
	asked [][]int64
}

func (r *agentNameReads) AgentNames(ids ...int64) (map[int64]string, error) {
	r.asked = append(r.asked, ids)
	return r.names, r.err
}

// The names of agents are read once in a while, those of agents gone too.
func TestAgentNamesKept(t *testing.T) {
	var n agentNames
	now := time.Now()
	workflows := []*model.Workflow{{AgentID: 4}, {AgentID: 5}, {AgentID: 4}, {}}
	r := &agentNameReads{err: errors.New("database away")}
	assert.Empty(t, n.of(r, workflows, now))

	r = &agentNameReads{names: map[int64]string{4: "amd64-1"}}
	want := map[int64]string{4: "amd64-1", 5: ""}
	assert.Equal(t, want, n.of(r, workflows, now))
	assert.Equal(t, want, n.of(r, workflows, now.Add(agentNameTTL-time.Second)))
	assert.Equal(t, [][]int64{{4, 5}}, r.asked)
	n.of(r, workflows, now.Add(agentNameTTL))
	assert.Len(t, r.asked, 2, "read again")

	r.err = errors.New("database away")
	assert.Equal(t, want, n.of(r, workflows, now.Add(3*agentNameTTL)), "the names kept stand")
}

func TestPipelineViewLinks(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	p := &model.Pipeline{
		ID: 1, Number: 3, Event: model.EventPull, Commit: "abc", PullRequest: "12", Status: model.StatusRunning,
		ForgeURL: "https://forge.example.test/o/r/pull/12", Title: "a title\nmore",
	}
	l := repoLinks{host: "https://ci", commitURL: func(r *model.Repo, sha string) string {
		return fmt.Sprintf("https://forge.example.test/%s/commit/%s", r.FullName, sha)
	}}
	v := newPipelineView(repo, p, pipelineInputs{links: l, now: time.Now()})
	assert.Equal(t, "https://forge.example.test/o/r/commit/abc", v.CommitURL)
	assert.Equal(t, "https://forge.example.test/o/r/pull/12", v.PullRequestURL)
	assert.Equal(t, "a title", v.Title)
	assert.Equal(t, "12", v.PullRequest)
}

func TestETagIgnoresTheEventAndTheETA(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	p := failingPipeline(1, "test")
	p.Status, p.Started = model.StatusRunning, time.Now().Add(-time.Minute).Unix()
	a := newSummary(repo, p, pipelineInputs{typical: 10 * time.Minute, now: time.Now()}, 1)
	b := newSummary(repo, p, pipelineInputs{typical: 10 * time.Minute, now: time.Now().Add(30 * time.Second)}, 2)
	require.NotNil(t, a.ETAS)
	assert.NotEqual(t, *a.ETAS, *b.ETAS)
	assert.Equal(t, a.ETag(), b.ETag(), "another event, another ETA: the same pipeline")
	assert.Equal(t, int64(1), a.EventID, "the summary itself keeps them")

	p.Status = model.StatusKilled
	c := newSummary(repo, p, pipelineInputs{now: time.Now()}, 1)
	assert.NotEqual(t, a.ETag(), c.ETag(), "a change of the pipeline")

	pageA := &PipelinePage{Items: []PipelineView{a.PipelineView}, EventID: 1}
	pageB := &PipelinePage{Items: []PipelineView{b.PipelineView}, EventID: 9}
	assert.Equal(t, pageA.ETag(), pageB.ETag())
	assert.NotNil(t, pageA.Items[0].ETAS, "the page itself keeps it")
}

// TestWaitResultIsSmall: the result of a wait fits 4 KiB with names as long
// as an event keeps them, a long title and the failed steps it tells of.
func TestWaitResultIsSmall(t *testing.T) {
	long := strings.Repeat("ü", events.MaxNameBytes/2)
	repo := &model.Repo{ID: 7, FullName: long, ForgeURL: "https://forge.example.test/" + strings.Repeat("o", 100)}
	p := failingPipeline(MaxFailedSteps+3, long)
	p.ID, p.Number, p.Branch, p.Title, p.Started, p.Finished = 1<<62, 1<<62, long, long, 1<<40, 1<<41
	p.Event, p.PullRequest, p.ForgeURL, p.Commit, p.Author = model.EventPull, "123456789", "https://forge.example.test/"+strings.Repeat("p", 200), strings.Repeat("f", 64), long
	l := repoLinks{host: "https://ci.example.test", commitURL: func(r *model.Repo, sha string) string { return r.ForgeURL + "/commit/" + sha }}
	v := newPipelineView(repo, p, pipelineInputs{links: l, now: time.Now()})
	assert.Equal(t, long, v.Repo, "a view does not cut names")

	data, err := events.Encode(events.Event{
		Type: events.StepFailed, Repo: long, Branch: long, Workflow: long, Step: long, Status: "failure", Summary: long,
	})
	require.NoError(t, err)
	event := new(events.Event)
	require.NoError(t, json.Unmarshal(data, event))
	result := WaitResult{
		V: events.SchemaVersion, Met: true, Reason: events.ReasonNoSuchStep,
		Until: "step:" + strings.Repeat("x", events.MaxUntilStepBytes), StepStatus: string(model.StatusDeclined),
		Pipeline: v, Summary: summary.Line(p, 0, time.Now()), Event: event,
	}
	data, err = json.Marshal(result)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), 4096, "%s", data)
}

// The branches of a pull request are those of its refspec, whichever branch
// its forge keeps.
func TestPullRequestBranches(t *testing.T) {
	repo := &model.Repo{ID: 1, FullName: "o/r"}
	for name, p := range map[string]*model.Pipeline{
		"github": {Event: model.EventPull, Branch: "main", Refspec: "feat/x:main", PullRequest: "7"},
		"gitlab": {Event: model.EventPull, Branch: "feat/x", Refspec: "feat/x:main", PullRequest: "7"},
	} {
		v := newPipelineView(repo, p, pipelineInputs{now: time.Now()})
		assert.Equal(t, "feat/x", v.SourceBranch, name)
		assert.Equal(t, "main", v.TargetBranch, name)
	}
	fork := newPipelineView(repo, &model.Pipeline{Event: model.EventPull, Refspec: "main:main", FromFork: true}, pipelineInputs{now: time.Now()})
	assert.True(t, fork.FromFork, "its source branch is not that of the repo")
	push := newPipelineView(repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Refspec: "a:b"}, pipelineInputs{now: time.Now()})
	assert.Empty(t, push.SourceBranch+push.TargetBranch, "of a pull request only")
	assert.False(t, push.FromFork)
}

// A pull request is from a fork as its forge tells, or as its head pipeline
// does where the forge's list leaves it out.
func TestPullFromFork(t *testing.T) {
	repo := &model.Repo{ID: 1, FullName: "o/r", IsActive: true}
	fork := newPipelineView(repo, &model.Pipeline{Event: model.EventPull, FromFork: true}, pipelineInputs{now: time.Now()})
	own := newPipelineView(repo, &model.Pipeline{Event: model.EventPull}, pipelineInputs{now: time.Now()})
	told := newPullView(repo, &model.Pull{Number: 1, State: model.PullOpen, FromFork: true}, nil)
	assert.True(t, told.FromFork, "no pipeline ran")
	told.adoptHead(&own)
	assert.True(t, told.FromFork)
	untold := newPullView(repo, &model.Pull{Number: 2, State: model.PullOpen}, nil)
	untold.adoptHead(&own)
	assert.False(t, untold.FromFork)
	untold.adoptHead(&fork)
	assert.True(t, untold.FromFork)
	assert.True(t, pullViewOfPipeline(repo, 3, &model.Pipeline{Event: model.EventPull, FromFork: true}).FromFork)
}

func TestStepViewBackground(t *testing.T) {
	w := &model.Workflow{ID: 1, Name: "test"}
	for _, tc := range []struct {
		step *model.Step
		want bool
	}{
		{&model.Step{Type: model.StepTypeService}, true},
		{&model.Step{Type: model.StepTypeCommands, StallAfter: model.StallNever}, true},
		{&model.Step{Type: model.StepTypeCommands, StallAfter: 600}, false},
	} {
		assert.Equal(t, tc.want, newStepView(w, tc.step, nil).Background)
	}
}

func TestStepViewCause(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	p := failingPipeline(2, "test")
	p.Workflows[0].Children = append(p.Workflows[0].Children, &model.Step{ID: 50, Name: "lint", State: model.StatusSuccess})
	gtest := &model.StepCause{StepID: 100, Kind: "gtest", Title: "gtest: A.B failed", Line: 4, Confidence: "high"}
	causes := Causes{
		100: gtest,
		99:  {StepID: 99, Kind: "exit", Title: "exit code 1", Confidence: "low"},
		// of a step that did not fail
		50: {StepID: 50, Kind: "exit", Title: "exit code 1", Confidence: "low"},
	}
	want := &CauseView{Kind: "gtest", Title: "gtest: A.B failed", Line: 4, Confidence: "high", Untrusted: true}

	v := newPipelineView(repo, p, pipelineInputs{now: time.Now(), causes: causes})
	require.Len(t, v.FailedSteps, 2)
	assert.Equal(t, want, v.FailedSteps[0].Cause)
	assert.Nil(t, v.FailedSteps[1].Cause, "none found")

	sum := newSummary(repo, p, pipelineInputs{now: time.Now(), causes: causes}, 1)
	steps := sum.Workflows[0].Steps
	require.Len(t, steps, 4)
	assert.Equal(t, want, steps[0].Cause)
	assert.Nil(t, steps[1].Cause)
	require.NotNil(t, steps[2].Cause, "an ignored failure has its cause too")
	assert.Equal(t, "exit", steps[2].Cause.Kind)
	assert.Nil(t, steps[3].Cause, "not of a step that did not fail")

	without := newSummary(repo, p, pipelineInputs{now: time.Now()}, 1)
	assert.NotEqual(t, without.ETag(), sum.ETag(), "a cause found changes the summary")

	// the title as the store keeps it, which made it fit
	gtest.Title = "as kept"
	assert.Equal(t, "as kept", Causes{100: gtest}.of(p.Workflows[0].Children[0]).Title)
}

// causeReader reads causes, counting its reads, or fails with err.
type causeReader struct {
	reads []int64
	err   error
}

func (r *causeReader) StepCausesFind(pipelineIDs ...int64) (map[int64]*model.StepCause, error) {
	r.reads = append(r.reads, pipelineIDs...)
	if r.err != nil {
		return nil, r.err
	}
	return map[int64]*model.StepCause{100: {StepID: 100, Kind: "gtest"}}, nil
}

func TestCausesOf(t *testing.T) {
	failing := failingPipeline(1, "test")
	ok := &model.Pipeline{ID: 2, Workflows: []*model.Workflow{{Children: []*model.Step{{ID: 7, State: model.StatusSuccess}}}}}
	trees := map[int64][]*model.Workflow{1: failing.Workflows, 2: ok.Workflows}

	r := new(causeReader)
	assert.Nil(t, causesOf(r, trees, []int64{2}))
	assert.Empty(t, r.reads, "no step failed: no read")

	causes := causesOf(r, trees, []int64{1, 2})
	assert.Equal(t, []int64{1}, r.reads, "one read, of the pipelines with a failed step")
	assert.Equal(t, "gtest", causes[100].Kind)

	assert.Nil(t, causesOf(&causeReader{err: errors.New("database is down")}, trees, []int64{1}), "told without them")
}

// restartRows are what the restarts are read from.
type restartRows struct {
	rows      map[int64]*model.Workflow
	pipelines []*model.Pipeline
	err       error
}

func (r *restartRows) WorkflowsByID(...int64) (map[int64]*model.Workflow, error) {
	return r.rows, r.err
}

func (r *restartRows) WorkflowList(*model.Pipeline) ([]*model.Workflow, error) { return nil, r.err }

func (r *restartRows) PipelineFind(int64, *model.PipelineQuery) ([]*model.Pipeline, error) {
	return r.pipelines, r.err
}

// TestRestartsTold: a view tells which pipeline runs a workflow again, its own
// or taken over, and which one to go on with once the pipeline ended.
func TestRestartsTold(t *testing.T) {
	p := &model.Pipeline{
		ID: 112, Number: 12, Status: model.StatusFailure,
		Workflows: []*model.Workflow{{ID: 1, State: model.StatusSuccess}, {ID: 2, State: model.StatusFailure}},
		ReusedWorkflows: []*model.ReusedWorkflow{
			{WorkflowID: 3, State: model.StatusFailure}, {WorkflowID: 4, State: model.StatusSuccess},
		},
	}
	r := &restartRows{
		rows:      map[int64]*model.Workflow{2: {ID: 2, SupersededBy: 14}, 3: {ID: 3, SupersededBy: 14}},
		pipelines: []*model.Pipeline{{ID: 114, Number: 14, Parent: 12, PartialRestart: true, Status: model.StatusRunning}},
	}
	sum := newSummary(&model.Repo{}, p, pipelineInputs{restarts: restartsOf(r, p)}, 0)
	assert.Equal(t, []int64{0, 14}, []int64{sum.Workflows[0].SupersededBy, sum.Workflows[1].SupersededBy})
	assert.Equal(t, []int64{14, 0}, []int64{sum.Reused[0].SupersededBy, sum.Reused[1].SupersededBy})
	assert.Equal(t, []int64{14, 114}, []int64{sum.SupersededBy, sum.SupersededByID})
	assert.Equal(t, "failure", sum.Status)

	r.err = errors.New("the store is away")
	assert.Empty(t, restartsOf(r, p), "told without them")
}

// The digest of the image is told in the steps of a summary alone: a list and
// a wait stay small.
func TestSummaryImageDigest(t *testing.T) {
	p := failingPipeline(1, "build")
	p.Workflows[0].Children[0].ImageDigest = "sha256:abc"
	sum := newSummary(&model.Repo{ID: 7}, p, pipelineInputs{now: time.Now()}, 1)
	assert.Equal(t, "sha256:abc", sum.Workflows[0].Steps[0].ImageDigest)
	require.NotEmpty(t, sum.FailedSteps)
	assert.Empty(t, sum.FailedSteps[0].ImageDigest)
}

// The after of a step is told in a summary: until when it goes on, and how both ended.
func TestSummaryAfter(t *testing.T) {
	after := func(p *model.Pipeline, s *model.Step) *AfterView {
		p.Workflows[0].Children = []*model.Step{s}
		return newSummary(&model.Repo{ID: 7}, p, pipelineInputs{now: time.Now()}, 1).Workflows[0].Steps[0].After
	}
	running := failingPipeline(1, "build")
	running.Status, running.Workflows[0].State = model.StatusRunning, model.StatusRunning
	canceled := failingPipeline(1, "build")
	canceled.Status, canceled.Finished, canceled.Workflows[0].State = model.StatusKilled, 1000, model.StatusRunning
	step := func(state model.StatusValue, a *model.StepAfter) *model.Step {
		return &model.Step{ID: 1, Started: 100, State: state, AfterTimeout: 600, After: a}
	}
	begun := &model.StepAfter{CommandsState: model.StatusFailure, CommandsExitCode: 3, CommandsFinished: 800, State: model.StatusRunning, Started: 800, LogFrom: 7}

	for _, p := range []*model.Pipeline{running, canceled} {
		p.Workflows[0].Started, p.Workflows[0].TimeoutS, p.Workflows[0].AfterS = 100, 3600, 1200
	}

	assert.Nil(t, after(running, &model.Step{ID: 1, Started: 100, State: model.StatusRunning}), "it has none")
	assert.Nil(t, after(running, step(model.StatusSkipped, nil)))
	assert.Equal(t, &AfterView{Status: "pending"}, after(running, step(model.StatusRunning, nil)))
	assert.Equal(t, &AfterView{Status: "pending", Until: TimeAt(1660)}, after(canceled, step(model.StatusRunning, nil)))
	want := &AfterView{
		Status: "running", StartedAt: TimeAt(800), Until: TimeAt(1430), LogFrom: new(8),
		Commands: "failure", CommandsExitCode: new(3), CommandsFinishedAt: TimeAt(800),
	}
	assert.Equal(t, want, after(running, step(model.StatusRunning, begun)))
	assert.Equal(t, want, after(canceled, step(model.StatusRunning, begun)), "its own time ends first")

	// the workflow ends before
	canceled.Workflows[0].AfterS = 300
	assert.Equal(t, TimeAt(1330), after(canceled, step(model.StatusRunning, begun)).Until, "by the cancel")
	assert.Equal(t, TimeAt(1330), after(canceled, step(model.StatusRunning, nil)).Until)
	running.Workflows[0].TimeoutS, running.Workflows[0].AfterS = 900, 60
	assert.Equal(t, TimeAt(1090), after(running, step(model.StatusRunning, begun)).Until, "by its timeout")
	running.Workflows[0].TimeoutS = 0
	assert.Equal(t, TimeAt(1430), after(running, step(model.StatusRunning, begun)).Until, "it has none")

	gone := step(model.StatusKilled, begun) // the agent was lost
	gone.Finished = 900
	want.Status, want.Until, want.FinishedAt = "killed", "", TimeAt(900)
	assert.Equal(t, want, after(canceled, gone))

	ended := *begun
	ended.State, ended.Finished, ended.ExitCode, ended.Error = model.StatusFailure, 850, 7, "after: exit code 7"
	want.Status, want.FinishedAt, want.ExitCode, want.Error = "failure", TimeAt(850), new(7), "after: exit code 7"
	assert.Equal(t, want, after(running, step(model.StatusFailure, &ended)))
}

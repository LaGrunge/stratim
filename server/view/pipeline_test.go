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
	v := newPipelineView(repo, failingPipeline(8, "test"), links{host: "https://ci"}, 0, time.Now(), nil)
	assert.Equal(t, 8, v.StepsFailed, "every failure counted")
	require.Len(t, v.FailedSteps, MaxFailedSteps, "the first of them told")
	assert.Equal(t, int64(100), v.FailedSteps[0].ID)
	assert.Empty(t, v.FailedSteps[0].Error, "without its error")
	assert.Equal(t, 2, *v.FailedSteps[0].ExitCode)
	assert.Equal(t, int64(60), *v.FailedSteps[0].DurationS)
	assert.Equal(t, "https://ci/repos/7/pipeline/3", v.URL)
	assert.Empty(t, v.CommitURL, "a forge that tells no links")
	assert.Empty(t, v.PullRequestURL, "not a pull request")

	sum := newSummary(repo, failingPipeline(1, "test"), links{}, 0, time.Now(), 42, nil)
	assert.Equal(t, int64(42), sum.EventID)
	steps := sum.Workflows[0].Steps
	require.Len(t, steps, 2)
	assert.Len(t, []rune(steps[0].Error), MaxText, "the error cut")
	assert.True(t, steps[1].Ignored)
}

func TestPipelineViewLinks(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	p := &model.Pipeline{
		ID: 1, Number: 3, Event: model.EventPull, Commit: "abc", PullRequest: "12", Status: model.StatusRunning,
		ForgeURL: "https://forge.example.test/o/r/pull/12", Title: "a title\nmore",
	}
	l := links{host: "https://ci", commitURL: func(r *model.Repo, sha string) string {
		return fmt.Sprintf("https://forge.example.test/%s/commit/%s", r.FullName, sha)
	}}
	v := newPipelineView(repo, p, l, 0, time.Now(), nil)
	assert.Equal(t, "https://forge.example.test/o/r/commit/abc", v.CommitURL)
	assert.Equal(t, "https://forge.example.test/o/r/pull/12", v.PullRequestURL)
	assert.Equal(t, "a title", v.Title)
	assert.Equal(t, "12", v.PullRequest)
}

func TestETagIgnoresTheEventAndTheETA(t *testing.T) {
	repo := &model.Repo{ID: 7, FullName: "o/r"}
	p := failingPipeline(1, "test")
	p.Status, p.Started = model.StatusRunning, time.Now().Add(-time.Minute).Unix()
	a := newSummary(repo, p, links{}, 10*time.Minute, time.Now(), 1, nil)
	b := newSummary(repo, p, links{}, 10*time.Minute, time.Now().Add(30*time.Second), 2, nil)
	require.NotNil(t, a.ETAS)
	assert.NotEqual(t, *a.ETAS, *b.ETAS)
	assert.Equal(t, a.ETag(), b.ETag(), "another event, another ETA: the same pipeline")
	assert.Equal(t, int64(1), a.EventID, "the summary itself keeps them")

	p.Status = model.StatusKilled
	c := newSummary(repo, p, links{}, 0, time.Now(), 1, nil)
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
	l := links{host: "https://ci.example.test", commitURL: func(r *model.Repo, sha string) string { return r.ForgeURL + "/commit/" + sha }}
	v := newPipelineView(repo, p, l, 0, time.Now(), nil)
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
		v := newPipelineView(repo, p, links{}, 0, time.Now(), nil)
		assert.Equal(t, "feat/x", v.SourceBranch, name)
		assert.Equal(t, "main", v.TargetBranch, name)
	}
	push := newPipelineView(repo, &model.Pipeline{Event: model.EventPush, Branch: "main", Refspec: "a:b"}, links{}, 0, time.Now(), nil)
	assert.Empty(t, push.SourceBranch+push.TargetBranch, "of a pull request only")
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

	v := newPipelineView(repo, p, links{}, 0, time.Now(), causes)
	require.Len(t, v.FailedSteps, 2)
	assert.Equal(t, want, v.FailedSteps[0].Cause)
	assert.Nil(t, v.FailedSteps[1].Cause, "none found")

	sum := newSummary(repo, p, links{}, 0, time.Now(), 1, causes)
	steps := sum.Workflows[0].Steps
	require.Len(t, steps, 4)
	assert.Equal(t, want, steps[0].Cause)
	assert.Nil(t, steps[1].Cause)
	require.NotNil(t, steps[2].Cause, "an ignored failure has its cause too")
	assert.Equal(t, "exit", steps[2].Cause.Kind)
	assert.Nil(t, steps[3].Cause, "not of a step that did not fail")

	without := newSummary(repo, p, links{}, 0, time.Now(), 1, nil)
	assert.NotEqual(t, without.ETag(), sum.ETag(), "a cause found changes the summary")

	// a title too long is cut
	gtest.Title = strings.Repeat("x", 300)
	assert.Len(t, []rune(Causes{100: gtest}.of(p.Workflows[0].Children[0]).Title), model.MaxStepCauseTitle)
}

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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestFullCommit(t *testing.T) {
	sha1 := strings.Repeat("ab", 20)
	sha256 := strings.Repeat("cd", 32)
	for in, want := range map[string]string{
		sha1: sha1, strings.ToUpper(sha1): sha1, sha256: sha256,
	} {
		got, err := FullCommit(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}
	for _, in := range []string{"", "abc", "abcdef1", sha1[:39], sha1 + "0", strings.Repeat("g", 40), sha1[:39] + " ", strings.Repeat("ab", 21)} {
		_, err := FullCommit(in)
		e, ok := errors.AsType[*Error](err)
		require.True(t, ok, in)
		assert.Equal(t, Invalid, e.Kind, in)
		assert.Equal(t, "commit", e.Param)
		assert.Contains(t, e.Msg, "git rev-parse HEAD")
	}
}

// TestDecideCommit: the pipelines of a commit end the wait together for
// finished, with the status that matters most; any of them meets another
// condition.
func TestDecideCommit(t *testing.T) {
	finished := events.Until{Kind: events.UntilFinished}
	failed := events.Until{Kind: events.UntilFailed}
	step := events.Until{Kind: events.UntilStep, Step: "x"}
	running := func(id int64) commitState { return commitState{id: id, status: model.StatusRunning} }
	ended := func(id int64, s model.StatusValue, o events.Outcome) commitState {
		return commitState{id: id, status: s, outcome: o}
	}
	restartedIn := func(by int64, st commitState) commitState { st.by = by; return st }
	end := events.Outcome{Done: true, Met: true, Reason: events.ReasonPipelineFinished}
	endNotMet := events.Outcome{Done: true, Reason: events.ReasonPipelineFinished}
	stepFailed := events.Outcome{Done: true, Met: true, Reason: events.ReasonStepFailed}
	noStep := events.Outcome{Done: true, Reason: events.ReasonNoSuchStep}

	for _, tc := range []struct {
		name   string
		until  events.Until
		states []commitState
		want   events.Outcome
		status model.StatusValue
		metBy  int64
	}{
		{"none", finished, nil, events.Outcome{}, "", 0},
		{"push ended, PR runs", finished, []commitState{ended(1, model.StatusSuccess, end), running(2)}, events.Outcome{}, "", 0},
		{"PR ended, push runs", finished, []commitState{running(1), ended(2, model.StatusSuccess, end)}, events.Outcome{}, "", 0},
		{"both ended, failure second", finished, []commitState{ended(1, model.StatusSuccess, end), ended(2, model.StatusFailure, end)}, end, model.StatusFailure, 0},
		{"both ended, failure first", finished, []commitState{ended(1, model.StatusFailure, end), ended(2, model.StatusSuccess, end)}, end, model.StatusFailure, 0},
		{"killed and declined", finished, []commitState{ended(1, model.StatusDeclined, end), ended(2, model.StatusKilled, end)}, end, model.StatusKilled, 0},
		{"error before failure", finished, []commitState{ended(1, model.StatusFailure, end), ended(2, model.StatusError, end)}, end, model.StatusError, 0},
		{"failed by the second, first runs", failed, []commitState{running(1), {id: 2, status: model.StatusRunning, outcome: stepFailed}}, stepFailed, "", 2},
		{"failed: one succeeded, one runs", failed, []commitState{ended(1, model.StatusSuccess, endNotMet), running(2)}, events.Outcome{}, "", 0},
		{"failed never", failed, []commitState{ended(1, model.StatusSuccess, endNotMet), ended(2, model.StatusSuccess, endNotMet)}, endNotMet, model.StatusSuccess, 0},
		{"failed at the end of both", failed, []commitState{ended(1, model.StatusSuccess, endNotMet), ended(2, model.StatusFailure, stepFailed)}, stepFailed, model.StatusFailure, 2},
		{"red, gone on with in one that passed", finished, []commitState{restartedIn(2, ended(1, model.StatusFailure, end)), ended(2, model.StatusSuccess, end)}, end, model.StatusSuccess, 0},
		{"red, gone on with in one that runs", failed, []commitState{restartedIn(2, ended(1, model.StatusFailure, stepFailed)), running(2)}, events.Outcome{}, "", 0},
		{"red, gone on with in one not listed", finished, []commitState{restartedIn(3, ended(1, model.StatusFailure, end)), ended(2, model.StatusSuccess, end)}, events.Outcome{}, "", 0},
		{"failed, gone on with in one not listed", failed, []commitState{restartedIn(3, ended(1, model.StatusFailure, stepFailed))}, events.Outcome{}, "", 0},
		{"no such step in either", step, []commitState{{id: 1, status: model.StatusRunning, outcome: noStep}, {id: 2, status: model.StatusRunning, outcome: noStep}}, noStep, "", 0},
		{"no such step in one, the other runs", step, []commitState{{id: 1, status: model.StatusRunning, outcome: noStep}, running(2)}, events.Outcome{}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, status, metBy := decideCommit(tc.until, tc.states)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.metBy, metBy)
		})
	}
}

// TestCommitWaitResultDecide: a result made of the result of each pipeline
// decides as the wait does.
func TestCommitWaitResultDecide(t *testing.T) {
	r := &CommitWaitResult{Reason: WaitTimeout, Pipelines: []WaitResult{
		{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Pipeline: PipelineView{ID: 1, Status: "success"}},
		{Reason: WaitTimeout, Pipeline: PipelineView{ID: 2, Status: "running"}},
	}}
	r.Decide(events.Until{Kind: events.UntilFinished})
	assert.False(t, r.Done)
	assert.Equal(t, WaitTimeout, r.Reason, "kept")
	assert.Empty(t, r.Status)

	r.Pipelines[1] = WaitResult{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Pipeline: PipelineView{ID: 2, Status: "failure"}}
	r.Decide(events.Until{Kind: events.UntilFinished})
	assert.True(t, r.Done)
	assert.True(t, r.Met)
	assert.Equal(t, events.ReasonPipelineFinished, r.Reason)
	assert.Equal(t, "failure", r.Status)

	r.Pipelines[1].Pipeline.SupersededBy, r.Pipelines[1].Pipeline.SupersededByID = 3, 103
	r.Decide(events.Until{Kind: events.UntilFinished})
	assert.False(t, r.Done, "the restart is not among them")
	r.Pipelines = append(r.Pipelines, WaitResult{Done: true, Met: true, Reason: events.ReasonPipelineFinished, Pipeline: PipelineView{ID: 103, Number: 3, Status: "success"}})
	r.Decide(events.Until{Kind: events.UntilFinished})
	assert.True(t, r.Done)
	assert.Equal(t, "success", r.Status)
}

// TestCommitAsks: the first ask of a commit is kept, the oldest forgotten
// beyond the cap or the TTL.
func TestCommitAsks(t *testing.T) {
	var c commitAsks
	t0 := time.Unix(1000, 0)
	assert.Equal(t, t0, c.firstAsked(1, "a", t0))
	assert.Equal(t, t0, c.firstAsked(1, "a", t0.Add(time.Minute)), "the first ask")
	assert.Equal(t, t0.Add(time.Minute), c.firstAsked(2, "a", t0.Add(time.Minute)), "another repo")

	// beyond the TTL it is asked anew
	later := t0.Add(commitAskTTL + time.Minute)
	assert.Equal(t, later, c.firstAsked(1, "a", later))
	assert.Len(t, c.first, 1, "the old ones are forgotten")

	// beyond the cap the oldest go
	for i := range maxCommitAsks + 10 {
		c.firstAsked(int64(10+i), "b", later)
	}
	assert.LessOrEqual(t, len(c.first), maxCommitAsks)
	assert.Len(t, c.order, len(c.first))
	_, kept := c.first[commitKey{repoID: 1, commit: "a"}]
	assert.False(t, kept, "the oldest went first")
}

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
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestStepCauses(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.LogEntry), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	defer closer()

	_, err := store.engine.Insert(
		&model.Step{ID: 11, PipelineID: 1, PPID: 1, PID: 2, UUID: "s11", Name: "test", State: model.StatusFailure},
		&model.Step{ID: 12, PipelineID: 1, PPID: 1, PID: 3, UUID: "s12", Name: "lint", State: model.StatusFailure},
		&model.Step{ID: 21, PipelineID: 2, PPID: 1, PID: 2, UUID: "s21", Name: "test", State: model.StatusFailure},
		&model.Step{ID: 31, PipelineID: 3, PPID: 1, PID: 2, UUID: "s31", Name: "test", State: model.StatusFailure},
	)
	require.NoError(t, err)

	none, err := store.StepCausesFind()
	require.NoError(t, err)
	assert.Empty(t, none)

	gtest := &model.StepCause{
		StepID: 11, PipelineID: 1, Kind: "gtest", Title: "gtest: A.B failed at t.cc:12", Line: 2,
		Confidence: "high", Created: 100,
	}
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, gtest)))
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, &model.StepCause{
		StepID: 12, PipelineID: 1, Kind: "exit", Title: "exit code 1", Confidence: "low", Created: 100,
	})))
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, &model.StepCause{
		StepID: 21, PipelineID: 2, Kind: "oom", Title: "killed: out of memory", Confidence: "high", Created: 100,
	})))
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, &model.StepCause{
		StepID: 31, PipelineID: 3, Kind: "panic", Title: "panic: boom", Confidence: "high", Created: 100,
	})))

	// not for a step that is not there
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, &model.StepCause{StepID: 999, PipelineID: 1, Kind: "exit", Created: 100})))

	causes, err := store.StepCausesFind(1, 2)
	require.NoError(t, err)
	require.Len(t, causes, 3)
	assert.Equal(t, gtest, causes[11])
	assert.Equal(t, "exit", causes[12].Kind)
	assert.Equal(t, "oom", causes[21].Kind)

	// explained again: replaced, also when nothing changed
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, gtest)))
	again := &model.StepCause{
		StepID: 11, PipelineID: 1, Kind: "compile", Title: "a.cc:1:2: error: boom", Line: 7,
		Confidence: "medium", Created: 200,
	}
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, again)))
	causes, err = store.StepCausesFind(1)
	require.NoError(t, err)
	require.Len(t, causes, 2)
	assert.Equal(t, again, causes[11])

	// deleting the workflows of a pipeline forgets the causes of its steps
	dropWorkflows(t, store, &model.Pipeline{ID: 1})
	causes, err = store.StepCausesFind(1, 2, 3)
	require.NoError(t, err)
	assert.Len(t, causes, 2)
	assert.Nil(t, causes[11])
	assert.NotNil(t, causes[21])
}

func TestStepCauseTitleFits(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.Workflow))
	defer closer()

	step := &model.Step{ID: 5, PipelineID: 1, UUID: "s5", Name: "test"}
	_, err := store.engine.Insert(step)
	require.NoError(t, err)
	// the longest title, of characters of four bytes in UTF-8, with what
	// not every database takes: NUL, other controls, bytes not UTF-8
	title := strings.Repeat("😀", model.MaxStepCauseTitle)
	cause := model.NewStepCause(step, "error", "\x00\x1b\xff"+title, 0, "low", nil, 1)
	require.NoError(t, errOf(store.StepCauseSave(t.Context(), 1, cause)))
	causes, err := store.StepCausesFind(1)
	require.NoError(t, err)
	assert.Equal(t, "\uFFFD"+strings.Repeat("😀", model.MaxStepCauseTitle-1), causes[5].Title)
}

func TestStepCauseSaveEndsWithItsContext(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.Workflow))
	defer closer()

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(nil)
	assert.Error(t, errOf(store.StepCauseSave(ctx, 1, &model.StepCause{StepID: 5, PipelineID: 1, Kind: "exit"})))
}

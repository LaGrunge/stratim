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
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestStepTests(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.LogEntry), new(model.ForgeStatus), new(model.StepCause), new(model.StepTests), new(model.TestResult))
	defer closer()

	_, err := store.engine.Insert(
		&model.Pipeline{ID: 1, RepoID: 7, Number: 1},
		&model.Step{ID: 11, PipelineID: 1, PPID: 1, PID: 2, UUID: "s11", Name: "mtr", State: model.StatusFailure},
		&model.Step{ID: 12, PipelineID: 1, PPID: 1, PID: 3, UUID: "s12", Name: "unit", State: model.StatusSuccess},
	)
	require.NoError(t, err)

	tests := func(failed int) []*model.StepTests {
		return []*model.StepTests{{
			PipelineID: 1, RepoID: 7, Framework: "mtr", Total: 500, Passed: 500 - failed,
			Failed: failed, Durations: []byte(`{"main.a":10}`), Created: 100,
		}}
	}
	var many []*model.TestResult
	for i := range 450 {
		many = append(many, &model.TestResult{PipelineID: 1, RepoID: 7, Name: fmt.Sprintf("main.t%03d", i), Status: model.TestFailed, Runs: 1, Line: i + 1})
	}
	require.NoError(t, store.StepTestsSave(t.Context(), 11, tests(450), many))
	require.NoError(t, store.StepTestsSave(t.Context(), 12, tests(0), []*model.TestResult{
		{PipelineID: 1, RepoID: 7, Name: "unit.skip", Status: model.TestSkipped, Message: "not here"},
	}))
	// not for a step that is not there
	require.NoError(t, store.StepTestsSave(t.Context(), 999, tests(1), []*model.TestResult{{Name: "x", Status: model.TestFailed}}))

	found, err := store.StepTestsOfStep(11)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, 450, found[0].Failed)
	assert.Nil(t, found[0].Durations, "the counts read without the durations")
	none, err := store.StepTestsOfStep(999)
	require.NoError(t, err)
	assert.Empty(t, none, "not kept of a step not there")
	ofPipeline, err := store.StepTestsOfPipeline(1)
	require.NoError(t, err)
	assert.Len(t, ofPipeline, 2)
	assert.Nil(t, ofPipeline[0].Durations)

	results, err := store.TestResultsFind([]int64{11, 12}, nil, 1000)
	require.NoError(t, err)
	require.Len(t, results, 451, "all batches kept")
	assert.Equal(t, "main.t000", results[0].Name, "in the order of the log")
	assert.Equal(t, int64(11), results[0].StepID)
	skipped, err := store.TestResultsFind([]int64{11, 12}, []model.TestStatus{model.TestSkipped}, 10)
	require.NoError(t, err)
	require.Len(t, skipped, 1)
	assert.Equal(t, "not here", skipped[0].Message)
	limited, err := store.TestResultsFind([]int64{11}, nil, 5)
	require.NoError(t, err)
	assert.Len(t, limited, 5)

	// read again: replaced, not added to
	require.NoError(t, store.StepTestsSave(t.Context(), 11, tests(1), many[:1]))
	results, err = store.TestResultsFind([]int64{11}, nil, 1000)
	require.NoError(t, err)
	assert.Len(t, results, 1)
	found, err = store.StepTestsOfStep(11)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, 1, found[0].Failed)

	// read again with none: none kept
	require.NoError(t, store.StepTestsSave(t.Context(), 12, nil, nil))
	found, err = store.StepTestsOfStep(12)
	require.NoError(t, err)
	assert.Empty(t, found)

	// deleted with the pipeline
	sess := store.engine.NewSession()
	require.NoError(t, store.workflowsDelete(sess, 1))
	sess.Close()
	found, err = store.StepTestsOfStep(11)
	require.NoError(t, err)
	assert.Empty(t, found)
	results, err = store.TestResultsFind([]int64{11}, nil, 10)
	require.NoError(t, err)
	assert.Empty(t, results)
}

// A step has the tests of each framework its log told, and the durations
// of a full run, far more than 64 KiB, kept whole.
func TestStepTestsFrameworksAndDurations(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.StepTests), new(model.TestResult))
	defer closer()
	_, err := store.engine.Insert(&model.Step{ID: 11, PipelineID: 1, PPID: 1, PID: 2, UUID: "s11", Name: "mtr"})
	require.NoError(t, err)

	durations := make(map[string]int64)
	for i := range 6000 {
		durations[fmt.Sprintf("suite_%04d.test_with_a_longer_name 'combination'", i)] = int64(i)
	}
	data, err := json.Marshal(durations)
	require.NoError(t, err)
	require.Greater(t, len(data), 64<<10)
	require.NoError(t, store.StepTestsSave(t.Context(), 11, []*model.StepTests{
		{PipelineID: 1, Framework: "mtr", Total: 6000, Passed: 6000, Durations: data},
		{PipelineID: 1, Framework: "gtest", Total: 2, Passed: 2, Durations: []byte(`{}`)},
	}, nil))

	found, err := store.StepTestsOfStep(11)
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, []string{"gtest", "mtr"}, []string{found[0].Framework, found[1].Framework})
	var stored model.StepTests
	ok, err := store.engine.Where("step_id = ? AND framework = ?", 11, "mtr").Get(&stored)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, data, stored.Durations, "byte for byte")
}

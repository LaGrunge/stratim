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
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestStepTests(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step),
		new(model.LogEntry), new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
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
			Repeats: model.TestCounts{Failed: failed, DurationMS: 7},
		}}
	}
	var many []*model.TestResult
	for i := range 450 {
		many = append(many, &model.TestResult{PipelineID: 1, RepoID: 7, Name: fmt.Sprintf("main.t%03d", i), Status: model.TestFailed, Runs: 1, Line: i + 1})
	}
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 11, 1, tests(450), many)))
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 12, 1, tests(0), []*model.TestResult{
		{PipelineID: 1, RepoID: 7, Name: "unit.skip", Status: model.TestSkipped, Message: "not here", Repeats: true},
	})))
	// not for a step that is not there
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 999, 1, tests(1), []*model.TestResult{{Name: "x", Status: model.TestFailed}})))

	found, err := store.StepTestsOfStep(11)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, 450, found[0].Failed)
	assert.Equal(t, model.TestCounts{Failed: 450, DurationMS: 7}, found[0].Repeats)
	assert.Nil(t, found[0].Durations, "the counts read without the durations")
	none, err := store.StepTestsOfStep(999)
	require.NoError(t, err)
	assert.Empty(t, none, "not kept of a step not there")
	ofPipeline, err := store.StepTestsOfPipeline(1)
	require.NoError(t, err)
	assert.Len(t, ofPipeline, 2)
	assert.Nil(t, ofPipeline[0].Durations)

	results, err := store.TestResultsFind([]int64{11, 12}, nil, true, 1000)
	require.NoError(t, err)
	require.Len(t, results, 451, "all batches kept")
	assert.Equal(t, "main.t000", results[0].Name, "in the order of the log")
	assert.Equal(t, int64(11), results[0].StepID)
	skipped, err := store.TestResultsFind([]int64{11, 12}, []model.TestStatus{model.TestSkipped}, true, 10)
	require.NoError(t, err)
	require.Len(t, skipped, 1)
	assert.Equal(t, "not here", skipped[0].Message)
	assert.True(t, skipped[0].Repeats)
	once, err := store.TestResultsFind([]int64{11, 12}, []model.TestStatus{model.TestSkipped}, false, 10)
	require.NoError(t, err)
	assert.Empty(t, once, "it repeats another")
	limited, err := store.TestResultsFind([]int64{11}, nil, true, 5)
	require.NoError(t, err)
	assert.Len(t, limited, 5)

	// read again: replaced, not added to
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 11, 1, tests(1), many[:1])))
	results, err = store.TestResultsFind([]int64{11}, nil, true, 1000)
	require.NoError(t, err)
	assert.Len(t, results, 1)
	found, err = store.StepTestsOfStep(11)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, 1, found[0].Failed)

	// read again of a log that was deleted: what is there stays
	_, err = store.engine.Exec("UPDATE steps SET log_deleted = ? WHERE id = ?", true, 11)
	require.NoError(t, err)
	saved, err := store.StepTestsSave(t.Context(), 11, 1, nil, nil)
	require.NoError(t, err)
	assert.True(t, saved, "there is nothing to try again")
	found, err = store.StepTestsOfStep(11)
	require.NoError(t, err)
	assert.Len(t, found, 1)
	results, err = store.TestResultsFind([]int64{11}, nil, true, 10)
	require.NoError(t, err)
	assert.Len(t, results, 1)

	// read again with none: none kept
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 12, 1, nil, nil)))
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
	results, err = store.TestResultsFind([]int64{11}, nil, true, 10)
	require.NoError(t, err)
	assert.Empty(t, results)
}

// A step has the tests of each framework its log told, and the durations
// of a full run, far more than 64 KiB, kept whole.
func TestStepTestsFrameworksAndDurations(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.StepTests), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.Workflow))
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
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 11, 1, []*model.StepTests{
		{PipelineID: 1, Framework: "mtr", Total: 6000, Passed: 6000, Durations: data},
		{PipelineID: 1, Framework: "gtest", Total: 2, Passed: 2, Durations: []byte(`{}`)},
	}, nil)))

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

// The history of a test: its runs in the steps of the repo of the same
// step and workflow names, up to the step, the newest first; passed where
// the step has no row of it.
func TestTestHistory(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.StepTests), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))
	defer closer()

	stepOf := func(id, pipeline int64, workflow, step string) *model.Step {
		if workflow != "" {
			_, err := store.engine.Insert(&model.Workflow{PipelineID: pipeline, PID: 1, Name: workflow})
			require.NoError(t, err)
		}
		_, err := store.engine.Insert(&model.Step{ID: id, PipelineID: pipeline, PPID: 1, PID: 2, UUID: fmt.Sprint("s", id), Name: step})
		require.NoError(t, err)
		return &model.Step{ID: id, PipelineID: pipeline, PPID: 1, Name: step}
	}
	read := func(s *model.Step, repo int64, framework string, results ...*model.TestResult) {
		for _, r := range results {
			r.PipelineID, r.RepoID, r.Framework = s.PipelineID, repo, framework
		}
		require.NoError(t, errOf(store.StepTestsSave(t.Context(), s.ID, 1,
			[]*model.StepTests{{PipelineID: s.PipelineID, RepoID: repo, Framework: framework, Total: 2, Created: s.ID}}, results)))
	}
	for n := int64(1); n <= 12; n++ {
		_, err := store.engine.Insert(&model.Pipeline{ID: n, RepoID: 7, Number: n})
		require.NoError(t, err)
	}
	_, err := store.engine.Insert(&model.Pipeline{ID: 19, RepoID: 8, Number: 1})
	require.NoError(t, err)

	read(stepOf(11, 1, "ubuntu", "mtr"), 7, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFailed, Runs: 2, Line: 40})
	read(stepOf(12, 2, "ubuntu", "mtr"), 7, "mtr")
	read(stepOf(13, 3, "rocky", "mtr"), 7, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFailed})
	read(stepOf(14, 4, "ubuntu", "unit"), 7, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFailed})
	read(stepOf(15, 5, "ubuntu", "mtr"), 7, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFlaky, Runs: 2, Line: 7})
	stepOf(16, 6, "ubuntu", "mtr") // not read
	read(stepOf(29, 19, "ubuntu", "mtr"), 8, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFailed})
	// steps of no workflow, and one of another framework whose test has the same name
	read(stepOf(17, 7, "", "mtr"), 7, "mtr", &model.TestResult{Name: "main.xa", Status: model.TestFailed, Line: 3})
	read(stepOf(18, 8, "", "mtr"), 7, "mtr")
	read(stepOf(20, 10, "ubuntu", "mtr"), 7, "gtest", &model.TestResult{Name: "main.xa", Status: model.TestFailed, Line: 9})

	saved, err := store.StepTestsOfStep(15)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, []string{"mtr", "ubuntu"}, []string{saved[0].StepName, saved[0].Workflow}, "the names, kept as the step was read")
	saved, err = store.StepTestsOfStep(17)
	require.NoError(t, err)
	assert.Equal(t, []string{"mtr", ""}, []string{saved[0].StepName, saved[0].Workflow}, "no workflow")

	history := func(step int64, workflow, framework string, limit int) []string {
		runs, err := store.TestHistory(model.TestHistoryKey{
			RepoID: 7, StepID: step, StepName: "mtr", Workflow: workflow, Framework: framework, Name: "main.xa",
		}, limit)
		require.NoError(t, err)
		got := []string{}
		for _, r := range runs {
			got = append(got, fmt.Sprintf("#%d %s %d", r.Number, r.Status, r.Line))
		}
		return got
	}
	assert.Equal(t, []string{"#5 flaky 7", "#2 passed 0", "#1 failed 40"}, history(15, "ubuntu", "mtr", 10),
		"the same step and workflow of the repo, up to the step, the newest first")
	assert.Equal(t, []string{"#5 flaky 7", "#2 passed 0"}, history(15, "ubuntu", "mtr", 2), "the newest, to the limit")
	assert.Equal(t, []string{"#5 flaky 7", "#2 passed 0", "#1 failed 40"}, history(15, "ubuntu", "mtr", 3), "the limit, all")
	assert.Equal(t, []string{"#8 passed 0", "#7 failed 3"}, history(18, "", "mtr", 10), "steps of no workflow, of each other")
	assert.Equal(t, []string{"#10 failed 9"}, history(20, "ubuntu", "gtest", 10), "another framework: its own results")
	assert.Empty(t, history(12, "ubuntu", "gtest", 10), "no run of the framework up to the step")
}

// A step with no result of a test: it passed there if the names that passed
// have it, and is not known to have run if they do not, if the log lists only
// what failed, or if the package failed whole. A test is told by its
// subtests, and names are compared as they are.
func TestTestHistoryNotPassed(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.StepTests), new(model.TestResult))
	defer closer()
	id := int64(0)
	read := func(unlisted bool, passed []string, results ...*model.TestResult) {
		id++
		_, err := store.engine.Insert(&model.Pipeline{ID: id, RepoID: 7, Number: id},
			&model.Step{ID: id, PipelineID: id, PPID: 1, PID: 2, UUID: fmt.Sprint("s", id), Name: "unit"})
		require.NoError(t, err)
		for _, r := range results {
			r.PipelineID, r.RepoID, r.Framework = id, 7, "gotest"
		}
		var names []byte
		if passed != nil {
			names = []byte{}
		}
		for _, name := range passed {
			names = append(names, model.TestNameHash(name)...)
		}
		require.NoError(t, errOf(store.StepTestsSave(t.Context(), id, 1, []*model.StepTests{{
			PipelineID: id, RepoID: 7, Framework: "gotest", PassedUnlisted: unlisted, PassedNames: names,
		}}, results)))
	}
	failed := func(name string, line int) *model.TestResult {
		return &model.TestResult{Name: name, Status: model.TestFailed, Line: line, Runs: 1}
	}
	read(false, []string{"ci/a.TestParse"})                                                                                               // 1
	read(false, []string{"ci/a.TestOther"})                                                                                               // 2: not run
	read(true, []string{})                                                                                                                // 3: not listed
	read(true, []string{"ci/a.TestParse"})                                                                                                // 4: listed by one run
	read(false, []string{"ci/b.TestB"}, failed("ci/a", 9))                                                                                // 5: not built
	read(false, []string{"ci/a.TestParse", "ci/a.TestParse/host"})                                                                        // 6: its subtest passed
	read(false, []string{"ci/a.TestParse", "ci/a.TestParse/host"}, failed("ci/a.TestParse/port/x", 12), failed("ci/a.TestParse/zone", 5)) // 7
	read(false, []string{"ci/a.TESTPARSE", "ci/a.TestParse2"}, failed("ci/a.testparse", 4), failed("ci/a.testParse/x", 4), failed("CI/A", 1))
	read(false, []string{}, &model.TestResult{Name: "ci/a.TestParse/x", Status: model.TestFlaky, Line: 2}, failed("ci/a.TestParse_y/x", 3)) // 9
	read(false, nil)                                                                                                                        // 10: read before the names were kept
	read(true, nil)                                                                                                                         // 11
	read(false, []string{}, failed("ci/a.TestParse/a", 8), &model.TestResult{Name: "ci/a.TestParse/b", Status: model.TestFlaky, Line: 2})   // 12: failed is told, flaky before it or not

	history := func(name string) []string {
		runs, err := store.TestHistory(model.TestHistoryKey{
			RepoID: 7, StepID: id, StepName: "unit", Framework: "gotest", Name: name, Subtests: name + "/", Package: "ci/a",
		}, 100)
		require.NoError(t, err)
		got := []string{}
		for _, r := range slices.Backward(runs) {
			got = append(got, fmt.Sprintf("%d %s %d", r.Number, r.Status, r.Line))
		}
		return got
	}
	assert.Equal(t, []string{
		"1 passed 0", "2 unknown 0", "3 unknown 0", "4 passed 0", "5 unknown 0", "6 passed 0", "7 failed 5", "8 unknown 0",
		"9 flaky 2", "10 passed 0", "11 unknown 0", "12 failed 8",
	}, history("ci/a.TestParse"))
	got := history("ci/a.TestParse/Host")
	assert.Equal(t, []string{"6 unknown 0", "7 unknown 0"}, got[5:7], "/host is another test")
	assert.Equal(t, "6 passed 0", history("ci/a.TestParse/host")[5])
	assert.Equal(t, "7 failed 12", history("ci/a.TestParse/port")[6])
}

// The failed subtests of one run do not take the place of those of another.
func TestTestHistoryManySubtests(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.StepTests), new(model.TestResult))
	defer closer()
	for id := int64(1); id <= 100; id++ {
		_, err := store.engine.Insert(&model.Pipeline{ID: id, RepoID: 7, Number: id},
			&model.Step{ID: id, PipelineID: id, PPID: 1, PID: 2, UUID: fmt.Sprint("s", id), Name: "unit"})
		require.NoError(t, err)
		results := make([]*model.TestResult, 150)
		for i := range results {
			results[i] = &model.TestResult{PipelineID: id, RepoID: 7, Framework: "gotest", Name: fmt.Sprintf("ci/a.TestA/%d", i), Status: model.TestFailed, Line: 200 - i, Runs: 1}
		}
		require.NoError(t, errOf(store.StepTestsSave(t.Context(), id, 1,
			[]*model.StepTests{{PipelineID: id, RepoID: 7, Framework: "gotest", PassedNames: []byte{}}}, results)))
	}
	runs, err := store.TestHistory(model.TestHistoryKey{
		RepoID: 7, StepID: 100, StepName: "unit", Framework: "gotest", Name: "ci/a.TestA", Subtests: "ci/a.TestA/",
	}, 100)
	require.NoError(t, err)
	require.Len(t, runs, 100)
	for _, r := range runs {
		assert.Equal(t, model.TestFailed, r.Status, r.Number)
		assert.Equal(t, 51, r.Line)
	}
}

// The most names a step keeps, 1 MiB of them, fit their column; a test they
// were cut before is unknown.
func TestTestHistoryNamesCut(t *testing.T) {
	store, closer := newTestStore(t, new(model.Pipeline), new(model.Workflow), new(model.Step), new(model.StepTests), new(model.TestResult))
	defer closer()
	_, err := store.engine.Insert(&model.Pipeline{ID: 1, RepoID: 7, Number: 1}, &model.Step{ID: 1, PipelineID: 1, PPID: 1, PID: 2, UUID: "s1", Name: "unit"})
	require.NoError(t, err)
	var names []byte
	for i := range 1 << 17 {
		names = append(names, model.TestNameHash(fmt.Sprint("ci/a.Test", i))...)
	}
	require.NoError(t, errOf(store.StepTestsSave(t.Context(), 1, 1,
		[]*model.StepTests{{PipelineID: 1, RepoID: 7, Framework: "gotest", PassedNames: names, PassedNamesCut: true}}, nil)))
	for name, want := range map[string]model.TestStatus{"ci/a.Test0": model.TestPassed, "ci/a.Test131071": model.TestPassed, "ci/a.Test131072": model.TestUnknown} {
		runs, err := store.TestHistory(model.TestHistoryKey{RepoID: 7, StepID: 1, StepName: "unit", Framework: "gotest", Name: name}, 10)
		require.NoError(t, err)
		require.Len(t, runs, 1)
		assert.Equal(t, want, runs[0].Status, name)
	}
}

// errOf is the error of a call that also tells whether it wrote.
func errOf(_ bool, err error) error { return err }

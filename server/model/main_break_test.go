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

package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMainBreak(t *testing.T) {
	run := func(id int64, status StatusValue, sender string) *Pipeline {
		return &Pipeline{ID: id, Created: id * 10, Status: status, Sender: sender}
	}
	failed := map[int64]map[string]bool{9: {"a": true, "b": true}, 8: {"c": true}, 7: {"b": true}, 5: {"a": true}}
	green := run(6, StatusSuccess, "x")

	assert.Nil(t, NewMainBreak(nil, failed))
	assert.Nil(t, NewMainBreak([]*Pipeline{green, run(5, StatusFailure, "x")}, failed), "green now")
	assert.Nil(t, NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), green, run(5, StatusFailure, "x")}, failed), "once")
	assert.Nil(t, NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), run(8, StatusError, "x"), green}, failed), "another step")

	last := run(9, StatusFailure, "anna")
	last.Parent = 8 // a restart
	b := NewMainBreak([]*Pipeline{last, run(8, StatusFailure, "renovate[bot]"), run(7, StatusTimeout, "bert"), green}, failed)
	assert.Equal(t, &MainBreak{Owner: "bert", Since: 60, Failed: failed[9]}, b)
	assert.Nil(t, NewMainBreak([]*Pipeline{last, run(7, StatusFailure, "renovate[bot]"), green}, failed), "nobody is to repair it")

	never := NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), run(7, StatusFailure, "bert")}, failed)
	assert.Zero(t, never.Since, "never green")

	of := &Pipeline{Created: 61}
	assert.True(t, b.Explains(of, map[string]bool{"a": true}))
	assert.False(t, b.Explains(of, map[string]bool{"a": true, "own": true}))
	assert.False(t, b.Explains(of, nil))
	assert.False(t, b.Explains(&Pipeline{Created: 60}, map[string]bool{"a": true}))
	assert.False(t, (*MainBreak)(nil).Explains(of, map[string]bool{"a": true}))
}

func TestFailedStepKey(t *testing.T) {
	a := FailedStep{PipelineID: 1, Workflow: "w", Environ: map[string]string{"x": "1", "y": "2"}, Step: "s"}
	b := FailedStep{PipelineID: 2, Workflow: "w", Environ: map[string]string{"y": "2", "x": "1"}, Step: "s"}
	assert.Equal(t, a.Key(), b.Key())
	b.Environ["y"] = "3"
	assert.NotEqual(t, a.Key(), b.Key())
	assert.Equal(t, map[int64]map[string]bool{1: {a.Key(): true}, 2: {b.Key(): true}}, FailedByPipeline([]*FailedStep{&a, &b}))
}

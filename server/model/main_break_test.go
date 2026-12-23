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
	failed := FailedSteps{9: {"a": true, "b": true}, 8: {"c": true}, 7: {"b": true}, 5: {"a": true}}
	green := run(6, StatusSuccess, "x")

	assert.Nil(t, NewMainBreak(nil, failed))
	assert.Nil(t, NewMainBreak([]*Pipeline{green, run(5, StatusFailure, "x")}, failed), "green now")
	assert.Nil(t, NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), green, run(5, StatusFailure, "x")}, failed), "once")
	assert.Nil(t, NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), run(8, StatusError, "x"), green}, failed), "another step")

	last := run(9, StatusFailure, "anna")
	last.Parent = 8 // a restart
	b := NewMainBreak([]*Pipeline{last, run(8, StatusFailure, "renovate[bot]"), run(7, StatusTimeout, "bert"), green}, failed)
	assert.Equal(t, &MainBreak{Owner: "bert", GreenAt: 60, Failed: []string{"a", "b"}}, b)
	assert.Nil(t, NewMainBreak([]*Pipeline{last, run(7, StatusFailure, "renovate[bot]"), green}, failed), "nobody is to repair it")

	never := NewMainBreak([]*Pipeline{run(9, StatusFailure, "anna"), run(7, StatusFailure, "bert")}, failed)
	assert.Zero(t, never.GreenAt, "never green")

	// a forge may not tell the sender
	told := &Pipeline{ID: 8, Status: StatusFailure, Author: "cleo"}
	assert.Equal(t, "cleo", NewMainBreak([]*Pipeline{told, run(7, StatusFailure, "bert")}, FailedSteps{8: {"b": true}, 7: {"b": true}}).Owner)
	assert.False(t, b.Equal(never))
	assert.False(t, b.Equal(nil))
	assert.True(t, (*MainBreak)(nil).Equal(nil))
}

func TestMainBreakOwnerFor(t *testing.T) {
	b := &MainBreak{Owner: "bert", GreenAt: 60, Failed: []string{"a", "b"}}
	pull := &Pull{HeadCreatedAt: 61}
	assert.Equal(t, "bert", b.OwnerFor(pull, map[string]bool{"a": true}))
	assert.Empty(t, b.OwnerFor(pull, map[string]bool{"a": true, "own": true}))
	assert.Empty(t, b.OwnerFor(pull, nil), "its config may be wrong")
	assert.Empty(t, b.OwnerFor(&Pull{HeadCreatedAt: 60}, map[string]bool{"a": true}), "before it was green last")
	assert.Empty(t, (*MainBreak)(nil).OwnerFor(pull, map[string]bool{"a": true}))
}

func TestFailedStepKey(t *testing.T) {
	a := FailedStep{PipelineID: 1, Workflow: "w", Environ: map[string]string{"x": "1", "y": "2"}, Step: "s"}
	b := FailedStep{PipelineID: 2, Workflow: "w", Environ: map[string]string{"y": "2", "x": "1"}, Step: "s"}
	assert.Equal(t, a.Key(), b.Key())
	b.Environ["y"] = "3"
	assert.NotEqual(t, a.Key(), b.Key())
	failed := make(FailedSteps)
	failed.Add(&a)
	failed.Add(&b)
	assert.Equal(t, FailedSteps{1: {a.Key(): true}, 2: {b.Key(): true}}, failed)
}

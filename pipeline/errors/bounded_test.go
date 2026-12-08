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

package errors_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
)

func warning(i int) *pipeline_errors.PipelineError {
	return &pipeline_errors.PipelineError{
		Type: pipeline_errors.PipelineErrorTypeBadHabit, IsWarning: true,
		Message: "Consider adding a `when` block with an `event` filter to this step or the entire workflow",
		Data:    &pipeline_errors.BadHabitErrorData{File: "w.yaml", Field: fmt.Sprintf("steps.s%04d", i)},
	}
}

func TestBoundedKeepsFew(t *testing.T) {
	errs := []*pipeline_errors.PipelineError{warning(1), warning(2)}
	assert.Equal(t, errs, pipeline_errors.Bounded(errs))
	assert.Nil(t, pipeline_errors.Bounded(nil))
}

// A thousand warnings and a blocking error: the error first, then the
// warnings that fit, and one that tells the rest.
func TestBoundedCutsMany(t *testing.T) {
	var errs []*pipeline_errors.PipelineError
	for i := range 1000 {
		errs = append(errs, warning(i))
	}
	blocking := &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeCompiler, Message: "no steps"}
	errs = append(errs, blocking)

	kept := pipeline_errors.Bounded(errs)
	require.LessOrEqual(t, len(kept), pipeline_errors.MaxKept)
	data, err := json.Marshal(kept)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), pipeline_errors.MaxKeptBytes)
	assert.Same(t, blocking, kept[0], "the blocking error first")
	assert.Same(t, errs[0], kept[1], "then the warnings in order")
	last := kept[len(kept)-1]
	assert.True(t, last.IsWarning)
	assert.True(t, strings.HasPrefix(last.Message, fmt.Sprintf("%d more", 1001-(len(kept)-1))), last.Message)
}

// A few long ones are cut by their bytes.
func TestBoundedCutsLong(t *testing.T) {
	var errs []*pipeline_errors.PipelineError
	for range 20 {
		errs = append(errs, &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeGeneric, Message: strings.Repeat("x", 8<<10), IsWarning: true})
	}
	kept := pipeline_errors.Bounded(errs)
	data, err := json.Marshal(kept)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), pipeline_errors.MaxKeptBytes)
	assert.Less(t, len(kept), 20)
}

func blocking(i int) *pipeline_errors.PipelineError {
	return &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeLinter, Message: fmt.Sprintf("bad step %d", i)}
}

// TestBoundedLimits: at the limits.
func TestBoundedLimits(t *testing.T) {
	many := func(n int, of func(int) *pipeline_errors.PipelineError) []*pipeline_errors.PipelineError {
		var errs []*pipeline_errors.PipelineError
		for i := range n {
			errs = append(errs, of(i))
		}
		return errs
	}
	t.Run("MaxKept are kept as they are", func(t *testing.T) {
		errs := many(pipeline_errors.MaxKept, warning)
		assert.Equal(t, errs, pipeline_errors.Bounded(errs))
	})
	t.Run("one more is cut: MaxKept-1 and the rest told", func(t *testing.T) {
		kept := pipeline_errors.Bounded(many(pipeline_errors.MaxKept+1, warning))
		require.Len(t, kept, pipeline_errors.MaxKept)
		assert.Equal(t, "2 more errors and warnings are not kept", kept[len(kept)-1].Message)
		assert.True(t, kept[len(kept)-1].IsWarning)
	})
	t.Run("blocking ones left out are told as an error", func(t *testing.T) {
		kept := pipeline_errors.Bounded(many(150, blocking))
		require.Len(t, kept, pipeline_errors.MaxKept)
		assert.Equal(t, "bad step 0", kept[0].Message)
		last := kept[len(kept)-1]
		assert.Equal(t, "51 more errors and warnings are not kept", last.Message)
		assert.False(t, last.IsWarning, "blocking ones are among them")
	})
	t.Run("one error bigger than all the room is kept, cut", func(t *testing.T) {
		huge := &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeCompiler, Message: strings.Repeat("é", 30<<10)}
		kept := pipeline_errors.Bounded([]*pipeline_errors.PipelineError{huge})
		require.Len(t, kept, 1)
		assert.False(t, kept[0].IsWarning)
		assert.Less(t, len(kept[0].Message), 5<<10)
		assert.True(t, strings.HasPrefix(kept[0].Message, "éé"))
		assert.Len(t, huge.Message, 60<<10, "the error given is left as it is")
	})
}

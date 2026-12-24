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

package ran

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type steps struct {
	reads int
	err   error
}

func (s *steps) StepListFromWorkflowFind(w *model.Workflow) ([]*model.Step, error) {
	s.reads++
	return []*model.Step{
		{ID: 1, Name: "build", Type: model.StepTypeClone},
		{ID: 2, Name: "build", Type: model.StepTypeService},
		{ID: 3, Name: "build", Type: model.StepTypeCommands, PipelineID: w.PipelineID},
	}, s.err
}

func TestFind(t *testing.T) {
	store := new(steps)
	s, w := New(store), &model.Workflow{ID: 7, PipelineID: 70}
	for range 2 {
		step, err := s.Find(w, 5, "build")
		require.NoError(t, err)
		assert.Equal(t, []int64{3, 70, 5}, []int64{step.ID, step.PipelineID, step.PipelineNumber})
	}
	none, err := s.Find(w, 5, "test")
	require.NoError(t, err)
	assert.Nil(t, none)
	assert.Equal(t, 1, store.reads)

	store.err = errors.New("away")
	_, err = s.Find(&model.Workflow{ID: 8}, 5, "build")
	assert.Error(t, err)
}

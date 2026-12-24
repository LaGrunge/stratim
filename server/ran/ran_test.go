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
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

type steps struct {
	reads int
	gets  int
	err   error
	// expires is when the files do.
	expires int64
}

func (s *steps) StepGet(id int64) (*model.Step, error) {
	s.gets++
	if id == 40 {
		return &model.Step{ID: 40, PipelineID: 30, Attempt: 2}, s.err
	}
	return nil, types.ErrRecordNotExist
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

// A step the workflow credited ran in another pipeline, which may be deleted.
func TestFindCredited(t *testing.T) {
	store := new(steps)
	s, w := New(store), &model.Workflow{ID: 7, PipelineID: 70, ReusedSteps: []*model.ReusedStep{
		{Kind: "finalizer", Name: "pack", StepID: 41, PipelineNumber: 3},
		{Kind: "step", Name: "pack", N: 1, StepID: 40, PipelineNumber: 3},
		{Kind: "clone", Name: "clone", StepID: 42, PipelineNumber: 3},
		{Kind: "step", Name: "gone", StepID: 43, PipelineNumber: 2},
	}}
	for range 2 {
		step, err := s.Find(w, 5, "pack")
		require.NoError(t, err)
		assert.Equal(t, []int64{40, 30, 3}, []int64{step.ID, step.PipelineID, step.PipelineNumber})
		assert.Equal(t, 2, step.Attempt)
	}
	for range 2 {
		_, err := s.Find(w, 5, "gone")
		require.EqualError(t, err, "pipeline #2 that made it was deleted")
		assert.IsType(t, new(DeletedError), err)
	}
	assert.Equal(t, []int{1, 2}, []int{store.reads, store.gets})
	none, err := s.Find(w, 5, "clone")
	require.NoError(t, err)
	assert.Nil(t, none)
}

func (s *steps) OutputsOfStep(id int64) ([]*model.StepOutput, error) {
	if id != 40 {
		return nil, s.err
	}
	return []*model.StepOutput{{Name: "packages", Attempt: 2, State: model.OutputKept, Expires: s.expires}, {Name: "old", Attempt: 1, State: model.OutputKept}}, s.err
}

// What expired is not kept, though it is not deleted yet.
func TestKept(t *testing.T) {
	w := &model.Workflow{ID: 7, ReusedSteps: []*model.ReusedStep{{Kind: "step", Name: "pack", StepID: 40, PipelineNumber: 3, State: model.StatusSuccess}}}
	store := new(steps)
	kept, err := New(store).Kept(w, 5, "pack", "packages")
	require.NoError(t, err)
	assert.Nil(t, kept)
	store.expires = time.Now().Add(time.Hour).Unix()
	kept, err = New(store).Kept(w, 5, "pack", "packages")
	require.NoError(t, err)
	require.NotNil(t, kept)
	assert.Equal(t, "packages", kept.Name)
}

// Of the attempt that ran the files are told, wherever that was.
func TestLack(t *testing.T) {
	w := &model.Workflow{ID: 7, PipelineID: 70, ReusedSteps: []*model.ReusedStep{
		{Kind: "step", Name: "pack", StepID: 40, PipelineNumber: 3, State: model.StatusSuccess}, {Kind: "step", Name: "gone", StepID: 41, PipelineNumber: 4},
	}}
	for name, want := range map[string]Lack{
		"pack/packages": {Ran: true, Had: true, Expired: 77, Why: "its files expired on 1970-01-01 00:01 UTC"},
		"pack/old":      {Ran: true, Why: "the server was not told of it"},
		"gone/packages": {Ran: true, Had: true, Why: "pipeline #4 that made it was deleted"},
		"none/packages": {},
	} {
		step, output, _ := strings.Cut(name, "/")
		lack, err := New(&steps{expires: 77}).Lack(w, 5, step, output)
		require.NoError(t, err)
		assert.Equal(t, want, lack, name)
	}
}

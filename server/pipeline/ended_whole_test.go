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

//go:build test

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
)

// recordedJobs are the pipelines told to have ended whole, and the workflows
// told to have ended, each with its pipeline.
type recordedJobs struct {
	pipelines []int64
	workflows [][2]int64
	err       error
}

func (j *recordedJobs) Ended(pipelineID int64) error {
	j.pipelines = append(j.pipelines, pipelineID)
	return j.err
}

func (j *recordedJobs) WorkflowEnded(pipelineID, workflowID int64) error {
	j.workflows = append(j.workflows, [2]int64{pipelineID, workflowID})
	return j.err
}

// take is what was told since the last take.
func (j *recordedJobs) take() []int64 {
	taken := j.pipelines
	j.pipelines = nil
	return taken
}

// A pipeline is told to have ended whole by its last end: that of its last
// workflow, or for a restart of the last one it took over.
func TestEndedWhole(t *testing.T) {
	p := newSharedPipelines(t)
	told := &recordedJobs{err: errors.New("the store is away")} // which ends nothing otherwise
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Jobs: told}
	p.end(t, e, p.restarted, p.rerun, model.StatusSuccess, 10)
	assert.Empty(t, told.take(), "it waits for the workflow it took over")
	p.end(t, e, p.original, p.slow, model.StatusSuccess, 20)
	assert.Equal(t, []int64{p.original.ID, p.restarted.ID}, told.take())
	assert.Equal(t, model.StatusSuccess, p.get(t, p.restarted).Status)
	assert.Equal(t, [][2]int64{{p.restarted.ID, p.rerun.ID}, {p.original.ID, p.slow.ID}}, told.workflows, "each as it ended, of its own pipeline")
}

// A restart canceled ended whole once its own workflows did: the one it took
// over is the other pipeline's.
func TestEndedWholeCanceledRestart(t *testing.T) {
	p := newSharedPipelines(t)
	told := &recordedJobs{}
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Jobs: told}
	won, err := p.store.PipelineCancel(&model.Pipeline{ID: p.restarted.ID, Status: model.StatusKilled, Finished: 9, CancelInfo: &model.CancelInfo{CanceledByUser: "me"}})
	require.NoError(t, err)
	require.True(t, won)
	assert.Empty(t, told.take(), "its agent still stops the workflow")
	p.end(t, e, p.restarted, p.rerun, model.StatusKilled, 10)
	assert.Equal(t, []int64{p.restarted.ID}, told.take())
}

// A cancel tells of a pipeline that nothing ends any more: one whose
// workflows were pending; not of one an agent stops.
func TestEndedWholeCancel(t *testing.T) {
	p := newSharedPipelines(t)
	told := &recordedJobs{}
	e := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Jobs: told}
	var stops []string
	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).RunAndReturn(func(context.Context, []string, bool) ([]string, error) { return stops, nil })
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil)
	withScheduler(t, scheduler)
	cancel := func(state model.StatusValue) *model.Pipeline {
		pending := &model.Pipeline{RepoID: p.repo.ID, Status: model.StatusRunning, Created: time.Now().Unix()}
		require.NoError(t, p.store.CreatePipeline(pending))
		w := &model.Workflow{PipelineID: pending.ID, PID: 1, Name: "w", State: state}
		require.NoError(t, p.store.WorkflowsCreate([]*model.Workflow{w}))
		stops = nil
		if state == model.StatusRunning {
			stops = []string{fmt.Sprint(w.ID)}
		}
		require.NoError(t, Cancel(t.Context(), forge_mocks.NewMockForge(t), p.store, e, p.repo, nil, pending, &model.CancelInfo{SupersededBy: 9}))
		return pending
	}
	pending := cancel(model.StatusPending)
	assert.Equal(t, []int64{pending.ID}, told.take())
	cancel(model.StatusRunning)
	assert.Empty(t, told.take(), "told when its agent stopped it")
}

// A pipeline that ends with an error of its own is told of too, before that is
// written; without a WorkflowEnd it ends all the same.
func TestEndedWholeWithError(t *testing.T) {
	p := newSharedPipelines(t)
	told := &recordedJobs{}
	ctx := InjectWorkflowEnd(t.Context(), WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Jobs: told})
	scheduler := scheduler_mocks.NewMockScheduler(t)
	scheduler.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil)
	scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	withScheduler(t, scheduler)
	for name, end := range map[string]func(ctx context.Context, pl *model.Pipeline) error{
		"a config that does not parse": func(ctx context.Context, pl *model.Pipeline) error {
			return updatePipelineWithErr(ctx, p.store, pl, p.repo, errors.New("no yaml"))
		},
		"a restart that fails": func(ctx context.Context, pl *model.Pipeline) error {
			return failUnstartedPipeline(ctx, p.store, pl, p.repo, errors.New("no queue"))
		},
	} {
		for _, ctx := range []context.Context{ctx, t.Context()} {
			pl := &model.Pipeline{RepoID: p.repo.ID, Status: model.StatusPending}
			require.NoError(t, p.store.CreatePipeline(pl))
			require.NoError(t, end(ctx, pl), name)
			assert.Equal(t, model.StatusError, p.get(t, pl).Status, name)
			if _, ok := WorkflowEndFromContext(ctx); ok {
				assert.Equal(t, []int64{pl.ID}, told.take(), name)
			}
			assert.Empty(t, told.take(), name)
		}
	}
}

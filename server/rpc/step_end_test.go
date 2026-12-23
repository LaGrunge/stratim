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

package rpc

import (
	"context"
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/metric"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	log_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/log/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// The end of a step the store did not take is reported again while the store
// is away; whatever was written of it, the end is counted and its log
// finalized once.
func TestUpdateStepEndAgain(t *testing.T) {
	away, broken := mysql.ErrInvalidConn, errors.New("no such column")
	for name, c := range map[string]struct {
		write, list error // of the first report
		written     bool  // though the store told an error
		repo, tree  error // read by the cancel of the pipeline
		first       error
		failures    float64
	}{
		"not written":                  {write: away, first: away, failures: 1},
		"written, the answer lost":     {write: away, written: true, first: away, failures: 0},
		"written, not told of":         {written: true, list: away, first: away, failures: 1},
		"written, the cancel not":      {written: true, repo: away, first: away, failures: 1},
		"written, the cancel no more":  {written: true, tree: away, first: away, failures: 1},
		"an error that does not pass":  {write: broken, failures: 0},
		"a cancel that does not pass":  {written: true, repo: broken, failures: 1},
		"written and told of, no more": {written: true, failures: 1},
	} {
		t.Run(name, func(t *testing.T) {
			logs := log_mocks.NewMockService(t)
			origLogs, origFailures, origDurations := server.Config.Services.LogStore, metric.FailurePipelineStepInfoCount, metric.StepDurationRecord
			failures := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "failures"}, []string{"workflow", "repo", "step", "type"})
			durations := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "durations"}, []string{"workflow", "repo", "step", "type"})
			server.Config.Services.LogStore, metric.FailurePipelineStepInfoCount, metric.StepDurationRecord = logs, failures, durations
			t.Cleanup(func() {
				server.Config.Services.LogStore, metric.FailurePipelineStepInfoCount, metric.StepDurationRecord = origLogs, origFailures, origDurations
			})

			first, stored, canceling := true, *defaultStep(model.StatusRunning), false
			stored.Started, stored.Failure = 100, model.FailureCancel
			workflow := defaultWorkflow(model.StatusRunning)
			s := store_mocks.NewMockStore(t)
			s.EXPECT().RestartsTakingOver(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			s.EXPECT().WorkflowLoad(int64(30)).Return(workflow, nil)
			s.EXPECT().AgentFind(int64(1)).Return(defaultAgent(), nil)
			s.EXPECT().StepByUUID("step-uuid-123").RunAndReturn(func(string) (*model.Step, error) {
				step := stored
				return &step, nil
			})
			s.EXPECT().GetPipeline(int64(20)).RunAndReturn(func(int64) (*model.Pipeline, error) {
				if canceling = stored.State.IsDone(); canceling && (!first || c.repo == nil && c.tree == nil) {
					return defaultPipeline(model.StatusKilled), nil // canceled by now
				}
				return defaultPipeline(model.StatusRunning), nil
			})
			s.EXPECT().GetRepo(int64(10)).RunAndReturn(func(int64) (*model.Repo, error) {
				if first && canceling && c.repo != nil {
					return nil, c.repo
				}
				return defaultRepo(), nil
			})
			s.EXPECT().StepReport(mock.Anything, model.StatusRunning).RunAndReturn(func(step *model.Step, _ model.StatusValue) (bool, error) {
				if !first || c.write == nil || c.written {
					stored = *step
				}
				if first {
					return c.write == nil, c.write
				}
				return true, nil
			})
			s.EXPECT().StepListFromWorkflowFind(workflow).RunAndReturn(func(*model.Workflow) ([]*model.Step, error) {
				if first {
					return []*model.Step{&stored}, c.list
				}
				return []*model.Step{&stored}, nil
			}).Maybe()
			s.EXPECT().WorkflowGetTree(mock.Anything).Return(nil, c.tree).Maybe()
			logs.EXPECT().StepFinished(mock.Anything, mock.Anything).Return(nil).Once()

			r := newTestRPC(t, s, nil)
			ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
			state := rpc.StepState{StepUUID: "step-uuid-123", Started: 100, Finished: 110, Exited: true, ExitCode: 1}
			err := r.Update(ctx, "30", 0, state)
			if c.first == nil {
				require.NoError(t, err, "the agent does not report again")
			} else {
				require.ErrorIs(t, err, c.first)
				first = false
				require.NoError(t, r.Update(ctx, "30", 0, state))
				assert.Equal(t, model.StatusFailure, stored.State)
			}
			assert.InDelta(t, c.failures, testutil.ToFloat64(failures.WithLabelValues("test-workflow", defaultRepo().FullName, stored.Name, string(stored.Type))), 0)
			var timed dto.Metric
			duration, ok := durations.WithLabelValues("test-workflow", defaultRepo().FullName, stored.Name, string(stored.Type)).(prometheus.Metric)
			require.True(t, ok)
			require.NoError(t, duration.Write(&timed))
			assert.InDelta(t, c.failures, timed.GetHistogram().GetSampleCount(), 0, "timed as often")
		})
	}
}

// A skip the store did not take is told again too: a step left pending would
// be killed with the end of its workflow.
func TestUpdateSkipAgain(t *testing.T) {
	stored, workflow := *defaultStep(model.StatusPending), defaultWorkflow(model.StatusRunning)
	s := store_mocks.NewMockStore(t)
	s.EXPECT().WorkflowLoad(int64(30)).Return(workflow, nil)
	s.EXPECT().AgentFind(int64(1)).Return(defaultAgent(), nil)
	s.EXPECT().StepByUUID("step-uuid-123").Return(&stored, nil)
	s.EXPECT().GetPipeline(int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
	s.EXPECT().GetRepo(int64(10)).Return(defaultRepo(), nil)
	s.EXPECT().StepReport(mock.Anything, model.StatusPending).Return(false, mysql.ErrInvalidConn).Once()
	s.EXPECT().StepReport(mock.Anything, model.StatusPending).Return(true, nil).Once()
	s.EXPECT().StepListFromWorkflowFind(workflow).Return([]*model.Step{&stored}, nil).Once()
	r := newTestRPC(t, s, nil)
	ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
	state := rpc.StepState{StepUUID: "step-uuid-123", Skipped: true}
	require.ErrorIs(t, r.Update(ctx, "30", 0, state), mysql.ErrInvalidConn)
	require.NoError(t, r.Update(ctx, "30", 0, state))
	assert.Equal(t, model.StatusSkipped, stored.State)
}

// The end told again of a step whose workflow ended meanwhile has its log
// finalized, and is told no more.
func TestUpdateStepEndAfterWorkflowEnd(t *testing.T) {
	logs := log_mocks.NewMockService(t)
	original := server.Config.Services.LogStore
	server.Config.Services.LogStore = logs
	t.Cleanup(func() { server.Config.Services.LogStore = original })
	logs.EXPECT().StepFinished(mock.Anything, mock.Anything).Return(nil).Once()
	s := store_mocks.NewMockStore(t)
	s.EXPECT().WorkflowLoad(int64(30)).Return(defaultWorkflow(model.StatusSuccess), nil)
	s.EXPECT().AgentFind(int64(1)).Return(defaultAgent(), nil)
	s.EXPECT().StepByUUID("step-uuid-123").Return(defaultStep(model.StatusSuccess), nil)
	s.EXPECT().GetPipeline(int64(20)).Return(defaultPipeline(model.StatusRunning), nil)
	s.EXPECT().GetRepo(int64(10)).Return(defaultRepo(), nil)
	r := newTestRPC(t, s, nil)
	ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
	require.NoError(t, r.Update(ctx, "30", 0, rpc.StepState{StepUUID: "step-uuid-123", Started: 100, Finished: 110, Exited: true}))
}

// The end of a pipeline was written, the answer of the store lost: the Done
// made again tells of it, as nobody was told.
func TestDoneAgainTellsTheEnd(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	workflow := defaultWorkflow(model.StatusSuccess)
	s.EXPECT().WorkflowLoad(int64(30)).Return(workflow, nil)
	s.EXPECT().StepListFromWorkflowFind(mock.Anything).Return(nil, nil)
	s.EXPECT().AgentFind(int64(1)).Return(defaultAgent(), nil)
	s.EXPECT().GetPipeline(int64(20)).Return(defaultPipeline(model.StatusSuccess), nil)
	s.EXPECT().GetRepo(int64(10)).Return(defaultRepo(), nil)
	s.EXPECT().WorkflowGetTree(mock.Anything).Return([]*model.Workflow{workflow}, nil)
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().Done(mock.Anything, "30", model.StatusSuccess).Return(queue.ErrNotFound)
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.MatchedBy(func(p *model.Pipeline) bool {
		return p.Status == model.StatusSuccess && len(p.Workflows) == 1
	})).Return(nil).Once()
	r := newTestRPC(t, s, nil)
	r.scheduler = sched
	ctx := context.WithValue(t.Context(), agentIDKey, int64(1))
	assert.ErrorIs(t, r.Done(ctx, "30", 0, rpc.WorkflowState{Started: 100, Finished: 200}), ErrAgentIllegalWorkflowReRunStateChange)
}

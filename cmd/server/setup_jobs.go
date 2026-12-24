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

package main

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/flakes"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/logseal"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/rpc"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/stats"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/testresults"
)

// setupJobs is the runner of the background jobs, every kind handled: each
// kind's package registers it here, given what it needs, and its producers
// are given the runner as a jobs.Enqueuer, never the runner itself, which
// only the server starts and stops.
func setupJobs(s store.Store, logs service_log.Service, pullSync *pulls.Reader, kept *outputs.Service, seal *logseal.Sealer, registerer prometheus.Registerer) (*jobs.Runner, error) {
	runner, err := jobs.New(s, jobs.Options{Registerer: registerer})
	if err != nil {
		return nil, err
	}
	if err := pullSync.Register(runner, registerer); err != nil {
		return nil, err
	}
	if err := testresults.Register(runner, s, logs); err != nil {
		return nil, err
	}
	if err := stats.Register(runner, s); err != nil {
		return nil, err
	}
	if err := flakes.Register(runner, s, func() string { return server.Config.Pipeline.DefaultClonePlugin }); err != nil {
		return nil, err
	}
	if err := kept.Register(runner, registerer); err != nil {
		return nil, err
	}
	if err := seal.Register(runner, registerer); err != nil {
		return nil, err
	}
	return runner, nil
}

// pipelineJobs are the jobs of the pipelines and the workflows that ended: each
// kind's that is about one, so that the end of workflows names none.
type pipelineJobs struct {
	queue jobs.Enqueuer
}

// newPipelineJobs queues on runner; nil if there is none.
func newPipelineJobs(runner *jobs.Runner) pipeline.PipelineJobs {
	if runner == nil {
		return nil
	}
	return pipelineJobs{queue: runner}
}

func (j pipelineJobs) Ended(pipelineID int64) error {
	return stats.Enqueue(j.queue, pipelineID)
}

func (j pipelineJobs) WorkflowEnded(pipelineID, workflowID int64) error {
	return flakes.Enqueue(j.queue, pipelineID, workflowID)
}

// stepJobs are the jobs of the steps that end: each kind's that is about a
// step's end, so that the RPC server names none.
type stepJobs struct {
	queue jobs.Enqueuer
	seal  *logseal.Sealer
}

// newStepJobs queues on runner; nil if there is none.
func newStepJobs(runner *jobs.Runner, seal *logseal.Sealer) rpc.StepJobs {
	if runner == nil {
		return nil
	}
	return stepJobs{queue: runner, seal: seal}
}

func (j stepJobs) Ended(step *model.Step) error {
	return errors.Join(testresults.Enqueue(j.queue, step), j.seal.Ended(j.queue, step))
}

func (j stepJobs) Logged(step *model.Step) error {
	return errors.Join(testresults.EnqueueLate(j.queue, step), j.seal.Logged(j.queue, step))
}

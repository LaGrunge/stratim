// Copyright 2022 Woodpecker Authors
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
	"encoding/json"
	"errors"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// WoodpeckerServer is a grpc server implementation.
type WoodpeckerServer struct {
	proto.UnimplementedWoodpeckerServer
	peer RPC
}

// NewWoodpeckerServer creates a WoodpeckerServer; end follows the end of
// the workflows its agents report done, or it settles; stepJobs queues the
// background jobs of the steps that end, none if nil; kept keeps the
// outputs of the steps, none are if nil.
func NewWoodpeckerServer(scheduler scheduler.Scheduler, logger logging.Log, store store.Store, end pipeline.WorkflowEnd,
	stepJobs StepJobs, kept *outputs.Service,
) proto.WoodpeckerServer {
	s := &WoodpeckerServer{peer: RPC{
		store:     store,
		scheduler: scheduler,
		logger:    logger,
		end:       end,
		stepJobs:  stepJobs,
		outputs:   kept,
	}}
	if scheduler != nil {
		scheduler.SetCanceledExpiredHandler(s.peer.settleWorkflow)
		scheduler.SetAttemptEndedHandler(s.peer.attemptEnded)
	}
	return s
}

// finalizeDeadline is when the finalizers' time ends that lasts leftMs
// milliseconds from now.
func finalizeDeadline(leftMs int64, now time.Time) time.Time {
	return now.Add(time.Duration(leftMs) * time.Millisecond)
}

// Version returns the server- & grpc-version.
func (s *WoodpeckerServer) Version(_ context.Context, _ *proto.Empty) (*proto.VersionResponse, error) {
	return &proto.VersionResponse{
		GrpcVersion:   proto.Version,
		ServerVersion: version.String(),
	}, nil
}

// Next blocks until it provides the next workflow to execute from the queue.
func (s *WoodpeckerServer) Next(c context.Context, req *proto.NextRequest) (*proto.NextResponse, error) {
	filter := rpc.Filter{
		Labels:   req.GetFilter().GetLabels(),
		Attempts: req.GetAttempts(),
	}

	res := new(proto.NextResponse)
	pipeline, err := s.peer.Next(c, filter)
	if err != nil || pipeline == nil {
		return res, err
	}

	res.Workflow = new(proto.Workflow)
	res.Workflow.Id = pipeline.ID
	res.Workflow.Timeout = pipeline.Timeout
	res.Workflow.Attempt = int32(pipeline.Attempt)
	res.Workflow.Payload, err = json.Marshal(pipeline.Config)

	return res, err
}

// Init let agent signals to server the workflow is initialized.
func (s *WoodpeckerServer) Init(c context.Context, req *proto.InitRequest) (*proto.Empty, error) {
	state := rpc.WorkflowState{
		Started:  req.GetState().GetStarted(),
		Finished: req.GetState().GetFinished(),
		Error:    req.GetState().GetError(),
	}
	res := new(proto.Empty)
	err := s.peer.Init(c, req.GetId(), int(req.GetAttempt()), state)
	return res, err
}

// Update let agent updates the step state at the server.
func (s *WoodpeckerServer) Update(c context.Context, req *proto.UpdateRequest) (*proto.Empty, error) {
	state := rpc.StepState{
		StepUUID: req.GetState().GetStepUuid(),
		Started:  req.GetState().GetStarted(),
		Finished: req.GetState().GetFinished(),
		Exited:   req.GetState().GetExited(),
		Error:    req.GetState().GetError(),
		ExitCode: int(req.GetState().GetExitCode()),
		Canceled: req.GetState().GetCanceled(),
		Skipped:  req.GetState().GetSkipped(),
		TimedOut: req.GetState().GetTimedOut(),

		BuiltCommit: req.GetState().GetBuiltCommit(),
		ImageDigest: req.GetState().GetImageDigest(),
	}
	if after := req.GetState().GetAfter(); after != nil {
		state.After = &rpc.AfterState{
			CommandsStatus:   after.GetCommandsStatus(),
			CommandsExitCode: int(after.GetCommandsExitCode()),
			CommandsError:    after.GetCommandsError(),
			CommandsFinished: after.GetCommandsFinished(),
			Status:           after.GetStatus(),
			Started:          after.GetStarted(),
			Finished:         after.GetFinished(),
			ExitCode:         int(after.GetExitCode()),
			Error:            after.GetError(),
			LogFrom:          int(after.GetLogFrom()),
		}
	}
	res := new(proto.Empty)
	err := s.peer.Update(c, req.GetId(), int(req.GetAttempt()), state)
	return res, err
}

// Done let agent signal to server the workflow has stopped.
func (s *WoodpeckerServer) Done(c context.Context, req *proto.DoneRequest) (*proto.Empty, error) {
	state := rpc.WorkflowState{
		Started:  req.GetState().GetStarted(),
		Finished: req.GetState().GetFinished(),
		Error:    req.GetState().GetError(),
		Canceled: req.GetState().GetCanceled(),
		TimedOut: req.GetState().GetTimedOut(),
	}
	res := new(proto.Empty)
	err := s.peer.Done(c, req.GetId(), int(req.GetAttempt()), state)
	return res, err
}

// Wait blocks until the workflow is complete.
// Also signals via err if workflow got canceled.
func (s *WoodpeckerServer) Wait(c context.Context, req *proto.WaitRequest) (*proto.WaitResponse, error) {
	res := new(proto.WaitResponse)
	wait := s.peer.Wait
	if req.GetAfterCancel() {
		// an agent of this release waiting to stop its finalizers; an older
		// one never asks
		wait = s.peer.WaitKilled
	}
	canceled, err := wait(c, req.GetId(), int(req.GetAttempt()))
	res.Canceled = canceled
	return res, err
}

// Extend extends the workflow deadline.
func (s *WoodpeckerServer) Extend(c context.Context, req *proto.ExtendRequest) (*proto.Empty, error) {
	res := new(proto.Empty)
	if req.FinalizeLeftMs != nil {
		// an agent of this release whose finalizers run; an older one never
		// tells. How long they last, counted from the server's clock.
		return res, s.peer.ExtendFinalizing(c, req.GetId(), int(req.GetAttempt()), finalizeDeadline(req.GetFinalizeLeftMs(), time.Now()))
	}
	err := s.peer.Extend(c, req.GetId(), int(req.GetAttempt()))
	return res, err
}

func (s *WoodpeckerServer) Log(c context.Context, req *proto.LogRequest) (*proto.Empty, error) {
	err := writeLogBatch(req, time.Now(), func(stepUUID string, entries []*rpc.LogEntry) error {
		err := s.peer.Log(c, stepUUID, entries[0].Attempt, entries)
		if errors.Is(err, rpc.ErrAttemptOver) {
			// dropped: refused, the agent would take the lines of the other
			// workflows in the batch for lost too
			log.Debug().Err(err).Msg("dropped the log entries of an attempt that is over")
			return nil
		}
		if err != nil {
			log.Error().Err(err).Msg("could not write log entries")
			return err
		}
		return nil
	})
	return new(proto.Empty), err
}

// sendAgain is how much sense it makes to send lines again that failed so: more if
// that may help soon, some if they could not be stored, none if they are refused.
func sendAgain(err error) int {
	if transient.Is(err) {
		return 2 //nolint:mnd // the most of three
	}
	if _, notStored := errors.AsType[logNotStoredError](err); notStored {
		return 1
	}
	return 0
}

// writeLogBatch writes the entries of req, received then, with write, step
// by step (and attempt), in order: all of them, returning the first error of those
// that sendAgain tells most of. The agent sends the whole batch again on such an
// error: the lines written already are dropped then.
//
// When an entry was taken is told on the agent's clock; it is moved to the
// server's by the time from it to the request sent, on the same clock, so
// that the clocks of agent and server need not agree.
func writeLogBatch(req *proto.LogRequest, received time.Time, write func(stepUUID string, entries []*rpc.LogEntry) error) error {
	var (
		entries  []*rpc.LogEntry
		stepUUID string
		firstErr error
	)
	flush := func() {
		if len(entries) == 0 {
			return
		}
		if err := write(stepUUID, entries); err != nil && (firstErr == nil || sendAgain(err) > sendAgain(firstErr)) {
			firstErr = err
		}
	}
	for _, reqEntry := range req.GetLogEntries() {
		entry := &rpc.LogEntry{
			Data:     reqEntry.GetData(),
			Line:     int(reqEntry.GetLine()),
			Time:     reqEntry.GetTime(),
			StepUUID: reqEntry.GetStepUuid(),
			Type:     int(reqEntry.GetType()),
			Taken:    takenOnServer(reqEntry.GetTaken(), req.GetSent(), received),
			Attempt:  int(reqEntry.GetAttempt()),
		}
		if entry.StepUUID != stepUUID || len(entries) > 0 && entries[0].Attempt != entry.Attempt {
			flush()
			stepUUID = entry.StepUUID
			entries = nil
		}
		entries = append(entries, entry)
	}
	flush()
	return firstErr
}

// RegisterAgent register our agent to the server.
func (s *WoodpeckerServer) RegisterAgent(c context.Context, req *proto.RegisterAgentRequest) (*proto.RegisterAgentResponse, error) {
	res := new(proto.RegisterAgentResponse)
	agentInfo := req.GetInfo()
	agentID, err := s.peer.RegisterAgent(c, rpc.AgentInfo{
		Version:      agentInfo.GetVersion(),
		Platform:     agentInfo.GetPlatform(),
		Backend:      agentInfo.GetBackend(),
		Capacity:     int(agentInfo.GetCapacity()),
		CustomLabels: agentInfo.GetCustomLabels(),
		Lacks:        agentInfo.GetLacks(),
	})
	res.AgentId = agentID
	return res, err
}

// UnregisterAgent unregister our agent from the server.
func (s *WoodpeckerServer) UnregisterAgent(ctx context.Context, _ *proto.Empty) (*proto.Empty, error) {
	err := s.peer.UnregisterAgent(ctx)
	return new(proto.Empty), err
}

// ReportHealth reports health status of the agent to the server.
func (s *WoodpeckerServer) ReportHealth(c context.Context, req *proto.ReportHealthRequest) (*proto.Empty, error) {
	res := new(proto.Empty)
	err := s.peer.ReportHealth(c, req.GetStatus(), req.GetSending())
	return res, err
}

// takenOnServer is when an entry taken then, in a request sent then, both
// on the agent's clock in unix milliseconds, was taken on the server's
// clock: 0 if the agent does not tell.
func takenOnServer(taken, sent int64, received time.Time) int64 {
	if taken <= 0 || sent <= 0 {
		return 0
	}
	return received.UnixMilli() - max(sent-taken, 0)
}

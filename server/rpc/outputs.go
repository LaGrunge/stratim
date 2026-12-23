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
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// putIdle is for how long a Put waits for the next bytes of its agent.
const putIdle = time.Minute

// OutputsServer lets agents keep the outputs of the steps they ran.
type OutputsServer struct {
	proto.UnimplementedStratimOutputsServer
	peer    *RPC
	outputs *outputs.Service
	// stopping is done once the server stops: the Puts end then.
	stopping context.Context //nolint:containedctx // of the server, not of a call
	idle     time.Duration
}

// declareOutputs keeps which outputs the steps of a workflow declare that its
// agent is about to get. The workflow runs also if that fails, its outputs are
// not taken then.
func (s *RPC) declareOutputs(c context.Context, w *rpc.Workflow) {
	if s.outputs == nil || w.Config == nil {
		return
	}
	declared := declarations(w)
	if len(declared) == 0 {
		return
	}
	id, err := strconv.ParseInt(w.ID, 10, 64)
	if err == nil {
		var workflow *model.Workflow
		workflow, err = s.store.WorkflowLoad(id)
		if err == nil && workflow.Attempt != w.Attempt {
			return // over already: they are declared for the next one
		}
		if err == nil {
			md, _ := metadata.FromIncomingContext(c)
			err = s.outputs.Declare(workflow, declared, slices.Contains(md.Get(rpc.CapabilitiesHeader), rpc.CapabilityOutputs))
		}
	}
	if err != nil {
		log.Error().Err(err).Str("workflow", w.ID).Msg("cannot keep which outputs its steps declare")
	}
}

// logOutputsNotKept writes to the log of a step that ended why its outputs are
// not kept, for an agent of a version that does not tell. The step ends the same
// if that fails.
func (s *RPC) logOutputsNotKept(c context.Context, step *model.Step) {
	md, _ := metadata.FromIncomingContext(c)
	if s.outputs == nil || slices.Contains(md.Get(rpc.CapabilitiesHeader), rpc.CapabilityOutputs) {
		return
	}
	rows, err := s.store.OutputsOfStep(step.ID)
	if err != nil {
		log.Error().Err(err).Int64("step", step.ID).Msg("cannot tell which outputs of the step are not kept")
		return
	}
	var lines []*model.LogEntry
	for _, o := range rows {
		if o.Attempt == step.Attempt && o.State == model.OutputFailed && o.Reason == model.OutputAgentTooOld {
			lines = append(lines, &model.LogEntry{
				StepID: step.ID, Time: max(step.Finished-step.Started, 0), Type: model.LogEntryStdout, Attempt: step.Attempt,
				Data: fmt.Appendf(nil, "outputs: %s: not kept: %s", o.Name, o.Reason),
			})
		}
	}
	if len(lines) == 0 {
		return
	}
	logs := server.Config.Services.LogStore
	last, err := logs.LogLastLine(c, step)
	if err == nil {
		for i, line := range lines {
			line.Line = last + 1 + i
		}
		err = logs.LogAppend(c, step, lines)
	}
	if err != nil {
		log.Error().Err(err).Int64("step", step.ID).Msg("cannot write to the log which outputs are not kept")
		return
	}
	if err := s.logger.Write(c, step.ID, lines); err != nil {
		log.Debug().Err(err).Int64("step", step.ID).Msg("nobody follows the log of the step")
	}
}

// declarations are the outputs the steps of a workflow with a config declare.
func declarations(w *rpc.Workflow) []outputs.Declaration {
	var declared []outputs.Declaration
	for _, stage := range w.Config.Stages {
		for _, step := range stage.Steps {
			for _, o := range step.Outputs {
				declared = append(declared, outputs.Declaration{StepUUID: step.UUID, Name: o.Name, Keep: o.Keep})
			}
		}
	}
	return declared
}

// storedDeclarations are those of the config the queue keeps of a workflow
// until it ends; none after.
func (s *RPC) storedDeclarations(workflowID string) ([]outputs.Declaration, error) {
	task, err := s.store.TaskGet(workflowID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	w := new(rpc.Workflow)
	if err := json.Unmarshal(task.Data, w); err != nil || w.Config == nil {
		return nil, err
	}
	return declarations(w), nil
}

// of gives the step a call is about.
func (s *OutputsServer) of(c context.Context, asked *proto.OutputStep) (outputs.Step, error) {
	// the step before the lease: were the step read after it, the lease of an
	// attempt that ends in between would let its agent tell of the step of the
	// next one
	step, err := s.peer.store.StepByUUID(asked.GetStepUuid())
	if errors.Is(err, types.ErrRecordNotExist) {
		return outputs.Step{}, fmt.Errorf("%w: there is no step %q", outputs.ErrOver, asked.GetStepUuid())
	}
	if err != nil {
		return outputs.Step{}, err
	}
	l, err := s.peer.lease(c, asked.GetWorkflowId(), int(asked.GetAttempt()))
	if errors.Is(err, types.ErrRecordNotExist) {
		return outputs.Step{}, fmt.Errorf("%w: there is no workflow %q", outputs.ErrOver, asked.GetWorkflowId())
	}
	if _, isNumber := errors.AsType[*strconv.NumError](err); isNumber {
		return outputs.Step{}, fmt.Errorf("%w: workflow %q", outputs.ErrInvalid, asked.GetWorkflowId())
	}
	if err != nil {
		return outputs.Step{}, err
	}
	if step.PipelineID != l.workflow.PipelineID || step.PPID != l.workflow.PID {
		return outputs.Step{}, fmt.Errorf("%w: step %s is not of workflow %d", outputs.ErrInvalid, step.UUID, l.workflow.ID)
	}
	return outputs.Step{
		Step: step, Workflow: l.workflow, RepoID: l.repo.ID, AnyRepo: l.agent.IsSystemAgent(), AgentID: l.agent.ID, OrgID: l.agent.OrgID,
		Declared: func() ([]outputs.Declaration, error) { return s.peer.storedDeclarations(asked.GetWorkflowId()) },
	}, nil
}

// outputsError is err as an agent understands it, see outputs.proto.
func outputsError(err error) error {
	if err == nil {
		return nil
	}
	if _, isStatus := status.FromError(err); isStatus {
		return err
	}
	code := codes.Internal
	switch {
	case errors.Is(err, context.Canceled):
		code = codes.Canceled
	case transient.Is(err):
		log.Warn().Err(err).Msg("outputs: store unavailable, the agent tries again")
		return status.Error(codes.Unavailable, errStoreUnavailable)
	case errors.Is(err, outputs.ErrGone):
		return proto.OutputsStatus(proto.OutputsBlobGone, err.Error())
	case errors.Is(err, outputs.ErrOver), errors.Is(err, rpc.ErrAttemptOver):
		return proto.OutputsStatus(proto.OutputsOver, err.Error())
	case errors.Is(err, types.ErrOutputSettled):
		return proto.OutputsStatus(proto.OutputsSettled, err.Error())
	case errors.Is(err, outputs.ErrSlow):
		code = codes.DeadlineExceeded
	case errors.Is(err, outputs.ErrBusy):
		code = codes.Unavailable
	case errors.Is(err, blob.ErrTemporary), errors.Is(err, context.DeadlineExceeded):
		log.Warn().Err(err).Msg("outputs: the blob store does not answer, the agent tries again")
		return status.Error(codes.Unavailable, "the blob store does not answer now")
	case errors.Is(err, outputs.ErrRefused):
		code = codes.ResourceExhausted
	case errors.Is(err, outputs.ErrInvalid), errors.Is(err, blob.ErrMismatch), errors.Is(err, blob.ErrInvalid):
		code = codes.InvalidArgument
	case errors.Is(err, ErrAgentIllegalRepo):
		code = codes.PermissionDenied
	}
	if code == codes.Internal {
		log.Error().Err(err).Msg("outputs: cannot do what an agent asked for")
		return status.Error(code, "internal error")
	}
	return status.Error(code, err.Error())
}

// Limits implements proto.StratimOutputsServer.
func (s *OutputsServer) Limits(context.Context, *proto.OutputLimitsRequest) (*proto.OutputLimitsResponse, error) {
	l := s.outputs.Limits()
	return &proto.OutputLimitsResponse{
		Refused:       l.Refused,
		MaxStepBytes:  l.MaxStep,
		MaxFileBytes:  l.MaxFile,
		MaxFiles:      int32(l.MaxFiles), //nolint:gosec // see outputs.MaxFilesLimit
		MaxPathBytes:  outputs.MaxPath,
		MaxPathsBytes: outputs.MaxPaths,
		ReadTimeoutMs: l.ReadTimeout.Milliseconds(),
		MaxPuts:       outputs.PutsOfAgent,
		MaxContents:   outputs.MaxUpload,
	}, nil
}

// Upload implements proto.StratimOutputsServer.
func (s *OutputsServer) Upload(c context.Context, req *proto.OutputUploadRequest) (*proto.OutputUploadResponse, error) {
	step, err := s.of(c, req.GetStep())
	if err != nil {
		return nil, outputsError(err)
	}
	contents := make([]outputs.Content, len(req.GetContents()))
	for i, content := range req.GetContents() {
		contents[i] = outputs.Content{SHA256: hex.EncodeToString(content.GetSha256()), Size: content.GetSize()}
	}
	uploads, err := s.outputs.Upload(c, step, contents)
	if err != nil {
		return nil, outputsError(err)
	}
	resp := &proto.OutputUploadResponse{Uploads: make([]*proto.OutputUpload, len(uploads))}
	for i, u := range uploads {
		resp.Uploads[i] = &proto.OutputUpload{Have: u.Have, BlobId: u.BlobID}
		if u.Link != nil {
			resp.Uploads[i].Link = &proto.OutputLink{
				Method: u.Link.Method, Url: u.Link.URL, Header: u.Link.Header, Expires: u.Link.Expires.Unix(),
			}
		}
	}
	return resp, nil
}

// Publish implements proto.StratimOutputsServer.
func (s *OutputsServer) Publish(c context.Context, req *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
	step, err := s.of(c, req.GetStep())
	if err != nil {
		return nil, outputsError(err)
	}
	results := make([]*model.OutputResult, len(req.GetOutputs()))
	for i, o := range req.GetOutputs() {
		results[i] = &model.OutputResult{
			Name: o.GetName(), State: model.OutputState(o.GetState()), Reason: o.GetReason(),
			Files: make([]model.OutputFile, len(o.GetFiles())),
		}
		for j, f := range o.GetFiles() {
			results[i].Files[j] = model.OutputFile{
				Path: f.GetPath(), SHA256: hex.EncodeToString(f.GetSha256()), Size: f.GetSize(), Mode: int(f.GetMode()),
			}
		}
	}
	missing, err := s.outputs.Publish(c, step, results)
	if err != nil {
		return nil, outputsError(err)
	}
	resp := new(proto.OutputPublishResponse)
	for _, sum := range missing {
		b, err := hex.DecodeString(sum)
		if err != nil {
			return nil, outputsError(err)
		}
		resp.Missing = append(resp.Missing, b)
	}
	return resp, nil
}

// Put implements proto.StratimOutputsServer.
func (s *OutputsServer) Put(stream grpc.ClientStreamingServer[proto.OutputPutRequest, proto.OutputPutResponse]) error {
	ctx, cancel := context.WithCancelCause(stream.Context())
	defer cancel(nil)
	stop := context.AfterFunc(s.stopping, func() { cancel(errServerShutdown) })
	defer stop()

	body := &putReader{ctx: ctx, idle: s.idle, messages: make(chan *proto.OutputPutRequest), failed: make(chan error, 1)}
	// it ends with the call: Recv fails then
	go body.receive(stream)
	err := s.put(ctx, body)
	switch {
	case err == nil:
		return stream.SendAndClose(new(proto.OutputPutResponse))
	case errors.Is(context.Cause(ctx), errServerShutdown):
		return status.Error(codes.Unavailable, errServerShutdown.Error())
	case body.err.Load() != nil:
		return outputsError(*body.err.Load()) // whatever the store made of it
	default:
		return outputsError(err)
	}
}

func (s *OutputsServer) put(ctx context.Context, body *putReader) error {
	first, err := body.next()
	if err != nil {
		return err
	}
	if first.GetStart() == nil {
		return fmt.Errorf("%w: the first message does not tell what is put", outputs.ErrInvalid)
	}
	step, err := s.of(ctx, first.GetStart().GetStep())
	if err != nil {
		return err
	}
	return s.outputs.Put(ctx, step, first.GetStart().GetBlobId(), body)
}

// errPutIdle is a Put whose agent sent nothing for long.
var errPutIdle = status.Error(codes.Unavailable, "nothing came for too long")

// putReader reads the bytes of a Put, giving up once its context is done or
// none came for long, which a Recv does not.
type putReader struct {
	ctx      context.Context //nolint:containedctx // of the call
	idle     time.Duration
	messages chan *proto.OutputPutRequest
	failed   chan error
	rest     []byte
	// err is why it gave up, if not at the end: a store may still read when it
	// answered.
	err atomic.Pointer[error]
}

func (r *putReader) receive(stream interface {
	Recv() (*proto.OutputPutRequest, error)
},
) {
	for {
		m, err := stream.Recv()
		if err != nil {
			r.failed <- err
			return
		}
		select {
		case r.messages <- m:
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *putReader) next() (*proto.OutputPutRequest, error) {
	timer := time.NewTimer(r.idle)
	defer timer.Stop()
	select {
	case m := <-r.messages:
		return m, nil
	case err := <-r.failed:
		r.failed <- err // and so on
		return nil, err
	case <-timer.C:
		return nil, errPutIdle
	case <-r.ctx.Done():
		return nil, r.ctx.Err()
	}
}

func (r *putReader) Read(p []byte) (int, error) {
	for len(r.rest) == 0 {
		m, err := r.next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				r.err.Store(&err)
			}
			return 0, err
		}
		r.rest = m.GetData()
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

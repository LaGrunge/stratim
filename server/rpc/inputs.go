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
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// inputChunk are the bytes of one message of an InputGet.
const inputChunk = 64 << 10

// capabilitiesOf are what the agent of a call tells it is able to.
func capabilitiesOf(c context.Context) []string {
	md, _ := metadata.FromIncomingContext(c)
	return md.Get(rpc.CapabilitiesHeader)
}

// storedConfig is the config the queue keeps of a workflow until it ends; nil
// after.
func (s *RPC) storedConfig(workflowID string) (*rpc.Workflow, error) {
	task, err := s.store.TaskGet(workflowID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil //nolint:nilnil // see above
	}
	if err != nil {
		return nil, err
	}
	w := new(rpc.Workflow)
	if err := json.Unmarshal(task.Data, w); err != nil || w.Config == nil {
		return nil, err
	}
	return w, nil
}

// storedInputs are the inputs of a step in the config of its workflow.
func (s *RPC) storedInputs(workflowID, stepUUID string) ([]*outputs.Input, error) {
	w, err := s.storedConfig(workflowID)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, fmt.Errorf("%w: the config of its workflow is gone", outputs.ErrOver)
	}
	for _, stage := range w.Config.Stages {
		for _, step := range stage.Steps {
			if step.UUID != stepUUID {
				continue
			}
			inputs := make([]*outputs.Input, len(step.Inputs))
			for i, in := range step.Inputs {
				inputs[i] = &outputs.Input{
					Step: in.Step, Output: in.Output, Workflow: in.Workflow, Environ: in.Environ, Path: in.Path, Dir: in.Dir, InWorkspace: in.InWorkspace(), Optional: in.Optional,
				}
			}
			return inputs, nil
		}
	}
	return nil, nil
}

// errGetIdle is an agent that does not read what it asked for, and has others wait.
var errGetIdle = fmt.Errorf("%w: the agent read nothing for too long", outputs.ErrSlow)

// inputName is that of an input in the log of a step of the workflow: with the workflow
// it is of, if it is another one.
func inputName(in *model.StepInput, workflow string) string {
	name := in.FromStep + "/" + in.Name
	if in.FromWorkflow != workflow {
		name += " of workflow " + in.FromWorkflow
	}
	return name
}

// Inputs implements proto.StratimOutputsServer.
func (s *OutputsServer) Inputs(c context.Context, req *proto.InputsRequest) (*proto.InputsResponse, error) {
	step, err := s.of(c, req.GetStep())
	if err != nil {
		return nil, outputsError(err)
	}
	ctx, cancel := context.WithCancelCause(c)
	defer cancel(nil)
	stop := context.AfterFunc(s.stopping, func() { cancel(errServerShutdown) }) //nolint:contextcheck // that of the server
	defer stop()
	inputs, waitsFor, err := s.outputs.Inputs(ctx, step)
	switch {
	case err != nil && errors.Is(context.Cause(ctx), errServerShutdown):
		return nil, status.Error(codes.Unavailable, errServerShutdown.Error())
	case err != nil:
		return nil, outputsError(err)
	}
	resp := &proto.InputsResponse{WaitsFor: waitsFor, MaxGets: outputs.GetsOfAgent}
	for _, in := range inputs {
		resp.Inputs = append(resp.Inputs, &proto.StepInput{
			Input: int32(in.Position), //nolint:gosec // a step has few
			Name:  inputName(in, step.Workflow.Name), State: string(in.State), Reason: in.Reason, Dir: in.Path,
			Files: int32(in.Files), //nolint:gosec // see outputs.MaxFilesLimit
			Size:  in.Size, Digest: in.Digest, Pipeline: in.FromPipeline,
		})
	}
	return resp, nil
}

// InputFiles implements proto.StratimOutputsServer.
func (s *OutputsServer) InputFiles(c context.Context, req *proto.InputFilesRequest) (*proto.InputFilesResponse, error) {
	step, err := s.of(c, req.GetStep())
	if err != nil {
		return nil, outputsError(err)
	}
	files, next, err := s.outputs.InputFiles(c, step, int(req.GetInput()), req.GetAfter())
	if err != nil {
		return nil, outputsError(err)
	}
	resp := &proto.InputFilesResponse{Next: next, Files: make([]*proto.InputFile, len(files))}
	for i, f := range files {
		sum, err := hex.DecodeString(f.SHA256)
		if err != nil {
			return nil, outputsError(err)
		}
		resp.Files[i] = &proto.InputFile{Link: f.Link, File: &proto.OutputFile{
			Path: f.Path, Sha256: sum, Size: f.Size, Mode: int32(f.Mode), //nolint:gosec // the permission bits
		}}
	}
	return resp, nil
}

// InputGet implements proto.StratimOutputsServer.
func (s *OutputsServer) InputGet(req *proto.InputGetRequest, stream grpc.ServerStreamingServer[proto.InputGetResponse]) error {
	ctx, cancel := context.WithCancelCause(stream.Context())
	defer cancel(nil)
	stop := context.AfterFunc(s.stopping, func() { cancel(errServerShutdown) })
	defer stop()
	err := s.inputGet(ctx, req, stream)
	if err != nil && errors.Is(context.Cause(ctx), errServerShutdown) {
		return status.Error(codes.Unavailable, errServerShutdown.Error())
	}
	return outputsError(err)
}

func (s *OutputsServer) inputGet(ctx context.Context, req *proto.InputGetRequest, stream grpc.ServerStreamingServer[proto.InputGetResponse]) error {
	step, err := s.of(ctx, req.GetStep())
	if err != nil {
		return err
	}
	file, done, err := s.outputs.OpenInput(ctx, step, int(req.GetInput()), req.GetPath(), req.GetOffset())
	if err != nil {
		return err
	}
	defer done()
	for {
		// each its own: a message sent may be read after Send
		part := make([]byte, inputChunk)
		n, err := io.ReadFull(file, part)
		if n > 0 {
			if err := s.sendPart(ctx, stream, part[:n]); err != nil {
				return err
			}
		}
		switch {
		case file.Err() != nil:
			return file.Err()
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return nil
		case err != nil:
			return err
		}
	}
}

// sendPart sends a part, unless the agent takes none for too long. The stream ends
// then, and with it what still sends.
func (s *OutputsServer) sendPart(ctx context.Context, stream grpc.ServerStreamingServer[proto.InputGetResponse], part []byte) error {
	sent := make(chan error, 1)
	go func() { sent <- stream.Send(&proto.InputGetResponse{Data: part}) }()
	timer := time.NewTimer(s.idle)
	defer timer.Stop()
	select {
	case err := <-sent:
		return err
	case <-timer.C:
		return errGetIdle
	case <-ctx.Done():
		return ctx.Err()
	}
}

// InputsDone implements proto.StratimOutputsServer.
func (s *OutputsServer) InputsDone(c context.Context, req *proto.InputsDoneRequest) (*proto.InputsDoneResponse, error) {
	step, err := s.of(c, req.GetStep())
	if err != nil {
		return nil, outputsError(err)
	}
	results := make([]*model.InputResult, len(req.GetInputs()))
	for i, in := range req.GetInputs() {
		results[i] = &model.InputResult{
			Position: int(in.GetInput()), State: model.InputState(in.GetState()), Reason: in.GetReason(), TookMS: in.GetTookMs(),
		}
	}
	if err := s.outputs.InputsDone(c, step, results); err != nil {
		return nil, outputsError(err)
	}
	return new(proto.InputsDoneResponse), nil
}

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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
)

// newInputsEnv has the step of the env declare inputs: logs of the step build of
// the workflow pkg, which ran in the same pipeline by the agent mine and keeps
// the content.
func newInputsEnv(t *testing.T, content []byte) (env *outputsEnv, client proto.StratimOutputsClient) {
	t.Helper()
	env = newOutputsEnv(t, true)
	client = proto.NewStratimOutputsClient(env.conn)
	from := &model.Step{PipelineID: env.workflow.PipelineID, UUID: "build", Name: "build", PID: 20, PPID: 9, State: model.StatusRunning}
	pkg := &model.Workflow{PipelineID: env.workflow.PipelineID, PID: 9, Name: "pkg", State: model.StatusRunning, Children: []*model.Step{from}}
	require.NoError(t, env.store.WorkflowsCreate([]*model.Workflow{pkg}))

	// the env is of the workflow pkg first, which keeps what it made
	to, toStep, config := env.workflow, env.step, env.config
	env.workflow, env.step = pkg, from
	env.config = &rpc.Workflow{ID: strconv.FormatInt(pkg.ID, 10)}
	require.NoError(t, json.Unmarshal([]byte(`{"pipeline": [{"steps": [{"uuid": "build", "outputs": [{"name": "logs"}]}]}]}`), &env.config.Config))
	data, err := json.Marshal(env.config)
	require.NoError(t, err)
	env.hold(env.mine, data)
	ctx, sum := env.as(env.mine), sha256.Sum256(content)
	uploads, err := client.Upload(ctx, &proto.OutputUploadRequest{Step: env.asked(), Contents: []*proto.OutputContent{{Sha256: sum[:], Size: int64(len(content))}}})
	require.NoError(t, err)
	require.NoError(t, putAs(ctx, client, env.asked(), uploads.GetUploads()[0].GetBlobId(), content))
	_, err = client.Publish(ctx, &proto.OutputPublishRequest{Step: env.asked(), Outputs: []*proto.OutputResult{{
		Name: "logs", State: "kept", Files: []*proto.OutputFile{{Path: "a/b.log", Sha256: sum[:], Size: int64(len(content)), Mode: 0o755}},
	}}})
	require.NoError(t, err)

	env.workflow, env.step, env.config = to, toStep, config
	require.NoError(t, json.Unmarshal([]byte(`[{"step": "build", "output": "logs", "workflow": "pkg", "dir": "src"}]`), &env.config.Config.Stages[0].Steps[0].Inputs))
	data, err = json.Marshal(env.config)
	require.NoError(t, err)
	env.hold(env.mine, data)
	return env, client
}

func TestInputsOfAnAgent(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789"), 20_000) // more than a message
	env, client := newInputsEnv(t, content)
	ctx := env.as(env.mine)
	for range 2 {
		resp, err := client.Inputs(ctx, &proto.InputsRequest{Step: env.asked()})
		require.NoError(t, err)
		assert.Empty(t, resp.GetWaitsFor())
		assert.Positive(t, resp.GetMaxGets())
		require.Len(t, resp.GetInputs(), 1)
		in := resp.GetInputs()[0]
		assert.Equal(t, []any{int32(0), "build/logs of workflow pkg", "pending", "src", int32(1), int64(len(content))},
			[]any{in.GetInput(), in.GetName(), in.GetState(), in.GetDir(), in.GetFiles(), in.GetSize()})
		assert.Len(t, in.GetDigest(), 64)
	}

	files, err := client.InputFiles(ctx, &proto.InputFilesRequest{Step: env.asked()})
	require.NoError(t, err)
	assert.Zero(t, files.GetNext())
	require.Len(t, files.GetFiles(), 1)
	file, sum := files.GetFiles()[0], sha256.Sum256(content)
	assert.Empty(t, file.GetLink())
	assert.Equal(t, "a/b.log", file.GetFile().GetPath())
	assert.Equal(t, sum[:], file.GetFile().GetSha256())
	assert.EqualValues(t, 0o755, file.GetFile().GetMode())

	get := func(path string, offset int64) ([]byte, error) {
		stream, err := client.InputGet(ctx, &proto.InputGetRequest{Step: env.asked(), Path: path, Offset: offset})
		require.NoError(t, err)
		var got []byte
		for {
			part, err := stream.Recv()
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = nil
				}
				return got, err
			}
			got = append(got, part.GetData()...)
		}
	}
	for _, offset := range []int64{0, 70_001} {
		got, err := get("a/b.log", offset)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(content[offset:], got), "from %d on", offset)
	}
	_, err = get("x", 0)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	for range 2 {
		_, err = client.InputsDone(ctx, &proto.InputsDoneRequest{Step: env.asked(), Inputs: []*proto.InputResult{{State: "delivered", TookMs: 12}}})
		require.NoError(t, err)
	}
	rows, err := env.store.InputsOfStep(env.step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, model.InputDelivered, rows[0].State)
	assert.EqualValues(t, 12, rows[0].TookMS)
	_, err = client.InputsDone(ctx, &proto.InputsDoneRequest{Step: env.asked(), Inputs: []*proto.InputResult{{State: "local"}}})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.InputFiles(ctx, &proto.InputFilesRequest{Step: env.asked(), Input: 3})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestInputsOfWhom(t *testing.T) {
	env, client := newInputsEnv(t, []byte("x"))
	calls := func(agent *model.Agent) map[string]error {
		ctx, errs := env.as(agent), make(map[string]error)
		_, errs["inputs"] = client.Inputs(ctx, &proto.InputsRequest{Step: env.asked()})
		_, errs["files"] = client.InputFiles(ctx, &proto.InputFilesRequest{Step: env.asked()})
		stream, err := client.InputGet(ctx, &proto.InputGetRequest{Step: env.asked(), Path: "a/b.log"})
		require.NoError(t, err)
		_, errs["get"] = stream.Recv()
		_, errs["done"] = client.InputsDone(ctx, &proto.InputsDoneRequest{Step: env.asked()})
		return errs
	}
	for call, err := range calls(env.mine) {
		assert.NoError(t, err, call)
	}
	for call, err := range calls(env.orgs) {
		assert.Equal(t, codes.PermissionDenied, status.Code(err), call)
	}
	env.lose(1)
	for call, err := range calls(env.mine) {
		assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(err), call)
	}
}

// What an agent is able to is kept as it registers, and told the queue as it
// asks for work.
func TestCapabilitiesOfAnAgent(t *testing.T) {
	env := newOutputsEnv(t, true)
	for _, capabilities := range [][]string{{rpc.CapabilityOutputs, rpc.CapabilityInputs}, nil} {
		_, err := proto.NewWoodpeckerClient(env.conn).RegisterAgent(env.as(env.mine, capabilities...), &proto.RegisterAgentRequest{Info: &proto.AgentInfo{}})
		require.NoError(t, err)
		agent, err := env.store.AgentFind(env.mine.ID)
		require.NoError(t, err)
		assert.ElementsMatch(t, capabilities, agent.Capabilities)
		env.next(env.mine, capabilities...)
		assert.ElementsMatch(t, capabilities, env.polled.Capabilities)
	}
}

// An agent that asks for a file and reads nothing of it does not keep others from
// theirs.
func TestInputGetIdle(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	s := &OutputsServer{idle: time.Millisecond}
	assert.ErrorIs(t, s.sendPart(t.Context(), stuckStream{block: block}, []byte("x")), outputs.ErrSlow)
	s.idle = time.Minute
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(nil)
	assert.ErrorIs(t, s.sendPart(ctx, stuckStream{block: block}, []byte("x")), context.Canceled)
}

type stuckStream struct {
	grpc.ServerStreamingServer[proto.InputGetResponse]
	block chan struct{}
}

func (s stuckStream) Send(*proto.InputGetResponse) error { <-s.block; return nil }

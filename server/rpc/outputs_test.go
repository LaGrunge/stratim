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

package rpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// outputsEnv is a server with a workflow handed to the agent mine, whose step
// declares the output logs.
type outputsEnv struct {
	t          *testing.T
	store      store.Store
	conn       *grpc.ClientConn
	stop       func()
	mine, orgs *model.Agent
	workflow   *model.Workflow
	step       *model.Step
	config     *rpc.Workflow
}

func newOutputsEnv(t *testing.T, kept bool, change ...func(*outputs.Options)) *outputsEnv {
	t.Helper()
	env := &outputsEnv{t: t, store: datastore.NewTestStore(t)}
	repo := &model.Repo{Owner: "o", Name: "r", FullName: "o/r", ForgeRemoteID: "1", OrgID: 7}
	require.NoError(t, env.store.CreateRepo(repo))
	env.mine = &model.Agent{Name: "mine", OwnerID: model.IDNotSet, OrgID: model.IDNotSet}
	env.orgs = &model.Agent{Name: "orgs", OwnerID: model.IDNotSet, OrgID: 8}
	require.NoError(t, env.store.AgentCreate(env.mine))
	require.NoError(t, env.store.AgentCreate(env.orgs))
	env.workflow, env.step = env.addWorkflow(repo.ID, "step")
	env.config = &rpc.Workflow{ID: strconv.FormatInt(env.workflow.ID, 10)}
	config := `{"pipeline": [{"steps": [{"uuid": "step", "outputs": [{"name": "logs"}]}, {"uuid": "other"}]}]}`
	require.NoError(t, json.Unmarshal([]byte(config), &env.config.Config))

	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().SetCanceledExpiredHandler(mock.Anything).Maybe()
	sched.EXPECT().SetAttemptEndedHandler(mock.Anything).Maybe()
	sched.EXPECT().Poll(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(env.config, nil).Maybe()

	blobs, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { blobs.Close() })
	conf := ServeConfig{Listener: bufconn.Listen(1 << 20), Store: env.store, Scheduler: sched, Logger: logging.New(), JWTSecret: "secret"}
	if kept {
		opts := outputs.Options{MaxStep: 1 << 30, MaxFile: 1 << 30, MaxFiles: 10, Keep: time.Hour, ReadTimeout: time.Minute}
		for _, change := range change {
			change(&opts)
		}
		conf.Outputs, err = outputs.New(env.store, env.store, blobs, opts)
		require.NoError(t, err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, conf) }()
	env.stop = func() {
		cancel(nil)
		select {
		case err := <-served:
			assert.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("the server does not stop")
		}
		served <- nil
	}
	t.Cleanup(env.stop)
	lis, _ := conf.Listener.(*bufconn.Listener)
	env.conn, err = grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { env.conn.Close() })
	return env
}

func (env *outputsEnv) addWorkflow(repoID int64, uuid string) (*model.Workflow, *model.Step) {
	env.t.Helper()
	p := &model.Pipeline{RepoID: repoID}
	require.NoError(env.t, env.store.CreatePipeline(p))
	step := &model.Step{PipelineID: p.ID, UUID: uuid, PID: 2, PPID: 1, State: model.StatusRunning}
	w := &model.Workflow{PipelineID: p.ID, PID: 1, State: model.StatusRunning, Children: []*model.Step{step}}
	require.NoError(env.t, env.store.WorkflowsCreate([]*model.Workflow{w}))
	return w, step
}

// as is the context of a call of the agent.
func (env *outputsEnv) as(agent *model.Agent, capabilities ...string) context.Context {
	token, err := NewJWTManager("secret").Generate(agent.ID)
	require.NoError(env.t, err)
	ctx := metadata.AppendToOutgoingContext(env.t.Context(), "token", token)
	for _, c := range capabilities {
		ctx = metadata.AppendToOutgoingContext(ctx, rpc.CapabilitiesHeader, c)
	}
	return ctx
}

// hold has the agent hold the workflow, as one that names no attempt, and the
// queue keep the config with it.
func (env *outputsEnv) hold(agent *model.Agent, config []byte) {
	env.t.Helper()
	workflow, err := env.store.WorkflowLoad(env.workflow.ID)
	require.NoError(env.t, err)
	env.config.Attempt = workflow.Attempt
	if workflow.AgentID == agent.ID {
		return
	}
	_ = env.store.TaskDelete(env.config.ID)
	require.NoError(env.t, env.store.TaskInsert(&model.Task{ID: env.config.ID, Data: config, Attempt: workflow.Attempt}))
	won, err := env.store.WorkflowHandOut(workflow.ID, workflow.Attempt, agent.ID, false)
	require.NoError(env.t, err)
	require.True(env.t, won)
}

// lose ends the attempt, whose agent is gone.
func (env *outputsEnv) lose(attempt int) {
	env.t.Helper()
	_, err := env.store.WorkflowAttemptEnd(env.workflow.ID, attempt, model.AttemptAgentLost)
	require.NoError(env.t, err)
}

// next hands the workflow to the agent.
func (env *outputsEnv) next(agent *model.Agent, capabilities ...string) {
	env.t.Helper()
	env.hold(agent, []byte("{}"))
	resp, err := proto.NewWoodpeckerClient(env.conn).Next(env.as(agent, capabilities...), &proto.NextRequest{Filter: &proto.Filter{}})
	require.NoError(env.t, err)
	require.NotNil(env.t, resp.GetWorkflow())
}

func (env *outputsEnv) asked() *proto.OutputStep {
	return &proto.OutputStep{WorkflowId: env.config.ID, StepUuid: env.step.UUID}
}

func (env *outputsEnv) output() *model.StepOutput {
	env.t.Helper()
	rows, err := env.store.OutputsOfStep(env.step.ID)
	require.NoError(env.t, err)
	require.Len(env.t, rows, 1)
	return rows[0]
}

func TestOutputsOfAnAgent(t *testing.T) {
	env := newOutputsEnv(t, true)
	env.next(env.mine, "other", rpc.CapabilityOutputs)
	assert.Equal(t, model.OutputPending, env.output().State)
	client, ctx := proto.NewStratimOutputsClient(env.conn), env.as(env.mine)

	limits, err := client.Limits(ctx, &proto.OutputLimitsRequest{})
	require.NoError(t, err)
	assert.Empty(t, limits.GetRefused())
	assert.EqualValues(t, 1<<30, limits.GetMaxFileBytes())
	assert.EqualValues(t, 60000, limits.GetReadTimeoutMs())
	assert.EqualValues(t, 3, limits.GetMaxPuts())
	assert.EqualValues(t, 100, limits.GetMaxContents())

	content := bytes.Repeat([]byte("0123456789"), 300_000) // more than a message
	sum := sha256.Sum256(content)
	upload := func() *proto.OutputUpload {
		resp, err := client.Upload(ctx, &proto.OutputUploadRequest{
			Step: env.asked(), Contents: []*proto.OutputContent{{Sha256: sum[:], Size: int64(len(content))}},
		})
		require.NoError(t, err)
		require.Len(t, resp.GetUploads(), 1)
		return resp.GetUploads()[0]
	}
	publish := func() (*proto.OutputPublishResponse, error) {
		return client.Publish(ctx, &proto.OutputPublishRequest{Step: env.asked(), Outputs: []*proto.OutputResult{{
			Name: "logs", State: "kept", Files: []*proto.OutputFile{{Path: "a/b.log", Sha256: sum[:], Size: int64(len(content)), Mode: 0o600}},
		}}})
	}
	u := upload()
	assert.False(t, u.GetHave())
	assert.Nil(t, u.GetLink())
	resp, err := publish()
	require.NoError(t, err)
	assert.Equal(t, [][]byte{sum[:]}, resp.GetMissing())

	put, err := client.Put(ctx)
	require.NoError(t, err)
	require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{Start: &proto.OutputPutRequest_Start{Step: env.asked(), BlobId: u.GetBlobId()}}}))
	for rest := content; len(rest) > 0; {
		n := min(len(rest), 1<<20)
		require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: rest[:n]}}))
		rest = rest[n:]
	}
	_, err = put.CloseAndRecv()
	require.NoError(t, err)
	assert.True(t, upload().GetHave())
	resp, err = publish()
	require.NoError(t, err)
	assert.Empty(t, resp.GetMissing())
	assert.Equal(t, model.OutputKept, env.output().State)
	assert.EqualValues(t, len(content), env.output().Size)

	_, err = client.Publish(ctx, &proto.OutputPublishRequest{Step: env.asked(), Outputs: []*proto.OutputResult{{Name: "logs", State: "empty"}}})
	assert.Equal(t, codes.AlreadyExists, status.Code(err), "told otherwise")
	assert.Equal(t, proto.OutputsSettled, proto.OutputsReasonOf(err))
	_, err = client.Upload(ctx, &proto.OutputUploadRequest{Step: env.asked()})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "all are told of")
	assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(err))
}

// TestOutputsOfAnOldAgent: the log of a step tells once that the agent keeps
// none, after what the step wrote.
func TestOutputsOfAnOldAgent(t *testing.T) {
	logStore := server.Config.Services.LogStore
	t.Cleanup(func() { server.Config.Services.LogStore = logStore })
	for name, tt := range map[string]struct {
		kept         bool
		capabilities []string
		want         []string
	}{
		"old":              {true, nil, []string{"outputs: logs: not kept: " + model.OutputAgentTooOld}},
		"new":              {true, []string{rpc.CapabilityOutputs}, nil},
		"none kept at all": {false, nil, nil},
	} {
		env := newOutputsEnv(t, tt.kept)
		server.Config.Services.LogStore = env.store
		require.NoError(t, env.store.LogAppend(t.Context(), env.step, []*model.LogEntry{{StepID: env.step.ID, Line: 4, Data: []byte("built")}}))
		env.next(env.mine, tt.capabilities...)
		s := &RPC{store: env.store, logger: logging.New()}
		if tt.kept {
			s.outputs = new(outputs.Service)
		}
		md := metadata.MD{}
		md.Append(rpc.CapabilitiesHeader, tt.capabilities...)
		step, err := env.store.StepByUUID(env.step.UUID)
		require.NoError(t, err)
		s.logOutputsNotKept(metadata.NewIncomingContext(t.Context(), md), step)

		lines, err := env.store.LogFind(t.Context(), step)
		require.NoError(t, err)
		var got []string
		for _, line := range lines[1:] {
			got = append(got, string(line.Data))
		}
		assert.Equal(t, tt.want, got, name)
		assert.Equal(t, 4+len(tt.want), lines[len(lines)-1].Line, name)
	}
}

func TestOutputsOfWhom(t *testing.T) {
	env := newOutputsEnv(t, true)
	env.next(env.mine, rpc.CapabilityOutputs)
	client := proto.NewStratimOutputsClient(env.conn)
	_, foreign := env.addWorkflow(1, "foreign")
	for name, c := range map[string]struct {
		agent *model.Agent
		step  *proto.OutputStep
		code  codes.Code
	}{
		"its own":              {env.mine, env.asked(), codes.OK},
		"another agent's":      {env.orgs, env.asked(), codes.PermissionDenied},
		"of another workflow":  {env.mine, &proto.OutputStep{WorkflowId: env.config.ID, StepUuid: foreign.UUID}, codes.InvalidArgument},
		"no step":              {env.mine, &proto.OutputStep{WorkflowId: env.config.ID, StepUuid: "x"}, codes.FailedPrecondition},
		"no workflow":          {env.mine, &proto.OutputStep{WorkflowId: "999", StepUuid: env.step.UUID}, codes.FailedPrecondition},
		"not a workflow":       {env.mine, &proto.OutputStep{WorkflowId: "x", StepUuid: env.step.UUID}, codes.InvalidArgument},
		"of the first attempt": {env.mine, &proto.OutputStep{WorkflowId: env.config.ID, StepUuid: env.step.UUID, Attempt: 1}, codes.OK},
		"of another attempt":   {env.mine, &proto.OutputStep{WorkflowId: env.config.ID, StepUuid: env.step.UUID, Attempt: 2}, codes.FailedPrecondition},
	} {
		_, err := client.Upload(env.as(c.agent), &proto.OutputUploadRequest{Step: c.step})
		assert.Equal(t, c.code, status.Code(err), "upload %s: %v", name, err)
		_, err = client.Publish(env.as(c.agent), &proto.OutputPublishRequest{Step: c.step})
		assert.Equal(t, c.code, status.Code(err), "publish %s: %v", name, err)
	}
	_, err := client.Limits(t.Context(), &proto.OutputLimitsRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
}

// What an agent does next is told by more than the message.
func TestOutputsReasons(t *testing.T) {
	for reason, c := range map[proto.OutputsReason]struct {
		err  error
		code codes.Code
	}{
		proto.OutputsBlobGone: {outputs.ErrGone, codes.NotFound},
		proto.OutputsOver:     {outputs.ErrOver, codes.FailedPrecondition},
		proto.OutputsSettled:  {types.ErrOutputSettled, codes.AlreadyExists},
	} {
		err := outputsError(fmt.Errorf("why: %w", c.err))
		assert.Equal(t, c.code, status.Code(err))
		assert.Equal(t, reason, proto.OutputsReasonOf(err))
		assert.Contains(t, err.Error(), "why")
	}
	for err, code := range map[error]codes.Code{
		outputs.ErrBusy: codes.Unavailable, blob.ErrTemporary: codes.Unavailable, outputs.ErrSlow: codes.DeadlineExceeded,
		outputs.ErrRefused: codes.ResourceExhausted, outputs.ErrInvalid: codes.InvalidArgument, blob.ErrMismatch: codes.InvalidArgument,
	} {
		answer := outputsError(err)
		assert.Equal(t, code, status.Code(answer), "%v", err)
		assert.Empty(t, proto.OutputsReasonOf(answer))
	}
	assert.Empty(t, proto.OutputsReasonOf(outputs.ErrGone))
	assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(outputsError(fmt.Errorf("%w: %w", rpc.ErrAttemptOver, ErrAgentIllegalWorkflowAgentID))), "another agent has it")
	for _, err := range []error{errors.New("open /srv/blobs"), fmt.Errorf("%w: /srv/blobs", blob.ErrTemporary)} {
		assert.NotContains(t, outputsError(err).Error(), "/srv")
	}

	env := newOutputsEnv(t, true)
	env.next(env.mine, rpc.CapabilityOutputs)
	put, err := proto.NewStratimOutputsClient(env.conn).Put(env.as(env.mine))
	require.NoError(t, err)
	require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{Start: &proto.OutputPutRequest_Start{Step: env.asked(), BlobId: 999}}}))
	_, err = put.CloseAndRecv()
	assert.Equal(t, proto.OutputsBlobGone, proto.OutputsReasonOf(err), "one that was forgotten: %v", err)
}

// The outputs were not kept as the workflow was handed out: the config that the
// queue keeps of it has them.
func TestOutputsDeclaredByTheTask(t *testing.T) {
	env := newOutputsEnv(t, true)
	client, ctx := proto.NewStratimOutputsClient(env.conn), env.as(env.mine)
	env.hold(env.mine, []byte("{}"))
	_, err := client.Upload(ctx, &proto.OutputUploadRequest{Step: env.asked()})
	require.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(err), "%v", err)
	data, err := json.Marshal(env.config)
	require.NoError(t, err)
	require.NoError(t, env.store.TaskDelete(env.config.ID))
	require.NoError(t, env.store.TaskInsert(&model.Task{ID: env.config.ID, Data: data}))
	_, err = client.Upload(ctx, &proto.OutputUploadRequest{Step: env.asked()})
	require.NoError(t, err)
	assert.Equal(t, model.OutputPending, env.output().State)
}

// Handed to another agent, the outputs are what that one is able to.
func TestOutputsOfTheNextAgent(t *testing.T) {
	env := newOutputsEnv(t, true)
	for _, able := range []bool{false, true, false} {
		if able {
			env.next(env.mine, rpc.CapabilityOutputs)
			assert.Equal(t, model.OutputPending, env.output().State)
			assert.Empty(t, env.output().Reason)
			continue
		}
		env.next(env.mine)
		assert.Equal(t, model.OutputFailed, env.output().State)
	}
}

// changing is a store in which the step a call is about changes hands right after
// its workflow is read.
type changing struct {
	store.Store
	loaded func()
}

func (c changing) WorkflowLoad(id int64) (*model.Workflow, error) {
	w, err := c.Store.WorkflowLoad(id)
	c.loaded()
	return w, err
}

// The step is read before the lease is looked at: not one that changed after.
func TestOutputsReadTheStepFirst(t *testing.T) {
	env := newOutputsEnv(t, true)
	env.hold(env.mine, []byte("{}"))
	s := &OutputsServer{peer: &RPC{store: changing{env.store, func() {
		env.step.State = model.StatusFailure
		require.NoError(t, env.store.StepUpdate(env.step))
	}}}}
	step, err := s.of(context.WithValue(t.Context(), agentIDKey, env.mine.ID), env.asked())
	require.NoError(t, err)
	assert.Equal(t, model.StatusRunning, step.State)
}

func TestOutputsOfAnAgentWithoutThem(t *testing.T) {
	env := newOutputsEnv(t, true)
	env.next(env.mine)
	assert.Equal(t, model.OutputFailed, env.output().State)
	assert.Contains(t, env.output().Reason, "version")
}

// An agent lost after it wrote all a step may leave takes nothing from the next
// one, and tells of nothing any more, whether it names its attempt or not.
func TestOutputsOfTheNextAttempt(t *testing.T) {
	const size = 1000
	env := newOutputsEnv(t, true, func(o *outputs.Options) { o.MaxStep = size })
	second := &model.Agent{Name: "second", OwnerID: model.IDNotSet, OrgID: model.IDNotSet}
	require.NoError(t, env.store.AgentCreate(second))
	client := proto.NewStratimOutputsClient(env.conn)
	asked := func(attempt int32) *proto.OutputStep {
		step := env.asked()
		step.Attempt = attempt
		return step
	}
	send := func(agent *model.Agent, attempt int32, content []byte) error {
		sum := sha256.Sum256(content)
		uploads, err := client.Upload(env.as(agent), &proto.OutputUploadRequest{
			Step: asked(attempt), Contents: []*proto.OutputContent{{Sha256: sum[:], Size: int64(len(content))}},
		})
		if err != nil {
			return err
		}
		return putAs(env.as(agent), client, asked(attempt), uploads.GetUploads()[0].GetBlobId(), content)
	}
	publish := func(agent *model.Agent, attempt int32, content []byte) error {
		sum := sha256.Sum256(content)
		_, err := client.Publish(env.as(agent), &proto.OutputPublishRequest{Step: asked(attempt), Outputs: []*proto.OutputResult{{
			Name: "logs", State: "kept", Files: []*proto.OutputFile{{Path: "a", Sha256: sum[:], Size: int64(len(content))}},
		}}})
		return err
	}
	first, next := bytes.Repeat([]byte("1"), size), bytes.Repeat([]byte("2"), size)

	env.next(env.mine, rpc.CapabilityOutputs)
	require.NoError(t, send(env.mine, 1, first))
	env.lose(1)
	refused := func() {
		t.Helper()
		for _, attempt := range []int32{0, 1} {
			assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(send(env.mine, attempt, first)), "attempt %d", attempt)
			assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(publish(env.mine, attempt, first)), "attempt %d", attempt)
			err := putAs(env.as(env.mine), client, asked(attempt), 1, first)
			assert.Equal(t, proto.OutputsOver, proto.OutputsReasonOf(err), "attempt %d", attempt)
		}
	}
	refused()
	env.next(second, rpc.CapabilityOutputs)
	refused()
	require.NoError(t, send(second, 2, next))
	require.NoError(t, publish(second, 0, next))
	refused()

	rows, err := env.store.OutputsOfStep(env.step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, model.OutputFailed, rows[0].State)
	assert.Equal(t, model.OutputAttemptOver, rows[0].Reason)
	assert.Equal(t, 2, rows[1].Attempt)
	assert.Equal(t, model.OutputKept, rows[1].State)
}

// putAs writes a content through the server.
func putAs(ctx context.Context, client proto.StratimOutputsClient, step *proto.OutputStep, blobID int64, content []byte) error {
	put, err := client.Put(ctx)
	if err != nil {
		return err
	}
	// what Send fails with is told by the answer
	if put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{Start: &proto.OutputPutRequest_Start{Step: step, BlobId: blobID}}}) == nil {
		_ = put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: content}})
	}
	_, err = put.CloseAndRecv()
	return err
}

func TestServerWithoutOutputs(t *testing.T) {
	env := newOutputsEnv(t, false)
	env.next(env.mine, rpc.CapabilityOutputs)
	_, err := proto.NewStratimOutputsClient(env.conn).Limits(env.as(env.mine), &proto.OutputLimitsRequest{})
	assert.Equal(t, codes.Unimplemented, status.Code(err))
}

func TestPutEndsWithTheServer(t *testing.T) {
	env := newOutputsEnv(t, true)
	env.next(env.mine, rpc.CapabilityOutputs)
	client, ctx := proto.NewStratimOutputsClient(env.conn), env.as(env.mine)
	sum := sha256.Sum256([]byte("ab"))
	uploads, err := client.Upload(ctx, &proto.OutputUploadRequest{Step: env.asked(), Contents: []*proto.OutputContent{{Sha256: sum[:], Size: 2}}})
	require.NoError(t, err)

	put, err := client.Put(ctx)
	require.NoError(t, err)
	require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: []byte("a")}}))
	_, err = put.CloseAndRecv()
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "nothing told what is put")

	put, err = client.Put(ctx)
	require.NoError(t, err)
	require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{Start: &proto.OutputPutRequest_Start{Step: env.asked(), BlobId: uploads.GetUploads()[0].GetBlobId()}}}))
	require.NoError(t, put.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: []byte("a")}}))
	env.stop()
	var end error
	for end == nil {
		end = put.RecvMsg(new(proto.OutputPutResponse))
	}
	assert.Equal(t, codes.Unavailable, status.Code(end), "%v", end)
}

// silent is a stream nothing comes from until it is done.
type silent struct {
	ctx  context.Context //nolint:containedctx // as a stream has it
	sent atomic.Bool
}

func (s *silent) Recv() (*proto.OutputPutRequest, error) {
	if !s.sent.Swap(true) {
		return &proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: []byte("a")}}, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}

func TestPutOfASilentAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		r := &putReader{ctx: ctx, idle: time.Minute, messages: make(chan *proto.OutputPutRequest), failed: make(chan error, 1)}
		go r.receive(&silent{ctx: ctx})
		b, err := io.ReadAll(r)
		assert.Equal(t, "a", string(b))
		require.ErrorIs(t, err, errPutIdle)
		require.ErrorIs(t, *r.err.Load(), errPutIdle)
		assert.Equal(t, codes.Unavailable, status.Code(outputsError(err)), "it is tried again")
	})
}

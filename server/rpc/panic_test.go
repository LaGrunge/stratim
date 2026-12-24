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
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// A call whose handler panics is answered with an error that tells nothing of
// the panic, and the server serves on: calls and streams, also before the agent
// is known.
func TestPanicOfAHandler(t *testing.T) {
	const jwtSecret = "panic-test-secret"
	store := store_mocks.NewMockStore(t)
	boom := func(mock.Arguments) { panic("boom") } //nolint:forbidigo
	store.On("WorkflowLoad", mock.Anything).Run(boom).Return(nil, nil)
	store.On("StepByUUID", mock.Anything).Run(boom).Return(nil, nil)
	store.On("AgentFindByToken", mock.Anything).Run(boom).Return(nil, nil).Maybe()
	sched := mocks.NewMockScheduler(t)
	sched.On("SetCanceledExpiredHandler", mock.Anything).Maybe()
	sched.On("SetAttemptEndedHandler", mock.Anything).Maybe()

	lis := bufconn.Listen(1024 * 1024)
	ctx, stop := context.WithCancelCause(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, ServeConfig{Listener: lis, Store: store, Scheduler: sched, JWTSecret: jwtSecret, Outputs: new(outputs.Service)})
	}()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer conn.Close()
	token, err := NewJWTManager(jwtSecret).Generate(1)
	require.NoError(t, err)
	agent := metadata.AppendToOutgoingContext(t.Context(), "token", token, proto.VersionHeader, strconv.Itoa(int(proto.Version)))
	client, files := proto.NewWoodpeckerClient(conn), proto.NewStratimOutputsClient(conn)

	for name, call := range map[string]func() error{
		"Done": func() error {
			_, err := client.Done(agent, &proto.DoneRequest{Id: "1", Attempt: 1, State: new(proto.WorkflowState)})
			return err
		},
		"Wait": func() error {
			_, err := client.Wait(agent, &proto.WaitRequest{Id: "1", Attempt: 1})
			return err
		},
		"Update": func() error {
			_, err := client.Update(agent, &proto.UpdateRequest{Id: "1", Attempt: 1, State: new(proto.StepState)})
			return err
		},
		"Auth": func() error {
			_, err := proto.NewWoodpeckerAuthClient(conn).Auth(metadata.AppendToOutgoingContext(t.Context(), proto.VersionHeader, strconv.Itoa(int(proto.Version))), &proto.AuthRequest{AgentToken: "token", AgentId: -1})
			return err
		},
		"Put": func() error {
			stream, err := files.Put(agent)
			if err != nil {
				return err
			}
			// the server may have answered already: what it says comes below
			_ = stream.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{Start: &proto.OutputPutRequest_Start{Step: new(proto.OutputStep)}}})
			_, err = stream.CloseAndRecv()
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := testutil.ToFloat64(panics.WithLabelValues(name))
			for range 2 {
				err := call()
				assert.Equal(t, codes.Internal, status.Code(err), "%v", err)
				assert.NotContains(t, err.Error(), "boom")
			}
			assert.InDelta(t, 2, testutil.ToFloat64(panics.WithLabelValues(name))-before, 0)
		})
	}
	_, err = client.Version(agent, new(proto.Empty))
	require.NoError(t, err)

	stop(nil)
	select {
	case err := <-served:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server does not stop")
	}
}

// The log tells what the panic was, also one of the runtime.
func TestPanicIsLogged(t *testing.T) {
	var logged bytes.Buffer
	func() {
		defer func() { _ = answerBroken(zerolog.New(&logged), "/a/Logged", recover()) }()
		var none []int
		_ = none[logged.Len()]
	}()
	assert.Contains(t, logged.String(), "index out of range [0] with length 0")
	assert.Contains(t, logged.String(), `"method":"Logged"`)
	assert.Contains(t, logged.String(), "TestPanicIsLogged", "its stack")
}

// A panic of what stands before the handlers does not end the server either.
func TestPanicOfTheAuthorizer(t *testing.T) {
	lis := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer(interceptors(t.Context(), NewAuthorizer(nil))...)
	proto.RegisterWoodpeckerServer(server, proto.UnimplementedWoodpeckerServer{})
	proto.RegisterStratimOutputsServer(server, proto.UnimplementedStratimOutputsServer{})
	go func() { _ = server.Serve(lis) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer conn.Close()
	token, err := NewJWTManager("secret").Generate(1)
	require.NoError(t, err)
	agent := metadata.AppendToOutgoingContext(t.Context(), "token", token, proto.VersionHeader, strconv.Itoa(int(proto.Version)))

	_, err = proto.NewWoodpeckerClient(conn).Done(agent, new(proto.DoneRequest))
	assert.Equal(t, codes.Internal, status.Code(err), "%v", err)
	stream, err := proto.NewStratimOutputsClient(conn).Put(agent)
	require.NoError(t, err)
	_, err = stream.CloseAndRecv()
	assert.Equal(t, codes.Internal, status.Code(err), "%v", err)
}

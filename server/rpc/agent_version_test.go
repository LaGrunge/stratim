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
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// allMethods are those of every service agents call, by their full names.
func allMethods() map[string]protoreflect.MethodDescriptor {
	methods := make(map[string]protoreflect.MethodDescriptor)
	protoregistry.GlobalFiles.RangeFilesByPackage("proto", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				methods["/"+string(service.FullName())+"/"+string(method.Name())] = method
			}
		}
		return true
	})
	return methods
}

// callOf calls the method with an empty message and gives how it failed.
func callOf(ctx context.Context, conn *grpc.ClientConn, name string, method protoreflect.MethodDescriptor) error {
	if !method.IsStreamingClient() && !method.IsStreamingServer() {
		return conn.Invoke(ctx, name, new(proto.Empty), new(proto.Empty))
	}
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{
		ServerStreams: method.IsStreamingServer(), ClientStreams: method.IsStreamingClient(),
	}, name)
	if err != nil {
		return err
	}
	if err := stream.CloseSend(); err != nil {
		return err
	}
	if err := stream.RecvMsg(new(proto.Empty)); err != io.EOF { //nolint:errorlint // as it is
		return err
	}
	return nil
}

// Whatever an agent calls, it is refused unless it tells the version of the server; a
// method added later too.
func TestEveryCallNeedsTheVersion(t *testing.T) {
	sched := mocks.NewMockScheduler(t)
	sched.On("SetCanceledExpiredHandler", mock.Anything).Maybe()
	sched.On("SetAttemptEndedHandler", mock.Anything).Maybe()
	lis := bufconn.Listen(1 << 20)
	ctx, stop := context.WithCancelCause(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, ServeConfig{
			Listener: lis, JWTSecret: "secret", AgentToken: "token", KeepaliveMinTime: time.Minute,
			Store: store_mocks.NewMockStore(t), Scheduler: sched, Outputs: new(outputs.Service),
		})
	}()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() {
		conn.Close()
		stop(nil)
		assert.NoError(t, <-served)
	}()
	token, err := NewJWTManager("secret").Generate(1)
	require.NoError(t, err)

	methods := allMethods()
	require.Contains(t, methods, proto.Woodpecker_Next_FullMethodName)
	require.Contains(t, methods, proto.WoodpeckerAuth_Auth_FullMethodName)
	require.Contains(t, methods, proto.StratimOutputs_Put_FullMethodName)
	for name, method := range methods {
		for told, version := range map[string][]string{
			"none":    nil,
			"older":   {proto.VersionHeader, strconv.Itoa(int(proto.Version) - 1)},
			"newer":   {proto.VersionHeader, strconv.Itoa(int(proto.Version) + 1)},
			"no such": {proto.VersionHeader, "next"},
		} {
			t.Run(name+" "+told, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				err := callOf(metadata.AppendToOutgoingContext(ctx, append(version, "token", token)...), conn, name, method)
				assert.True(t, proto.IsAgentVersion(err), "%v", err)
			})
		}
	}
}

// What a refused agent tells is noted in part only.
func TestRefusedAgentTellsMuch(t *testing.T) {
	a := NewAuthorizer(NewJWTManager("secret"))
	long := strings.Repeat("9", 5000)
	err := a.checkVersion(t.Context(), metadata.Pairs(proto.VersionHeader, long, rpc.HostnameHeader, long), 0)
	assert.True(t, proto.IsAgentVersion(err))
	assert.Less(t, len(err.Error()), 300)
	for agent := range a.refused.told {
		assert.Len(t, agent.host, maxHostname)
	}
	assert.Len(t, a.refused.told, 1)
}

// The log tells of an agent refused once an hour, however often it calls.
func TestRefusalsAreToldOnce(t *testing.T) {
	now := time.Now()
	var r refusals
	agent := refusedAgent{id: 7, address: "10.0.0.1"}
	assert.True(t, r.toTell(agent, now))
	assert.False(t, r.toTell(agent, now.Add(59*time.Minute)))
	assert.True(t, r.toTell(refusedAgent{id: 8, address: "10.0.0.1"}, now))
	assert.True(t, r.toTell(refusedAgent{address: "10.0.0.1", host: "a"}, now))
	assert.True(t, r.toTell(refusedAgent{address: "10.0.0.1", host: "b"}, now), "of one address")
	assert.True(t, r.toTell(agent, now.Add(time.Hour)))
	for i := range int64(3 * maxRefused) {
		r.toTell(refusedAgent{id: i}, now)
	}
	assert.LessOrEqual(t, len(r.told), maxRefused)
}

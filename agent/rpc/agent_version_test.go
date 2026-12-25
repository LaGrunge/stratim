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
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// authServer lets every agent in; refuse has it refuse them for their version.
type authServer struct {
	proto.UnimplementedWoodpeckerAuthServer
	mu     sync.Mutex
	refuse bool
	auths  int
}

func (s *authServer) Auth(context.Context, *proto.AuthRequest) (*proto.AuthResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auths++
	if s.refuse {
		return nil, proto.AgentVersionStatus("1")
	}
	return &proto.AuthResponse{AgentId: 7, AccessToken: "token"}, nil
}

// serve serves auth, and nothing else, and gives where; seen gets what every call told.
func serve(t *testing.T, auth *authServer, seen func(method string, md metadata.MD)) string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	note := func(ctx context.Context, method string) {
		md, _ := metadata.FromIncomingContext(ctx)
		seen(method, md)
	}
	srv := grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			note(ctx, info.FullMethod)
			return handler(ctx, req)
		}),
		grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
			method, _ := grpc.MethodFromServerStream(stream)
			note(stream.Context(), method)
			return stream.SendMsg(new(proto.Empty))
		}),
	)
	proto.RegisterWoodpeckerAuthServer(srv, auth)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String()
}

// Every call of the agent, whatever its context, tells its version and its machine.
func TestEveryCallTellsTheVersion(t *testing.T) {
	var mu sync.Mutex
	told := make(map[string]metadata.MD)
	addr := serve(t, new(authServer), func(method string, md metadata.MD) {
		mu.Lock()
		defer mu.Unlock()
		told[method] = md
	})
	conn, err := Dial(t.Context(), DialConfig{ServerAddr: addr, Hostname: "machine", AuthRefreshEvery: time.Hour})
	require.NoError(t, err)
	defer conn.Close()

	var all []string
	protoregistry.GlobalFiles.RangeFilesByPackage("proto", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				name := "/" + string(service.FullName()) + "/" + string(method.Name())
				all = append(all, name)
				if name == proto.WoodpeckerAuth_Auth_FullMethodName {
					continue // Dial did it
				}
				if !method.IsStreamingClient() && !method.IsStreamingServer() {
					assert.NoError(t, conn.MainConn.Invoke(t.Context(), name, new(proto.Empty), new(proto.Empty)), name)
					continue
				}
				stream, err := conn.MainConn.NewStream(t.Context(), &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, name)
				if assert.NoError(t, err, name) {
					assert.NoError(t, stream.CloseSend(), name)
					assert.NoError(t, stream.RecvMsg(new(proto.Empty)), name)
				}
			}
		}
		return true
	})
	require.Contains(t, all, proto.Woodpecker_Log_FullMethodName)
	require.Contains(t, all, proto.StratimOutputs_Put_FullMethodName)
	mu.Lock()
	defer mu.Unlock()
	for _, method := range all {
		assert.Equal(t, []string{strconv.Itoa(int(proto.Version))}, told[method].Get(proto.VersionHeader), method)
		assert.Equal(t, []string{"machine"}, told[method].Get(rpc.HostnameHeader), method)
	}
}

// An agent refused as it renews its token is told so, and does not try again.
func TestRefusedAsTheTokenIsRenewed(t *testing.T) {
	auth := new(authServer)
	addr := serve(t, auth, func(string, metadata.MD) {})
	conn, err := Dial(t.Context(), DialConfig{ServerAddr: addr, AuthRefreshEvery: 50 * time.Millisecond})
	require.NoError(t, err)
	defer conn.Close()
	assert.NoError(t, conn.Refusal())

	auth.mu.Lock()
	auth.refuse, auth.auths = true, 0
	auth.mu.Unlock()
	select {
	case <-conn.Refused():
	case <-time.After(10 * time.Second):
		t.Fatal("it was not told")
	}
	assert.True(t, proto.IsAgentVersion(conn.Refusal()))
	time.Sleep(1200 * time.Millisecond) // it would try again after a second
	auth.mu.Lock()
	defer auth.mu.Unlock()
	assert.Equal(t, 1, auth.auths)
}

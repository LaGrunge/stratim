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

package core

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
	"google.golang.org/grpc"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// upgradedServer gives an agent one workflow, and is of another release once it runs.
type upgradedServer struct {
	proto.UnimplementedWoodpeckerServer
	proto.UnimplementedWoodpeckerAuthServer
	payload []byte

	mu       sync.Mutex
	given    bool
	upgraded chan struct{}
	refused  map[string]int
}

func (s *upgradedServer) intercept(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	refuse := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refused[info.FullMethod]++
		return proto.AgentVersionStatus("1")
	}
	select {
	case <-s.upgraded:
		return nil, refuse()
	default:
	}
	return handler(ctx, req)
}

func (s *upgradedServer) Auth(context.Context, *proto.AuthRequest) (*proto.AuthResponse, error) {
	return &proto.AuthResponse{AgentId: 7, AccessToken: "token"}, nil
}

func (s *upgradedServer) Version(context.Context, *proto.Empty) (*proto.VersionResponse, error) {
	return &proto.VersionResponse{GrpcVersion: proto.Version}, nil
}

func (s *upgradedServer) RegisterAgent(context.Context, *proto.RegisterAgentRequest) (*proto.RegisterAgentResponse, error) {
	return &proto.RegisterAgentResponse{AgentId: 7}, nil
}

func (s *upgradedServer) ReportHealth(context.Context, *proto.ReportHealthRequest) (*proto.Empty, error) {
	return new(proto.Empty), nil
}

func (s *upgradedServer) Init(context.Context, *proto.InitRequest) (*proto.Empty, error) {
	return new(proto.Empty), nil
}

func (s *upgradedServer) Log(context.Context, *proto.LogRequest) (*proto.Empty, error) {
	return new(proto.Empty), nil
}

func (s *upgradedServer) Wait(ctx context.Context, _ *proto.WaitRequest) (*proto.WaitResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// Update is told that the step runs.
func (s *upgradedServer) Update(context.Context, *proto.UpdateRequest) (*proto.Empty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.upgraded:
	default:
		close(s.upgraded)
	}
	return new(proto.Empty), nil
}

func (s *upgradedServer) Next(ctx context.Context, _ *proto.NextRequest) (*proto.NextResponse, error) {
	s.mu.Lock()
	first := !s.given
	s.given = true
	s.mu.Unlock()
	if first {
		return &proto.NextResponse{Workflow: &proto.Workflow{Id: "1", Timeout: 60, Attempt: 1, Payload: s.payload}}, nil
	}
	select {
	case <-ctx.Done():
	case <-s.upgraded:
	}
	return new(proto.NextResponse), nil
}

// An agent refused while it works and polls ends: with what the server said, and without
// calling it again and again.
func TestAgentEndsOnceRefused(t *testing.T) {
	payload, err := json.Marshal(&backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{{
		Name: "long", UUID: "long", Type: backend_types.StepTypeCommands, Image: "dummy", Commands: []string{"echo"},
		Environment: map[string]string{dummy.EnvKeyStepSleep: "10m"}, OnSuccess: true,
	}}}}})
	require.NoError(t, err)
	server := &upgradedServer{payload: payload, upgraded: make(chan struct{}), refused: make(map[string]int)}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.UnaryInterceptor(server.intercept))
	proto.RegisterWoodpeckerServer(srv, server)
	proto.RegisterWoodpeckerAuthServer(srv, server)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	backends := []backend_types.Backend{dummy.New()}
	app := GenApp(backends)
	app.Action = func(ctx context.Context, c *cli.Command) error { return run(ctx, c, backends) }
	config := filepath.Join(t.TempDir(), "agent.conf")
	ended := make(chan error, 1)
	go func() {
		ended <- app.Run(t.Context(), []string{
			"agent", "--server", lis.Addr().String(), "--backend-engine", "dummy", "--healthcheck=false",
			"--max-workflows", "2", "--agent-config", config,
		})
	}()
	select {
	case err := <-ended:
		assert.True(t, proto.IsAgentVersion(err), "%v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("it goes on")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	assert.NotEmpty(t, server.refused)
	assert.Zero(t, server.refused[proto.Woodpecker_UnregisterAgent_FullMethodName])
	for method, times := range server.refused {
		assert.LessOrEqual(t, times, 3, method)
	}
}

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
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	agent_rpc "go.woodpecker-ci.org/woodpecker/v3/agent/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// logServer takes the lines of logs.
type logServer struct {
	proto.UnimplementedWoodpeckerServer
	mu    sync.Mutex
	lines []string
}

func (s *logServer) Log(_ context.Context, req *proto.LogRequest) (*proto.Empty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range req.GetLogEntries() {
		s.lines = append(s.lines, string(entry.GetData()))
	}
	return new(proto.Empty), nil
}

type waitFunc func()

func (f waitFunc) Wait() { f() }

// TestWindUp: the server has the lines written while the agent stops once it is
// through, the runners first.
func TestWindUp(t *testing.T) {
	lis, srv, logs := bufconn.Listen(1<<20), grpc.NewServer(), new(logServer)
	proto.RegisterWoodpeckerServer(srv, logs)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	client := agent_rpc.NewGrpcClient(t.Context(), conn)

	writes := func(line string) waiter {
		return waitFunc(func() { client.EnqueueLog(&rpc.LogEntry{StepUUID: "a", Data: []byte(line)}) })
	}
	windUp(writes("of a runner"), writes("of the keeper"), client)
	logs.mu.Lock()
	defer logs.mu.Unlock()
	assert.Equal(t, []string{"of a runner", "of the keeper"}, logs.lines)
}

// TestReportHealth: each report tells whether files are being sent by then.
func TestReportHealth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var told []bool
		client := mocks.NewMockPeer(t)
		client.On("ReportHealth", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
			told = append(told, args.Bool(1))
		}).Return(nil)
		sending := true
		agentCtx, stop := context.WithTimeout(t.Context(), 2*reportHealthInterval+time.Second)
		defer stop()
		reportHealth(agentCtx, t.Context(), client, func() bool {
			defer func() { sending = !sending }()
			return sending
		})
		assert.Equal(t, []bool{true, false, true}, told)
	})
}

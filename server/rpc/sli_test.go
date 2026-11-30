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
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// delta runs f and tells how many observations it added to o, and their
// sum.
func delta(o prometheus.Observer, f func()) (uint64, float64) {
	count, sum := sli.Totals(o)
	f()
	after, afterSum := sli.Totals(o)
	return after - count, afterSum - sum
}

var sliNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestPipelineStartedWarmOrCold(t *testing.T) {
	s := &RPC{now: func() time.Time { return sliNow }}
	p := &model.Pipeline{Created: sliNow.Add(-4 * time.Second).Unix()}

	n, sum := delta(sli.PipelineStart.WithLabelValues(sli.AgentWarm), func() {
		s.pipelineStarted(&model.Agent{Created: p.Created - 3600}, p)
	})
	assert.Equal(t, uint64(1), n)
	assert.InDelta(t, 4, sum, 1e-9)

	n, sum = delta(sli.PipelineStart.WithLabelValues(sli.AgentCold), func() {
		s.pipelineStarted(&model.Agent{Created: p.Created + 1}, p)
	})
	assert.Equal(t, uint64(1), n, "an agent made after the pipeline is a cold one")
	assert.InDelta(t, 4, sum, 1e-9)
	n, _ = delta(sli.PipelineStart.WithLabelValues(sli.AgentCold), func() {
		s.pipelineStarted(&model.Agent{Created: p.Created}, p)
	})
	assert.Equal(t, uint64(1), n, "made the same second: for it")

	// one that waited an hour for approval counts from it
	approved := &model.Pipeline{Created: sliNow.Add(-time.Hour).Unix(), Reviewed: sliNow.Add(-3 * time.Second).Unix()}
	n, sum = delta(sli.PipelineStart.WithLabelValues(sli.AgentWarm), func() {
		s.pipelineStarted(&model.Agent{Created: approved.Created + 60}, approved)
	})
	assert.Equal(t, uint64(1), n, "an agent made while it waited was there when it could start")
	assert.InDelta(t, 3, sum, 1e-9)
}

func TestAgentBooted(t *testing.T) {
	s := &RPC{now: func() time.Time { return sliNow }}

	n, sum := delta(sli.AgentBoot, func() {
		s.agentBooted(&model.Agent{Created: sliNow.Add(-75 * time.Second).Unix()})
	})
	assert.Equal(t, uint64(1), n)
	assert.InDelta(t, 75, sum, 1e-9)

	n, _ = delta(sli.AgentBoot, func() {
		s.agentBooted(&model.Agent{Created: sliNow.Add(-2 * time.Hour).Unix()})
		s.agentBooted(&model.Agent{})
	})
	assert.Zero(t, n, "made long before or at an unknown time: not a boot")
}

func TestLogsStored(t *testing.T) {
	s := &RPC{now: func() time.Time { return sliNow }}
	n, sum := delta(sli.LogLag, func() {
		s.logsStored([]*rpc.LogEntry{
			{Taken: sliNow.Add(-250 * time.Millisecond).UnixMilli()},
			{Taken: sliNow.Add(-750 * time.Millisecond).UnixMilli()},
			{}, // from an older agent
		})
	})
	assert.Equal(t, uint64(2), n)
	assert.InDelta(t, 1, sum, 1e-9)
}

func TestTimingInterceptor(t *testing.T) {
	at := sliNow
	now := func() time.Time { return at }
	intercept := timingInterceptor(now)
	slow := func(_ context.Context, req any) (any, error) {
		at = at.Add(30 * time.Millisecond)
		return req, status.Error(codes.Unavailable, "away")
	}

	n, sum := delta(sli.RPC.WithLabelValues("Done", codes.Unavailable.String()), func() {
		_, err := intercept(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: proto.Woodpecker_Done_FullMethodName}, slow)
		assert.Error(t, err)
	})
	assert.Equal(t, uint64(1), n)
	assert.InDelta(t, .03, sum, 1e-9)

	n, _ = delta(sli.RPC.WithLabelValues("Next", codes.Unavailable.String()), func() {
		_, _ = intercept(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: proto.Woodpecker_Next_FullMethodName}, slow)
	})
	assert.Zero(t, n, "a long poll is not timed")
}

func TestRegisterAgentObservesBoot(t *testing.T) {
	register := func(agent *model.Agent) (uint64, float64) {
		s := store_mocks.NewMockStore(t)
		s.On("AgentFind", int64(7)).Once().Return(agent, nil)
		s.On("AgentUpdate", mock.Anything).Once().Return(nil)
		peer := RPC{store: s, now: func() time.Time { return sliNow }}
		ctx := context.WithValue(metadata.NewIncomingContext(t.Context(), metadata.Pairs("hostname", "h")), agentIDKey, int64(7))
		return delta(sli.AgentBoot, func() {
			_, err := peer.RegisterAgent(ctx, rpc.AgentInfo{Backend: "docker", Platform: "linux/amd64", Capacity: 1})
			assert.NoError(t, err)
		})
	}
	made := sliNow.Add(-40 * time.Second).Unix()

	n, sum := register(&model.Agent{ID: 7, Created: made})
	assert.Equal(t, uint64(1), n, "the first registration")
	assert.InDelta(t, 40, sum, 1e-9)

	n, _ = register(&model.Agent{ID: 7, Created: made, Backend: "docker"})
	assert.Zero(t, n, "registered before: the agent restarted")

	n, _ = register(&model.Agent{ID: 7, Created: made, OwnerID: model.IDNotSet, OrgID: model.IDNotSet})
	assert.Zero(t, n, "a system agent is made as it connects")
}

func TestLogLinesTakenOnTheServersClock(t *testing.T) {
	// the agent's clock is an hour ahead: what counts is the time from the
	// line to its request, on the agent's clock
	agent := sliNow.Add(time.Hour)
	req := &proto.LogRequest{Sent: agent.UnixMilli(), LogEntries: []*proto.LogEntry{
		{StepUuid: "a", Line: 0, Taken: agent.Add(-300 * time.Millisecond).UnixMilli()},
		{StepUuid: "a", Line: 1}, // not told
	}}
	var got []*rpc.LogEntry
	err := writeLogBatch(req, sliNow, func(_ string, entries []*rpc.LogEntry) error {
		got = append(got, entries...)
		return nil
	})
	assert.NoError(t, err)
	assert.Equal(t, sliNow.Add(-300*time.Millisecond).UnixMilli(), got[0].Taken)
	assert.Zero(t, got[1].Taken)

	// an older agent tells no time of sending
	assert.Zero(t, takenOnServer(agent.UnixMilli(), 0, sliNow))
	// one taken after the request was sent counts as sent at once
	assert.Equal(t, sliNow.UnixMilli(), takenOnServer(agent.Add(time.Second).UnixMilli(), agent.UnixMilli(), sliNow))
}

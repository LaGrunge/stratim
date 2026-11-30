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

package e2e_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/config"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine/types"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// signalingProvider tells when an agent is deployed.
type signalingProvider struct {
	*fakeProvider
	deployed chan struct{}
}

func (p *signalingProvider) DeployAgent(ctx context.Context, agent *woodpecker.Agent, capability types.Capability) error {
	err := p.fakeProvider.DeployAgent(ctx, agent, capability)
	p.deployed <- struct{}{}
	return err
}

// countingWoodpecker counts the reconciliations: each reads the queue once.
type countingWoodpecker struct {
	*fakeWoodpecker
	reads atomic.Int32
}

func (s *countingWoodpecker) QueueInfo() (*woodpecker.Info, error) {
	s.reads.Add(1)
	return s.fakeWoodpecker.QueueInfo()
}

// running runs the autoscaler on a timer of an hour, so that only kicks
// reconcile, until the test ends; stop waits for it to return.
func running(t *testing.T, a *engine.Autoscaler, kicks *engine.Kicks) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		a.Run(ctx, time.Hour, kicks)
		close(done)
	}()
	stop = func() {
		cancel(nil)
		<-done
	}
	t.Cleanup(stop)
	return stop
}

// A pipeline made: a machine is asked for at once, not at the next timer.
func TestQueueEventDeploysAtOnce(t *testing.T) {
	provider := &signalingProvider{fakeProvider: newFakeProvider(dockerAMD64), deployed: make(chan struct{}, 10)}
	server := newFakeWoodpecker()
	server.queue.Pending = []woodpecker.Task{realWorkflowTask("1", "linux/amd64")}
	a, err := engine.NewAutoscaler(t.Context(), provider, server, testConfig(0, 2))
	require.NoError(t, err)
	kicks := engine.NewKicks()
	stop := running(t, a, kicks)

	kicked := time.Now()
	kicks.Kick()
	select {
	case <-provider.deployed:
		assert.Less(t, time.Since(kicked), 2*time.Second)
	case <-time.After(2 * time.Second):
		t.Fatal("no machine asked for within 2s of the pipeline")
	}
	stop()
	assert.Len(t, provider.deployed, 0, "one machine for one workflow")
}

// A burst of pipelines is one reconciliation, or two: the provider is not
// asked once per pipeline.
func TestQueueEventsCoalesce(t *testing.T) {
	server := &countingWoodpecker{fakeWoodpecker: newFakeWoodpecker()}
	a, err := engine.NewAutoscaler(t.Context(), newFakeProvider(dockerAMD64), server, testConfig(0, 2))
	require.NoError(t, err)
	kicks := engine.NewKicks()
	stop := running(t, a, kicks)

	for range 50 {
		kicks.Kick()
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	stop()
	assert.Positive(t, server.reads.Load())
	assert.LessOrEqual(t, server.reads.Load(), int32(2))
}

// Warm agents are kept up, idle, in their hours; after them the pool
// shrinks to its minimum.
func TestWarmAgentsInTheirHours(t *testing.T) {
	hours, err := config.ParseSchedule("Mon-Fri 08:00-20:00", time.UTC)
	require.NoError(t, err)
	cfg := testConfig(0, 4)
	cfg.WarmAgents = 2
	cfg.WarmHours = hours
	h := newHarness(t, cfg, dockerAMD64)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) // a Monday
	h.autoscaler.SetClock(func() time.Time { return now })

	h.reconcile(t)
	require.Len(t, h.provider.deployed, 2, "warm without work")
	h.connectAgents(t)
	h.markIdle()
	h.reconcile(t)
	assert.Len(t, h.provider.deployed, 2, "idle, kept")
	for _, agent := range h.woodpecker.agents {
		assert.False(t, agent.NoSchedule, "not drained: %s", agent.Name)
	}

	now = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC) // Saturday
	h.reconcile(t)
	for _, agent := range h.woodpecker.agents {
		assert.True(t, agent.NoSchedule, "after the hours, drained or gone: %s", agent.Name)
	}
}

// The minimum holds when the warm agents are fewer.
func TestMinimumAboveWarmAgents(t *testing.T) {
	cfg := testConfig(3, 4)
	cfg.WarmAgents = 2
	h := newHarness(t, cfg, dockerAMD64)
	h.reconcile(t)
	assert.Len(t, h.provider.deployed, 3)
}

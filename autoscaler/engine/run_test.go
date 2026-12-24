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

package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/config"
	mocks_server "go.woodpecker-ci.org/woodpecker/v3/autoscaler/server/mocks"
)

// reconcilingAutoscaler is an autoscaler of the pool whose reconciliations
// fail at once, the server being down; it notes when each starts.
func reconcilingAutoscaler(t *testing.T, pool string) (*Autoscaler, func() []time.Time) {
	t.Helper()
	var mu sync.Mutex
	var starts []time.Time
	client := mocks_server.NewMockClient(t)
	client.On("AgentListWithOpts", mock.Anything).Run(func(mock.Arguments) {
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
	}).Return(nil, errors.New("server down")).Maybe()
	a := &Autoscaler{client: client, config: &config.Config{PoolID: pool}}
	return a, func() []time.Time {
		mu.Lock()
		defer mu.Unlock()
		return append([]time.Time(nil), starts...)
	}
}

func runFor(t *testing.T, a *Autoscaler, every time.Duration, kicks *Kicks) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		a.Run(ctx, every, kicks)
		close(done)
	}()
	stop = func() {
		cancel(nil)
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func TestRunOnTheTimer(t *testing.T) {
	a, starts := reconcilingAutoscaler(t, "run-timer")
	stop := runFor(t, a, 20*time.Millisecond, NewKicks())
	require.Eventually(t, func() bool { return len(starts()) >= 3 }, 5*time.Second, time.Millisecond)
	stop()
	assert.GreaterOrEqual(t, testutil.ToFloat64(reconciles.WithLabelValues("run-timer", TriggerTimer, "error")), 3.0)
	assert.Zero(t, testutil.ToFloat64(reconciles.WithLabelValues("run-timer", TriggerQueue, "error")))
}

// A kick right after a reconciliation of the timer waits for the gap, not
// for the next tick.
func TestRunKickAfterATick(t *testing.T) {
	a, starts := reconcilingAutoscaler(t, "run-gap")
	kicked := func() float64 {
		return testutil.ToFloat64(reconciles.WithLabelValues("run-gap", TriggerQueue, "error"))
	}
	before := kicked() // the count is of the process: another run of the test was in it
	kicks := NewKicks()
	stop := runFor(t, a, 300*time.Millisecond, kicks)
	require.Eventually(t, func() bool { return len(starts()) == 1 }, 5*time.Second, time.Millisecond)

	kicks.Kick()
	require.Eventually(t, func() bool {
		return kicked() == before+1
	}, 5*time.Second, time.Millisecond)
	stop()
	all := starts()
	// the ticks that came meanwhile wait behind the kick's gap: find the
	// kicked one as the first that is not a tick's
	gap := all[len(all)-1].Sub(all[0])
	// the gap is timed from just before the first start is recorded
	assert.GreaterOrEqual(t, gap, minKickGap-10*time.Millisecond)
}

func TestRunStopsWhileAKickWaits(t *testing.T) {
	a, starts := reconcilingAutoscaler(t, "run-stop")
	kicks := NewKicks()
	stop := runFor(t, a, time.Hour, kicks)
	kicks.Kick()
	stopped := time.Now()
	stop()
	assert.Less(t, time.Since(stopped), kickSettle+100*time.Millisecond, "returns while the kick waits")
	assert.Empty(t, starts(), "the kick reconciled nothing")
}

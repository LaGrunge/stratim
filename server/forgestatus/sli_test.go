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

package forgestatus

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// stepClock is a clock moved by hand.
type stepClock struct{ ns atomic.Int64 }

func newStepClock() *stepClock {
	c := &stepClock{}
	c.ns.Store(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func (c *stepClock) now() time.Time          { return time.Unix(0, c.ns.Load()) }
func (c *stepClock) advance(d time.Duration) { c.ns.Add(int64(d)) }

func TestTimeToStatusTaken(t *testing.T) {
	st := newFakeStore()
	st.set(1, model.StatusRunning, model.StatusRunning, model.StatusRunning)
	ff := &fakeForge{block: make(chan struct{})}
	s := startSender(t, st, ff, fastPolicy)
	clock := newStepClock()
	s.now = clock.now
	count, sum := sli.Totals(sli.EventToForgeStatus)

	s.Workflow(1, 100)
	clock.advance(time.Second)
	s.Workflow(1, 101) // a second later, while the first is sent
	clock.advance(2 * time.Second)
	close(ff.block)
	idle(t, s)

	after, afterSum := sli.Totals(sli.EventToForgeStatus)
	assert.Equal(t, count+2, after, "one for each status taken")
	// the marks taken together count from the earliest: both 3s; or the
	// second went on its own, 2s
	assert.Contains(t, []float64{5, 6}, afterSum-sum)
}

func TestTimeToStatusRetried(t *testing.T) {
	st := newFakeStore()
	st.set(1, model.StatusSuccess, model.StatusSuccess)
	ff := &fakeForge{errs: []error{errDown}}
	s := startSender(t, st, ff, fastPolicy)
	clock := newStepClock()
	s.now = clock.now
	count, sum := sli.Totals(sli.EventToForgeStatus)

	ff.mu.Lock()
	ff.block = make(chan struct{})
	ff.mu.Unlock()
	s.Workflow(1, 100)
	clock.advance(4 * time.Second)
	close(ff.block) // fails, then taken
	idle(t, s)

	after, afterSum := sli.Totals(sli.EventToForgeStatus)
	require.Equal(t, 2, ff.Calls())
	assert.Equal(t, count+1, after, "a failed attempt is not timed")
	assert.InDelta(t, 4, afterSum-sum, 1e-9, "from the mark, not from the retry")
}

func TestResentStatusNotTimed(t *testing.T) {
	st := newFakeStore()
	st.set(1, model.StatusSuccess, model.StatusSuccess)
	ff := &fakeForge{}
	s := startSender(t, st, ff, fastPolicy)
	s.now = newStepClock().now
	count, _ := sli.Totals(sli.EventToForgeStatus)

	s.Resend(t.Context())
	require.Eventually(t, func() bool { return ff.Calls() == 1 }, 5*time.Second, time.Millisecond)
	idle(t, s)

	after, _ := sli.Totals(sli.EventToForgeStatus)
	assert.Equal(t, count, after, "a status not through before the start is not a change of now")
}

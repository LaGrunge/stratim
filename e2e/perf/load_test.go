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

//go:build test && perf

package perf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// The load: loadWorkflows workflows of loadSteps steps run at once while
// loadSubscribers streams of events, loadWaits waits and loadPollers
// readers of the lists are open.
const (
	loadWorkflows   = 50
	loadSteps       = 200
	loadSubscribers = 200
	loadWaits       = 20
	loadPollers     = 8
	loadTimeout     = 10 * time.Minute

	// The budgets under that load.
	loadAPIBudget = 100 * time.Millisecond
	// The pulls and heads served from memory: 20 ms at rest (perf_test),
	// with room under load on a shared CI machine, where the p95 sits at
	// 20 ms.
	loadBoardBudget = 30 * time.Millisecond
	// From the hub to a stream's reader.
	loadEventBudget = 200 * time.Millisecond
	// The whole process: server, agent and every client.
	loadMemoryBudgetMB = 1024
)

// loadWorkflow is a workflow of loadSteps steps on the dummy backend, each
// writing a few lines.
func loadWorkflow(steps int) []byte {
	var b strings.Builder
	b.WriteString("skip_clone: true\nsteps:\n")
	for i := range steps {
		fmt.Fprintf(&b, "  - name: s%03d\n    image: dummy\n    commands:\n      - echo step %d\n", i, i)
	}
	return []byte(b.String())
}

// TestPerfLoad: 50 workflows of 200 steps run at once, watched by 200
// streams of events and 20 waits, while the lists are read: the requests
// keep their budgets, every event reaches the streams soon after the hub
// took it, no stream is reset or ends, and the process stays within 1 GB.
func TestPerfLoad(t *testing.T) {
	workflows, steps := envInt("PERF_LOAD_WORKFLOWS", loadWorkflows), envInt("PERF_LOAD_STEPS", loadSteps)
	subscribers := envInt("PERF_LOAD_SUBSCRIBERS", loadSubscribers)
	files := make([]*forge_types.FileMeta, 0, workflows)
	data := loadWorkflow(steps)
	for i := range workflows {
		files = append(files, &forge_types.FileMeta{Name: fmt.Sprintf(".woodpecker/w%02d.yaml", i), Data: data})
	}
	w := newWorld(t, files)
	w.warm(t)
	r := newResults(t, "load")
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)

	// when the hub took each event, by id
	var tookMu sync.Mutex
	took := make(map[int64]time.Time)
	var taken atomic.Int64
	probe, _ := w.env.Events.Subscribe(events.Filter{}, events.Cursor{})
	go func() {
		defer probe.Close()
		for {
			rec, err := probe.Next(ctx)
			if err != nil {
				return
			}
			tookMu.Lock()
			took[rec.Event.ID] = rec.At
			tookMu.Unlock()
			taken.Add(1)
		}
	}()

	streams := &streamStats{}
	var wg sync.WaitGroup
	for range subscribers {
		wg.Go(func() { streams.read(ctx, w) })
	}
	require.Eventually(t, func() bool { return streams.open.Load() == int64(subscribers) }, time.Minute, 10*time.Millisecond, "the streams open")

	agent := setup.StartAgent(t, w.env.GRPCAddr, setup.WithCapacity(workflows))
	setup.WaitForAgentRegistered(t, w.env.Store, agent)
	started := time.Now()
	draft := w.env.DummyPipeline(model.EventPush)
	p, err := pipeline.Create(ctx, w.env.Store, w.env.Fixtures.Repo, draft)
	require.NoError(t, err)

	waits := &waitStats{}
	for range loadWaits {
		wg.Go(func() { waits.wait(ctx, w, p.ID) })
	}
	polls := &pollStats{byPath: make(map[string][]time.Duration)}
	paths := []string{
		"/api/v2/pulls", "/api/v2/heads", "/api/v2/repos",
		fmt.Sprintf("/api/v2/pipelines?repo=%d", w.env.Fixtures.Repo.ID),
		fmt.Sprintf("/api/v2/pipelines/%d", p.ID),
	}
	for i := range loadPollers {
		wg.Go(func() { polls.poll(ctx, w, paths, i) })
	}
	peak := &memoryPeak{}
	wg.Go(func() { peak.watch(ctx) })
	wg.Go(func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				t.Logf("%s: %d events", time.Since(started).Round(time.Second), taken.Load())
			}
		}
	})

	finished := setup.WaitForPipelineStatus(t, w.env.Store, p.ID, model.StatusSuccess, loadTimeout)
	ran := time.Since(started)
	// the last events reach the streams
	time.Sleep(time.Second)
	stop(errors.New("the load is over"))
	wg.Wait()
	require.Equal(t, model.StatusSuccess, finished.Status)

	r.ms(fmt.Sprintf("pipeline of %d×%d steps", workflows, steps), ran, 0)
	for _, path := range paths {
		budget := loadAPIBudget
		if path == "/api/v2/pulls" || path == "/api/v2/heads" {
			budget = loadBoardBudget
		}
		r.ms(strings.TrimPrefix(strings.SplitN(path, "?", 2)[0], "/api/v2")+" p95", percentile(polls.of(path), 0.95), budget)
	}
	assert.Zero(t, polls.failed.Load(), "requests that failed")

	tookMu.Lock()
	lags := streams.lags(took)
	tookMu.Unlock()
	r.ms("event to the last stream p95", percentile(lags, 0.95), loadEventBudget)
	r.add("events read by the streams", float64(streams.reads.Load()), "", 0)
	r.add("streams reset or ended", float64(streams.reset.Load()+streams.ended.Load()), "", 0)
	assert.Zero(t, streams.reset.Load(), "streams reset")
	assert.Zero(t, streams.ended.Load(), "streams that ended before the load did")
	r.add("waits that did not see the end", float64(loadWaits-int(waits.done.Load())), "", 0)
	assert.EqualValues(t, loadWaits, waits.done.Load(), "every wait sees the pipeline finish")
	r.add("memory peak", float64(peak.mb.Load()), "MB", loadMemoryBudgetMB)
}

// streamStats are what the streams of events read.
type streamStats struct {
	open, reset, ended, reads atomic.Int64
	mu                        sync.Mutex
	// when the last of the streams read each event, by id: one time an
	// event, not one a stream, as millions would be measured with the server
	lastAt map[int64]time.Time
}

// read reads a stream of every event until ctx ends.
func (s *streamStats) read(ctx context.Context, w *world) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.base+"/api/v2/events?min_severity=debug", nil)
	if err != nil {
		s.ended.Add(1)
		return
	}
	req.Header.Set(woodpecker.BotTokenHeader, w.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.ended.Add(1)
		return
	}
	defer resp.Body.Close()
	s.open.Add(1)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var id int64
	var name string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id:"):
			id, _ = strconv.ParseInt(strings.TrimSpace(line[3:]), 10, 64)
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(line[6:])
		case line == "":
			if name == "reset" {
				s.reset.Add(1)
			}
			if id > 0 {
				s.reads.Add(1)
				at := time.Now()
				s.mu.Lock()
				if s.lastAt == nil {
					s.lastAt = make(map[int64]time.Time)
				}
				if at.After(s.lastAt[id]) {
					s.lastAt[id] = at
				}
				s.mu.Unlock()
			}
			id, name = 0, ""
		}
	}
	if ctx.Err() == nil {
		s.ended.Add(1)
	}
}

// lags are how long after the hub took them the last of the streams read
// the events.
func (s *streamStats) lags(took map[int64]time.Time) []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	lags := make([]time.Duration, 0, len(s.lastAt))
	for id, last := range s.lastAt {
		if at, ok := took[id]; ok {
			lags = append(lags, last.Sub(at))
		}
	}
	return lags
}

// waitStats count the waits that saw the pipeline finish.
type waitStats struct{ done atomic.Int64 }

// wait waits for the pipeline to finish, asking again after each timeout.
func (s *waitStats) wait(ctx context.Context, w *world, pipelineID int64) {
	c := w.client()
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			fmt.Sprintf("%s/api/v2/pipelines/%d/wait?until=finished&timeout_s=30", w.base, pipelineID), nil)
		if err != nil {
			return
		}
		resp, err := c.Do(req)
		if err != nil {
			return
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(body), `"done":true`) {
			s.done.Add(1)
			return
		}
	}
}

// pollStats are the server's times of the lists read under the load.
type pollStats struct {
	mu     sync.Mutex
	byPath map[string][]time.Duration
	failed atomic.Int64
}

func (s *pollStats) of(path string) []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byPath[path]
}

// poll reads the paths in turn, a little apart, until ctx ends.
func (s *pollStats) poll(ctx context.Context, w *world, paths []string, offset int) {
	c := w.client()
	for i := offset; ctx.Err() == nil; i++ {
		path := paths[i%len(paths)]
		d, err := w.get(ctx, c, path)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			s.failed.Add(1)
		default:
			s.mu.Lock()
			s.byPath[path] = append(s.byPath[path], d)
			s.mu.Unlock()
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// memoryPeak is the most memory the process held, by its resident set.
type memoryPeak struct{ mb atomic.Int64 }

func (m *memoryPeak) watch(ctx context.Context) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mb.Store(max(m.mb.Load(), peakRSSMB()))
		select {
		case <-ctx.Done():
			m.mb.Store(max(m.mb.Load(), peakRSSMB()))
			return
		case <-tick.C:
		}
	}
}

// peakRSSMB is the peak resident set of the process (VmHWM), in MB; 0 where
// /proc does not tell it.
func peakRSSMB() int64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return kb / 1024
		}
	}
	return 0
}

// envInt is the integer the environment variable tells, else def: smaller
// loads to try the test with.
func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

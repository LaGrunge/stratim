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

package explain

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

func logOf(lines ...string) []*model.LogEntry {
	entries := make([]*model.LogEntry, 0, len(lines))
	for i, line := range lines {
		entries = append(entries, &model.LogEntry{Line: i, Time: int64(i), Data: []byte(line)})
	}
	return entries
}

// tellingLogs tell the meta of a log without its lines, as the stores do.
type tellingLogs struct{ *fakeLogs }

func (l tellingLogs) LogMeta(ctx context.Context, step *model.Step) (service_log.Meta, error) {
	last, err := l.LogLastLine(ctx, step)
	return service_log.Meta{Lines: last + 1, Time: int64(last)}, err
}

// keptGroups has the groups of the first two lines of the step 7, and its pipeline.
type keptGroups struct {
	asked    int
	pipeline model.Pipeline
}

func (k *keptGroups) GetPipeline(int64) (*model.Pipeline, error) { return &k.pipeline, nil }

func (k *keptGroups) StepGroupsFind(_ context.Context, stepID int64) (*model.StepGroups, error) {
	k.asked++
	if stepID != 7 {
		return nil, nil //nolint:nilnil // as the store does
	}
	return &model.StepGroups{LineCount: 2, Lines: []byte(`{"groups":[{"from":1,"to":2,"title":"kept","kind":"command","t_s":0,"open":true}]}`)}, nil
}

// groupsEnv asks for the groups of logs, with a clock of its own.
type groupsEnv struct {
	*testing.T
	logs   tellingLogs
	kept   *keptGroups
	groups *Groups
	x      *Explainer
	w      *Windows
}

// inGroups runs fn in a bubble, whose context ends with it.
func inGroups(t *testing.T, logs map[int64][]*model.LogEntry, fn func(e *groupsEnv)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		e := &groupsEnv{T: t, logs: tellingLogs{newFakeLogs(logs)}, kept: new(keptGroups)}
		e.groups = NewGroups(ctx, e.logs, e.kept)
		e.x = New(e.logs, Options{Groups: e.groups})
		e.w = NewWindows(e.logs, e.x)
		fn(e)
		cancel(nil)
		e.groups.Wait()
	})
}

// ask gives the titles, "pending" last while they are being found. It takes no time.
func (e *groupsEnv) ask(step *model.Step) []string {
	e.Helper()
	start := time.Now()
	meta, err := e.w.MetaWithGroups(e.Context(), step)
	require.NoError(e, err)
	assert.Zero(e, time.Since(start), "nobody waits")
	var got []string
	for _, g := range meta.Groups {
		got = append(got, g.Title)
	}
	assert.Equal(e, len(got) > 0, meta.Untrusted)
	if meta.GroupsPending {
		got = append(got, "pending")
	}
	return got
}

func TestGroupsOfALogThatGrows(t *testing.T) {
	inGroups(t, map[int64][]*model.LogEntry{7: logOf("▶  a", "x")}, func(e *groupsEnv) {
		step := &model.Step{ID: 7, Attempt: 1, State: model.StatusRunning}
		assert.Equal(t, []string{"pending"}, e.ask(step))
		synctest.Wait()
		assert.Equal(t, []string{"a"}, e.ask(step))

		e.logs.set(7, logOf("▶  a", "x", "▶  b", "y"))
		e.logs.read.Store(0)
		assert.Equal(t, []string{"a"}, e.ask(step), "those by then")
		synctest.Wait()
		assert.Equal(t, []string{"a", "b"}, e.ask(step))
		synctest.Wait()
		assert.EqualValues(t, 2, e.logs.read.Load(), "the lines that came since")

		// told late where the after began: before what was taken for a command
		step.After = &model.StepAfter{Started: 1, LogFrom: 2}
		assert.Equal(t, []string{"a", "after:", "b"}, e.ask(step))
		synctest.Wait()
		assert.Equal(t, []string{"a", "after:", "b"}, e.ask(step))
		assert.EqualValues(t, 6, e.logs.read.Load(), "all again")

		step.After, step.Attempt = nil, 2
		e.logs.set(7, logOf("▶  c"))
		assert.Equal(t, []string{"pending"}, e.ask(step))
		synctest.Wait()
		assert.Equal(t, []string{"c"}, e.ask(step))
		assert.Zero(t, e.kept.asked, "none are kept of a step that runs")
	})
}

func TestGroupsOfAStepThatEnded(t *testing.T) {
	logs := map[int64][]*model.LogEntry{7: logOf("▶  a", "x"), 8: logOf("▶  a", "x")}
	inGroups(t, logs, func(e *groupsEnv) {
		now := time.Now().Unix()
		e.kept.pipeline = model.Pipeline{Status: model.StatusSuccess, Created: 1, Updated: 5}
		assert.Equal(t, []string{"kept"}, e.ask(&model.Step{ID: 7, State: model.StatusSuccess, Finished: 5}))
		assert.Empty(t, e.ask(&model.Step{ID: 8, State: model.StatusSuccess, Finished: 5}), "of before they were kept")
		synctest.Wait()
		assert.Zero(t, e.logs.read.Load(), "no work for these")

		step := &model.Step{ID: 8, State: model.StatusRunning}
		e.ask(step)
		synctest.Wait()
		e.logs.set(8, logOf("▶  a", "x", "▶  b"))
		step.State, step.Finished = model.StatusSuccess, now
		assert.Equal(t, []string{"a", "pending"}, e.ask(step), "it has just ended, the last ones are missing")
		synctest.Wait()
		assert.Equal(t, []string{"a", "b"}, e.ask(step))
	})
}

// Whether a step ended just now goes by the clock of the server: that of its agent may be wrong.
func TestGroupsOfAStepWhoseAgentHasAWrongClock(t *testing.T) {
	for name, off := range map[string]time.Duration{"slow": -6 * time.Minute, "fast": time.Hour, "no end told": 0} {
		t.Run(name, func(t *testing.T) {
			inGroups(t, map[int64][]*model.LogEntry{8: logOf("▶  a", "x")}, func(e *groupsEnv) {
				now := time.Now()
				step := &model.Step{ID: 8, State: model.StatusSuccess}
				if off != 0 {
					step.Finished = now.Add(off).Unix()
				}
				e.kept.pipeline = model.Pipeline{Status: model.StatusRunning, Created: now.Add(-time.Hour).Unix(), Updated: now.Add(-time.Hour).Unix()}
				assert.Equal(t, []string{"pending"}, e.ask(step), "its pipeline runs")
				e.kept.pipeline.Status, e.kept.pipeline.Updated = model.StatusSuccess, now.Unix()
				synctest.Wait()
				assert.Equal(t, []string{"a"}, e.ask(step))

				time.Sleep(2 * time.Hour)
				e.logs.set(8, logOf("▶  a", "x", "▶  b"))
				assert.Equal(t, []string{"a"}, e.ask(step), "nobody keeps them any more: those known")
				e.groups.Forget(8)
				assert.Empty(t, e.ask(step))
			})
		})
	}
}

// Lines that came after the groups were kept are in none till the log is read again.
func TestGroupsOfALogWithLateLines(t *testing.T) {
	inGroups(t, map[int64][]*model.LogEntry{7: logOf("▶  a", "x")}, func(e *groupsEnv) {
		e.kept.pipeline = model.Pipeline{Status: model.StatusSuccess, Created: 1, Updated: time.Now().Unix()}
		step := &model.Step{ID: 7, State: model.StatusSuccess, Finished: time.Now().Unix()}
		assert.Equal(t, []string{"kept"}, e.ask(step))
		e.logs.set(7, logOf("▶  a", "x", "late"))
		assert.Equal(t, []string{"kept", "pending"}, e.ask(step))
		time.Sleep(time.Hour)
		assert.Equal(t, []string{"kept"}, e.ask(step), "nobody reads it again")
	})
}

// A log that takes long to read keeps nobody waiting, is read once for all that ask, and as
// others are read there is no more than some at once.
func TestGroupsKeepNobodyWaiting(t *testing.T) {
	logs := make(map[int64][]*model.LogEntry)
	for id := range int64(groupScans + 1) {
		logs[id] = logOf("▶  a", "x", "▶  b")
	}
	inGroups(t, logs, func(e *groupsEnv) {
		e.logs.delay = 10 * time.Second
		step := func(id int64) *model.Step { return &model.Step{ID: id, State: model.StatusRunning} }
		for range 3 {
			for id := range logs {
				assert.Equal(t, []string{"pending"}, e.ask(step(id)))
			}
		}
		synctest.Wait()
		assert.EqualValues(t, groupScans, e.logs.streams.Load())
		time.Sleep(time.Minute)
		done := 0
		for id := range logs {
			if got := e.ask(step(id)); len(got) == 2 {
				done++
			}
		}
		assert.Equal(t, groupScans, done)
		time.Sleep(time.Minute)
		for id := range logs {
			assert.Equal(t, []string{"a", "b"}, e.ask(step(id)))
		}
	})
}

// One that takes longer than a scan may goes on from where that stopped.
func TestGroupsGoOn(t *testing.T) {
	inGroups(t, map[int64][]*model.LogEntry{1: logOf("▶  a", "x", "y", "▶  b", "z")}, func(e *groupsEnv) {
		e.logs.delay = groupsTime * 2 / 5
		step := &model.Step{ID: 1, State: model.StatusRunning}
		for range 3 {
			assert.Equal(t, []string{"pending"}, e.ask(step))
			time.Sleep(groupsTime + time.Second)
		}
		assert.Equal(t, []string{"a", "b"}, e.ask(step))
	})
}

func TestGroupsOfADeletedLog(t *testing.T) {
	inGroups(t, map[int64][]*model.LogEntry{1: logOf("▶  a", "secret")}, func(e *groupsEnv) {
		step := &model.Step{ID: 1, State: model.StatusRunning, After: &model.StepAfter{Started: 1, LogFrom: 1}}
		e.logs.delay = time.Second
		e.ask(step)
		time.Sleep(time.Millisecond) // it is being read
		logs := ForgetDeleted(&deletingLogs{}, e.x, &keptLines{}, &toldLines{})
		require.NoError(t, logs.LogDelete(t.Context(), step))
		time.Sleep(time.Minute)
		assert.Empty(t, e.groups.seen, "nor does what read it bring them back")

		e.ask(step)
		time.Sleep(time.Minute)
		require.NotEmpty(t, e.groups.seen)
		require.NoError(t, logs.LogDelete(t.Context(), step))
		assert.Empty(t, e.groups.seen)

		step.LogDeleted = true
		assert.Empty(t, e.ask(step), "nor of its after")
		e.logs.set(1, nil)
		step.LogDeleted = false
		assert.Empty(t, e.ask(step))
	})
}

func TestGroupsOfAStoreThatReadsWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := &wholeLogs{fakeLogs: newFakeLogs(map[int64][]*model.LogEntry{1: logOf("▶  a", "x", "y")})}
		g := NewGroups(t.Context(), logs, new(keptGroups))
		_, pending, err := g.Of(t.Context(), &model.Step{ID: 1, State: model.StatusRunning}, 3)
		require.NoError(t, err)
		assert.False(t, pending)
		_, pending, err = g.Of(t.Context(), &model.Step{ID: 1, State: model.StatusSuccess, Finished: time.Now().Unix()}, 3)
		require.NoError(t, err)
		assert.True(t, pending, "they are kept soon")
		synctest.Wait()
		assert.Zero(t, logs.read.Load())
	})
}

func TestGroupsAreKeptOfSomeLogs(t *testing.T) {
	logs := make(map[int64][]*model.LogEntry)
	for id := range int64(maxGroupLogs + 5) {
		logs[id] = logOf("▶  a")
	}
	inGroups(t, logs, func(e *groupsEnv) {
		for id := range logs {
			e.ask(&model.Step{ID: id, State: model.StatusRunning})
			synctest.Wait()
			assert.Equal(t, []string{"a"}, e.ask(&model.Step{ID: id, State: model.StatusRunning}))
		}
		assert.Len(t, e.groups.seen, maxGroupLogs)
	})
}

// unreadableLogs cannot be read to the end.
type unreadableLogs struct{ tellingLogs }

func (l unreadableLogs) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	return errors.Join(l.tellingLogs.LogStreamFrom(ctx, step, from, fn), errors.New("broken"))
}

func TestGroupsOfALogThatCannotBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGroups(t.Context(), unreadableLogs{tellingLogs{newFakeLogs(map[int64][]*model.LogEntry{1: logOf("▶  a", "x")})}}, new(keptGroups))
		for range 2 {
			table, pending, err := g.Of(t.Context(), &model.Step{ID: 1, State: model.StatusRunning}, 3)
			require.NoError(t, err)
			assert.True(t, pending)
			assert.Empty(t, table.Groups)
			synctest.Wait()
		}
	})
}

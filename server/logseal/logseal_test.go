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

package logseal

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	service_log_file "go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// hookedStore calls sealing before an object is sealed, sealed after it.
type hookedStore struct {
	store.Store
	sealing, sealed func()
	// leaving is the error of LogObjectLeave.
	leaving error
}

func (s *hookedStore) LogObjectLeave(ctx context.Context, object *model.LogObject) error {
	if s.leaving != nil {
		return s.leaving
	}
	return s.Store.LogObjectLeave(ctx, object)
}

func (s *hookedStore) LogObjectSeal(ctx context.Context, object *model.LogObject, from int64) (bool, error) {
	if s.sealing != nil {
		s.sealing()
	}
	ok, err := s.Store.LogObjectSeal(ctx, object, from)
	if err == nil && s.sealed != nil {
		s.sealed()
	}
	return ok, err
}

// hookedBlobs has put, if set, take the place of Put.
type hookedBlobs struct {
	blob.Store
	put func(ctx context.Context, key string, r io.Reader) (blob.Written, error)
}

func (b *hookedBlobs) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) (blob.Written, error) {
	if b.put != nil && strings.HasPrefix(key, "logs/") {
		return b.put(ctx, key, r)
	}
	return b.Store.Put(ctx, key, r, size, opts)
}

// addon is a log store that cannot erase a log safely.
type addon struct{ log.Service }

type env struct {
	*Sealer
	t       *testing.T
	db      *hookedStore
	blobs   *hookedBlobs
	inner   log.Service
	logs    *chunked.Store
	logsDir string
	now     time.Time
	step    *model.Step
}

func newEnv(t *testing.T, kind string) *env {
	t.Helper()
	dir := t.TempDir()
	e := openEnv(t, datastore.NewTestStore(t), dir, kind)
	e.addStep()
	return e
}

// openEnv has the files in dir. By its clock, what is written to the database is
// written long enough ago for no more lines to come.
func openEnv(t *testing.T, db store.Store, dir, kind string) *env {
	t.Helper()
	e := &env{t: t, db: &hookedStore{Store: db}, now: time.Now().Add(log.LateFor + settleMargin + time.Minute), logsDir: filepath.Join(dir, "logs")}
	blobs, err := file.New(filepath.Join(dir, "blobs"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = blobs.Close() })
	e.blobs = &hookedBlobs{Store: blobs}
	e.inner, err = service_log_file.NewLogStore(e.logsDir)
	require.NoError(t, err)
	switch kind {
	case "database":
		e.inner = db
	case "addon":
		e.inner = addon{e.inner}
	}
	e.logs = chunked.New(e.inner, db, e.blobs)
	e.Sealer = New(e.db, e.logs, e.blobs, Options{Enabled: true, Now: func() time.Time { return e.now }})
	return e
}

func (e *env) addStep() {
	e.t.Helper()
	name := rand.Text()
	repo := &model.Repo{ForgeRemoteID: model.ForgeRemoteID(name), Owner: "o", Name: name, FullName: "o/" + name}
	require.NoError(e.t, e.db.CreateRepo(repo))
	pipeline := &model.Pipeline{RepoID: repo.ID, Status: model.StatusFailure}
	e.step = &model.Step{UUID: rand.Text(), Name: "build", State: model.StatusFailure, Attempt: 1}
	require.NoError(e.t, e.db.CreatePipeline(pipeline, e.step))
}

// add has the step log n lines from the line from on.
func (e *env) add(from, n int) {
	e.t.Helper()
	require.NoError(e.t, e.logs.LogAppend(e.t.Context(), e.step, lines(e.step, from, n)))
}

func lines(step *model.Step, from, n int) []*model.LogEntry {
	entries := make([]*model.LogEntry, 0, n)
	for i := from; i < from+n; i++ {
		entry := &model.LogEntry{StepID: step.ID, Line: i, Time: int64(i / 10), Type: model.LogEntryType(i % 2)}
		if i%7 != 3 {
			entry.Data = fmt.Appendf(nil, "\x1b[32mline %d\x1b[0m of the log", i)
		}
		entries = append(entries, entry)
	}
	return entries
}

// text is the log as it is read, each line with all it has.
func (e *env) text(logs log.FromStreamer) string {
	e.t.Helper()
	var b strings.Builder
	require.NoError(e.t, logs.LogStreamFrom(e.t.Context(), e.step, 0, func(entry *model.LogEntry) error {
		fmt.Fprintf(&b, "%d %d %d %q\n", entry.Line, entry.Time, entry.Type, entry.Data)
		return nil
	}))
	return b.String()
}

func text(entries []*model.LogEntry) string {
	var b strings.Builder
	for _, entry := range entries {
		fmt.Fprintf(&b, "%d %d %d %q\n", entry.Line, entry.Time, entry.Type, entry.Data)
	}
	return b.String()
}

// run runs the job of the log, which failed as often before.
func (e *env) run(failures int) error {
	e.t.Helper()
	data, err := json.Marshal(payload{Pipeline: e.step.PipelineID, Step: e.step.ID, Attempt: max(e.step.Attempt, 1)})
	require.NoError(e.t, err)
	return e.handle(e.t.Context(), jobs.Job{Kind: Kind, Payload: data, Failures: failures})
}

func (e *env) object() *model.LogObject {
	e.t.Helper()
	object, err := e.db.LogObjectFind(e.t.Context(), e.step.ID, e.step.Attempt, true)
	require.NoError(e.t, err)
	return object
}

// keys are those of the logs in the store of blobs.
func (e *env) keys() []string {
	e.t.Helper()
	page, err := e.blobs.List(e.t.Context(), "logs/", "", 100)
	require.NoError(e.t, err)
	keys := []string{}
	for _, o := range page.Objects {
		keys = append(keys, o.Key)
	}
	return keys
}

func (e *env) count(outcome string) int {
	return int(testutil.ToFloat64(e.seals.WithLabelValues(outcome)))
}

func TestSealed(t *testing.T) {
	for _, kind := range []string{"file", "database", "addon"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, kind)
			e.add(0, 6_000)
			want := text(lines(e.step, 0, 6_000))
			require.NoError(t, e.run(0))

			object := e.object()
			require.NotNil(t, object)
			assert.Equal(t, []string{object.Key}, e.keys())
			assert.Equal(t, int64(1), object.RepoID)
			assert.Equal(t, e.step.PipelineID, object.PipelineID)
			assert.True(t, object.Failed)
			assert.Equal(t, model.LogWeek(e.now), object.Week)
			assert.Equal(t, 6_000, object.LineCount)
			assert.Equal(t, 5_999, object.LastLine)
			assert.Equal(t, int64(599), object.LastTime)
			assert.Equal(t, want, e.text(e.logs))
			if kind == "addon" {
				assert.Equal(t, want, e.text(e.inner), "it stays")
				assert.Equal(t, 1, e.count(outcomeUnerased))
				return
			}
			assert.Empty(t, e.text(e.inner))
			assert.Equal(t, 1, e.count(outcomeSealed))

			// again, as after a server that stopped before the job was done
			require.NoError(t, e.run(0))
			assert.Equal(t, object, e.object())

			// lines sent again are left out, those after them kept
			e.add(5_990, 10)
			assert.Empty(t, e.text(e.inner))
			e.add(5_990, 30)
			want = text(lines(e.step, 0, 6_020))
			assert.Equal(t, text(lines(e.step, 6_000, 20)), e.text(e.inner))
			assert.Equal(t, want, e.text(e.logs))
			require.NoError(t, e.run(0))
			assert.Equal(t, want, e.text(e.logs))
			assert.Empty(t, e.text(e.inner))
			assert.Equal(t, 6_019, e.object().LastLine)
			assert.Len(t, e.keys(), 2)
			require.NoError(t, e.Sweep(t.Context()))
			assert.Equal(t, []string{e.object().Key}, e.keys())
			assert.Equal(t, want, e.text(e.logs))
		})
	}
}

func TestErasedLater(t *testing.T) {
	// the server stopped before it erased the log
	e := newEnv(t, "file")
	e.add(0, 100)
	want := e.text(e.logs)
	ctx, stop := context.WithCancelCause(t.Context())
	e.db.sealed = func() { stop(errors.New("stopped")) }
	data, err := json.Marshal(payload{Pipeline: e.step.PipelineID, Step: e.step.ID, Attempt: 1})
	require.NoError(t, err)
	_ = e.handle(ctx, jobs.Job{Payload: data})
	object := e.object()
	require.NotNil(t, object)
	require.NoError(t, e.inner.LogAppend(t.Context(), e.step, lines(e.step, 0, 100)))
	require.NoError(t, e.run(1))
	assert.Equal(t, object, e.object(), "not sealed again")
	assert.Empty(t, e.text(e.inner))
	assert.Equal(t, want, e.text(e.logs))
}

func TestLinesWhileSealed(t *testing.T) {
	for _, kind := range []string{"file", "database"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, kind)
			e.add(0, 100)
			e.db.sealing = func() {
				e.db.sealing = nil
				e.add(100, 5)
			}
			require.NoError(t, e.run(0))
			assert.Equal(t, 1, e.count(outcomeLater), "the lines have a job of their own")
			assert.Equal(t, 99, e.object().LastLine)
			want := text(lines(e.step, 0, 105))
			assert.Equal(t, want, e.text(e.logs))
			require.NoError(t, e.run(0))
			assert.Equal(t, 104, e.object().LastLine)
			assert.Equal(t, want, e.text(e.logs))
			assert.Empty(t, e.text(e.inner))
		})
	}
}

// Two runs seal the log at once: the slower one has read it before the lines
// that the faster one sealed came, or has read the same ones.
func TestSealedTwiceAtOnce(t *testing.T) {
	for _, late := range []int{0, 5} {
		for _, kind := range []string{"file", "database"} {
			t.Run(fmt.Sprint(kind, " late ", late), func(t *testing.T) {
				e := newEnv(t, kind)
				e.add(0, 3000)
				var faster *model.LogObject
				e.db.sealing = func() {
					e.db.sealing = nil
					e.add(3000, late)
					require.NoError(t, e.run(0))
					faster = e.object()
					e.add(3000+late, 7)
				}
				require.NoError(t, e.run(0))
				assert.Equal(t, 1, e.count(outcomeLater))
				assert.Equal(t, faster, e.object())
				want := text(lines(e.step, 0, 3007+late))
				assert.Equal(t, want, e.text(e.logs))
				require.NoError(t, e.run(0))
				assert.Equal(t, want, e.text(e.logs))
				assert.Equal(t, 3007+late, e.object().LineCount)
				assert.Empty(t, e.text(e.inner))
			})
		}
	}
}

// Lines an agent lost are missing in the log: it is sealed as it is, but only
// if it reads so twice.
func TestLinesMissing(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 10)
	e.add(15, 10)
	want := e.text(e.logs)
	require.NoError(t, e.run(0))
	assert.Equal(t, 20, e.object().LineCount)
	assert.Empty(t, e.text(e.inner))
	assert.Equal(t, want, e.text(e.logs))

	reads := 0
	_, err := Seal(t.Context(), e.blobs, "logs/x", func(_ context.Context, fn func(*model.LogEntry) error) error {
		reads++
		for _, entry := range lines(e.step, 0, 20) {
			if reads == 1 && entry.Line == 9 {
				continue
			}
			if err := fn(entry); err != nil {
				return err
			}
		}
		return nil
	})
	require.ErrorIs(t, err, ErrChanged)
}

func TestDeletedWhileSealed(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 100)
	e.db.sealing = func() {
		require.NoError(t, e.db.StepLogForget(context.WithoutCancel(t.Context()), e.step))
		require.NoError(t, e.logs.LogDelete(context.WithoutCancel(t.Context()), e.step))
	}
	require.NoError(t, e.run(0))
	assert.Nil(t, e.object())
	assert.Empty(t, e.text(e.logs))
	assert.Equal(t, 1, e.count(outcomeDropped))
	require.NoError(t, e.Sweep(t.Context()))
	assert.Empty(t, e.keys())
	require.NoError(t, e.run(0), "nothing to seal")
	assert.Nil(t, e.object())
}

func TestNothingToSeal(t *testing.T) {
	e := newEnv(t, "file")
	require.NoError(t, e.run(0))
	assert.Nil(t, e.object(), "a log without lines")
	assert.Empty(t, e.keys())

	e.add(0, 10)
	e.step.State = model.StatusRunning
	require.NoError(t, e.db.StepUpdate(e.step))
	require.True(t, jobs.IsNotYet(e.run(0)), "its end is not written")
	e.step.ID++
	require.NoError(t, e.run(0), "a step that was deleted")
}

// Whatever goes wrong with an object, the log stays and is read as before.
func TestStays(t *testing.T) {
	broken := func(change func(b []byte) []byte) func(e *env) {
		return func(e *env) {
			e.blobs.put = func(ctx context.Context, key string, r io.Reader) (blob.Written, error) {
				b, err := io.ReadAll(r)
				if err != nil {
					return blob.Written{}, err
				}
				b = change(b)
				return e.blobs.Store.Put(ctx, key, bytes.NewReader(b), int64(len(b)), blob.PutOptions{})
			}
		}
	}
	for name, tc := range map[string]struct {
		set      func(e *env)
		failures int
		outcome  string
		err      bool
	}{
		"put fails at once": {set: func(e *env) {
			e.blobs.put = func(context.Context, string, io.Reader) (blob.Written, error) {
				return blob.Written{}, blob.ErrTemporary
			}
		}, outcome: outcomeRetry, err: true},
		"put ends early": {set: func(e *env) {
			e.blobs.put = func(_ context.Context, _ string, r io.Reader) (blob.Written, error) {
				_, err := io.CopyN(io.Discard, r, 10)
				return blob.Written{Size: 10}, err
			}
		}, outcome: outcomeRetry, err: true},
		"a byte differs":                {set: broken(func(b []byte) []byte { b[len(b)/3] ^= 1; return b }), outcome: outcomeRetry, err: true},
		"a byte differs, others failed": {set: broken(func(b []byte) []byte { b[len(b)/3] ^= 1; return b }), failures: maxMismatches, outcome: outcomeRetry, err: true},
		"a byte differs once more": {set: func(e *env) {
			broken(func(b []byte) []byte { b[len(b)/3] ^= 1; return b })(e)
			for i := range maxMismatches - 1 {
				require.Error(e.t, e.run(i))
			}
		}, outcome: outcomeMismatch},
		"the end is missing": {set: broken(func(b []byte) []byte { return b[:len(b)-1] }), outcome: outcomeRetry, err: true},
		"the last try fails": {set: func(e *env) {
			e.blobs.put = func(context.Context, string, io.Reader) (blob.Written, error) {
				return blob.Written{}, blob.ErrTemporary
			}
		}, failures: sealAttempts - 1, outcome: outcomeGivenUp, err: true},
		"a record that is broken":   {set: func(e *env) { e.raw("{\"line\":x}\n") }, outcome: outcomeUnreadable},
		"a record that is too long": {set: func(e *env) { e.raw(`{"line":5000,"data":"` + strings.Repeat("A", 2<<20) + "\"}\n") }, outcome: outcomeUnreadable},
		"lines out of order":        {set: func(e *env) { e.raw("{\"line\":7}\n{\"line\":9000}\n") }, outcome: outcomeUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			e.add(0, 3000)
			tc.set(e)
			before, err := os.ReadFile(e.file())
			require.NoError(t, err)
			assert.Equal(t, tc.err, e.run(tc.failures) != nil)
			assert.Equal(t, 1, e.count(tc.outcome))
			assert.Nil(t, e.object())
			after, err := os.ReadFile(e.file())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(before, after))

			// what it wrote is gone with the next sweep, and its row later
			require.NoError(t, e.Sweep(t.Context()))
			assert.Empty(t, e.keys())
			e.now = e.now.Add(writtenFor + time.Minute)
			require.NoError(t, e.Sweep(t.Context()))
			dead, err := e.db.LogObjectsDead(t.Context(), 0, 10)
			require.NoError(t, err)
			assert.Empty(t, dead)

			// a log that stays for good is deleted once it was kept for long enough
			e.opts.Keep, e.opts.Delete = 90*24*time.Hour, e.logs.LogDelete
			e.now = e.now.Add(e.opts.Keep - time.Hour)
			require.NoError(t, e.Sweep(t.Context()))
			assert.FileExists(t, e.file())
			e.now = e.now.Add(time.Hour)
			require.NoError(t, e.Sweep(t.Context()))
			if tc.outcome == outcomeRetry {
				assert.FileExists(t, e.file(), "its job goes on")
				return
			}
			assert.NoFileExists(t, e.file())
			e.now = e.now.Add(writtenFor)
			require.NoError(t, e.Sweep(t.Context()))
			rows, err := e.db.LogObjectsOld(t.Context(), e.now.Unix(), 0, 10)
			require.NoError(t, err)
			assert.Empty(t, rows)
		})
	}
}

func (e *env) file() string { return filepath.Join(e.logsDir, fmt.Sprintf("%d.json", e.step.ID)) }

// raw writes past the log store.
func (e *env) raw(s string) {
	e.t.Helper()
	f, err := os.OpenFile(e.file(), os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(e.t, err)
	_, err = f.WriteString(s)
	require.NoError(e.t, errors.Join(err, f.Close()))
}

func TestTornRecordStays(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 10)
	e.raw(`{"line":10,"da`)
	require.NoError(t, e.run(0))
	assert.Equal(t, 1, e.count(outcomeUnerased))
	assert.FileExists(t, e.file())
	assert.Equal(t, text(lines(e.step, 0, 10)), e.text(e.logs))
}

func TestSweepKeepsRows(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 10)
	e.db.sealing = func() {
		require.NoError(t, e.db.LogObjectsDelete(context.WithoutCancel(t.Context()), e.step.ID, 1))
	}
	require.NoError(t, e.run(0))
	require.NoError(t, e.Sweep(t.Context()))
	dead, err := e.db.LogObjectsDead(t.Context(), 0, 10)
	require.NoError(t, err)
	require.Len(t, dead, 1, "it may still be being written")
	_, err = e.blobs.Put(t.Context(), dead[0].Key, strings.NewReader("late"), 4, blob.PutOptions{})
	require.NoError(t, err)
	e.now = e.now.Add(writtenFor + time.Second)
	require.NoError(t, e.Sweep(t.Context()))
	assert.Empty(t, e.keys())
	dead, err = e.db.LogObjectsDead(t.Context(), 0, 10)
	require.NoError(t, err)
	assert.Empty(t, dead)

	other := &model.LogObject{StepID: e.step.ID, Attempt: 1, Key: "logs/other", StoreID: "other", Created: 1}
	require.NoError(t, e.db.LogObjectCreate(t.Context(), other))
	require.NoError(t, e.db.LogObjectDrop(t.Context(), other.ID))
	require.NoError(t, e.Sweep(t.Context()))
	dead, err = e.db.LogObjectsDead(t.Context(), 0, 10)
	require.NoError(t, err)
	assert.Len(t, dead, 1, "one of another store stays")
}

type queued struct {
	key   string
	p     payload
	delay time.Duration
}

type queue []queued

func (q *queue) Enqueue(_, key string, p any, delay time.Duration) (bool, error) {
	*q = append(*q, queued{key, p.(payload), delay}) //nolint:forcetypeassert // the test fails
	return true, nil
}

func TestQueued(t *testing.T) {
	s := New(nil, nil, nil, Options{Enabled: true, Now: func() time.Time { return time.Unix(3000, 0) }})
	step := &model.Step{ID: 5, PipelineID: 3, Attempt: 2}
	q := queue{}
	require.NoError(t, s.Ended(&q, step))
	require.NoError(t, s.Logged(&q, step))
	assert.Equal(t, queue{
		{"step:5:1", payload{3, 5, 1}, sealDelay},
		{"step:5:2", payload{3, 5, 2}, sealDelay},
		{"step:5:2:late:100", payload{3, 5, 2}, 35 * time.Second},
	}, q)
	s.opts.Enabled = false
	q = nil
	require.NoError(t, s.Ended(&q, step))
	require.NoError(t, s.Logged(&q, step))
	assert.Empty(t, q)
}

// A log is read while it is logged to and sealed by two at once. Whoever reads
// it has all lines there were when they began, and none is missing between.
func TestReadWhileSealed(t *testing.T) {
	for _, kind := range []string{"file", "database"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, kind)
			const first, rounds = 2500, 60
			e.add(0, first)
			var kept atomic.Int64
			kept.Store(first)
			done := make(chan struct{})
			var wg sync.WaitGroup
			until := func(fn func() bool) {
				wg.Go(func() {
					for {
						select {
						case <-done:
							return
						default:
							if !fn() {
								return
							}
						}
					}
				})
			}
			read := func(from int) bool {
				atLeast := int(kept.Load())
				next := from
				err := e.logs.LogStreamFrom(t.Context(), e.step, from, func(entry *model.LogEntry) error {
					if entry.Line != next {
						return fmt.Errorf("line %d, not %d", entry.Line, next)
					}
					next++
					return nil
				})
				return assert.NoError(t, err) && assert.GreaterOrEqual(t, next, atLeast)
			}
			until(func() bool { return read(0) })
			until(func() bool { return read(first - 100) })
			for range 2 {
				until(func() bool { return assert.NoError(t, e.run(0)) })
			}
			for i := range rounds {
				e.add(first+i*10, 10)
				kept.Store(int64(first + i*10 + 10))
				time.Sleep(time.Millisecond)
			}
			close(done)
			wg.Wait()
			require.NoError(t, e.run(0))
			assert.Equal(t, text(lines(e.step, 0, first+rounds*10)), e.text(e.logs))
			assert.Empty(t, e.text(e.inner))
		})
	}
}

const (
	killedDir = "STRATIM_TEST_KILLED_DIR"
	killedAt  = "STRATIM_TEST_KILLED_AT"
)

func openStore(t *testing.T, dir string) store.Store {
	t.Helper()
	s, err := datastore.NewEngine(&store.Opts{
		Driver: "sqlite3", Config: filepath.Join(dir, "db.sqlite") + "?_busy_timeout=5000",
		XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// runner runs the jobs with a clock that is ahead.
func (e *env) runner(ahead time.Duration) *jobs.Runner {
	e.t.Helper()
	r, err := jobs.New(e.db, jobs.Options{Poll: 20 * time.Millisecond, Now: func() time.Time { return time.Now().Add(ahead) }})
	require.NoError(e.t, err)
	require.NoError(e.t, e.Register(r, nil))
	return r
}

// A server that seals a log is killed: the next one reads the log, seals it and
// leaves nothing behind.
func TestKilled(t *testing.T) {
	if dir := os.Getenv(killedDir); dir != "" {
		e := openEnv(t, openStore(t, dir), dir, "file")
		stop := func() {
			assert.NoError(t, os.WriteFile(filepath.Join(dir, "reached"), nil, 0o600))
			select {}
		}
		switch os.Getenv(killedAt) {
		case "writing":
			e.blobs.put = func(ctx context.Context, key string, r io.Reader) (blob.Written, error) {
				head := io.LimitReader(r, 1000)
				return e.blobs.Store.Put(ctx, key, io.MultiReader(head, readerFunc(func([]byte) (int, error) { stop(); return 0, nil })), blob.SizeUnknown, blob.PutOptions{})
			}
		case "written":
			e.db.sealing = stop
		case "sealed":
			e.db.sealed = stop
		}
		e.runner(0).Run(t.Context())
		t.Fatal("not killed")
	}

	for _, at := range []string{"writing", "written", "sealed"} {
		t.Run(at, func(t *testing.T) {
			dir := t.TempDir()
			db := openStore(t, dir)
			require.NoError(t, db.Migrate(t.Context(), true))
			e := openEnv(t, db, dir, "file")
			e.addStep()
			e.add(0, 6_000)
			want := text(lines(e.step, 0, 6_000))
			require.NoError(t, e.Ended(e.runner(-time.Minute), e.step))

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run", "^TestKilled$")
			cmd.Env = append(os.Environ(), killedDir+"="+dir, killedAt+"="+at)
			require.NoError(t, cmd.Start())
			require.Eventually(t, func() bool {
				_, err := os.Stat(filepath.Join(dir, "reached"))
				return err == nil
			}, 30*time.Second, 10*time.Millisecond)
			require.NoError(t, cmd.Process.Kill())
			_ = cmd.Wait()

			assert.Equal(t, want, e.text(e.logs))
			assert.Equal(t, want, e.text(e.inner))
			assert.Equal(t, at == "sealed", e.object() != nil)

			// its job goes on once the lease is over
			ctx, stop := context.WithCancelCause(t.Context())
			var wg sync.WaitGroup
			r := e.runner(2 * time.Minute)
			wg.Go(func() { r.Run(ctx) })
			assert.Eventually(t, func() bool {
				left, err := e.db.JobsCount()
				return err == nil && len(left) == 0
			}, 30*time.Second, 20*time.Millisecond)
			stop(nil)
			wg.Wait()
			require.NotNil(t, e.object())
			assert.NoFileExists(t, e.file())
			assert.Equal(t, want, e.text(e.logs))

			e.now = e.now.Add(pendingFor + time.Minute)
			require.NoError(t, e.Sweep(t.Context()))
			assert.Equal(t, []string{e.object().Key}, e.keys())
			dead, err := e.db.LogObjectsDead(t.Context(), 0, 10)
			require.NoError(t, err)
			assert.Empty(t, dead)
			assert.Equal(t, want, e.text(e.logs))
		})
	}
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func BenchmarkSeal(b *testing.B) {
	blobs, err := file.New(b.TempDir())
	require.NoError(b, err)
	defer blobs.Close()
	entries := lines(&model.Step{ID: 1}, 0, 500_000)
	size := 0
	for _, entry := range entries {
		size += len(entry.Data) + 1
	}
	b.SetBytes(int64(size))
	for b.Loop() {
		_, err := Seal(b.Context(), blobs, "logs/a", func(_ context.Context, fn func(*model.LogEntry) error) error {
			for _, entry := range entries {
				if err := fn(entry); err != nil {
					return err
				}
			}
			return nil
		})
		require.NoError(b, err)
	}
}

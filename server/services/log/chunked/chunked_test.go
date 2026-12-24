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

package chunked

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/logchunk"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	service_log_file "go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// env is a step with a log, in a store that is wrapped.
type env struct {
	t     *testing.T
	inner log.Service
	logs  log.Service
	db    store.Store
	blobs blob.Store
	// hook, if set, is called before each look for an object.
	hook func(look int)
	look int
	step *model.Step
	keys int
}

func (e *env) LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error) {
	e.look++
	if e.hook != nil {
		e.hook(e.look)
	}
	return e.db.LogObjectFind(ctx, stepID, attempt, catalog)
}

func (e *env) LogObjectsDelete(ctx context.Context, stepID int64, attempt int) error {
	return e.db.LogObjectsDelete(ctx, stepID, attempt)
}

// whole is a store that can only read a log whole, as an addon.
type whole struct{ log.Service }

func (whole) ReadsWhole() bool { return true }

func newEnv(t *testing.T, kind string) *env {
	t.Helper()
	e := &env{t: t, db: datastore.NewTestStore(t)}
	blobs, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = blobs.Close() })
	e.blobs = blobs
	e.inner, err = service_log_file.NewLogStore(t.TempDir())
	require.NoError(t, err)
	switch kind {
	case "database":
		e.inner = e.db
	case "whole":
		e.inner = whole{e.inner}
	}
	e.logs = New(e.inner, e, blobs)

	w := &model.Workflow{PipelineID: 1, PID: 1, Children: []*model.Step{{PipelineID: 1, PPID: 1, PID: 2, UUID: "u", State: model.StatusSuccess, Attempt: 1}}}
	require.NoError(t, e.db.WorkflowsCreate([]*model.Workflow{w}))
	e.step = w.Children[0]
	return e
}

func eachStore(t *testing.T, fn func(t *testing.T, e *env)) {
	for _, kind := range []string{"file", "database", "whole"} {
		t.Run(kind, func(t *testing.T) { fn(t, newEnv(t, kind)) })
	}
}

// add appends lines numbered from from on.
func (e *env) add(from int, lines ...string) {
	e.t.Helper()
	var entries []*model.LogEntry
	for i, line := range lines {
		var data []byte
		if line != "" { // an empty one is nil, as it comes from an agent
			data = []byte(line)
		}
		entries = append(entries, &model.LogEntry{StepID: e.step.ID, Line: from + i, Time: int64(from + i), Data: data, Type: model.LogEntryType(i % 3)})
	}
	require.NoError(e.t, e.logs.LogAppend(e.t.Context(), e.step, entries))
}

// seal has the log, as it is read now, as an object.
func (e *env) seal() *model.LogObject {
	e.t.Helper()
	e.keys++
	ctx := context.WithoutCancel(e.t.Context())
	object := &model.LogObject{
		StepID: e.step.ID, Attempt: e.step.Attempt, RepoID: 1, PipelineID: e.step.PipelineID,
		Key: fmt.Sprint("logs/", e.keys), StoreID: "s",
	}
	require.NoError(e.t, e.db.LogObjectCreate(ctx, object))
	var b bytes.Buffer
	w := logchunk.NewWriter(&b)
	// not through e, whose looks are counted
	require.NoError(e.t, New(e.inner, e.db, e.blobs).LogStream(ctx, e.step, func(entry *model.LogEntry) error {
		object.LastTime = entry.Time
		return w.Add(entry)
	}))
	sum, err := w.Close()
	require.NoError(e.t, err)
	_, err = e.blobs.Put(ctx, object.Key, &b, sum.Size, blob.PutOptions{})
	require.NoError(e.t, err)
	object.Size, object.RawSize, object.LineCount, object.LastLine, object.Catalog = sum.Size, sum.Text, sum.Lines, sum.LastLine, sum.Catalog
	from := int64(0)
	if before, err := e.db.LogObjectFind(ctx, e.step.ID, e.step.Attempt, false); err == nil && before != nil {
		from = before.ID
	}
	sealed, err := e.db.LogObjectSeal(ctx, object, from)
	require.NoError(e.t, err)
	require.True(e.t, sealed)
	return object
}

// forget deletes what the wrapped store has, as is done once it is sealed.
func (e *env) forget() {
	e.t.Helper()
	require.NoError(e.t, e.inner.LogDelete(context.WithoutCancel(e.t.Context()), e.step))
}

type line struct {
	N    int
	Time int64
	Type model.LogEntryType
	Data string
	Step int64
}

func lineOf(entry *model.LogEntry) line {
	return line{entry.Line, entry.Time, entry.Type, string(entry.Data), entry.StepID}
}

func (e *env) from(from int) []line {
	e.t.Helper()
	got := []line{}
	require.NoError(e.t, e.logs.LogStreamFrom(e.t.Context(), e.step, from, func(entry *model.LogEntry) error {
		got = append(got, lineOf(entry))
		return nil
	}))
	return got
}

// read reads the log in each way there is, and has them agree.
func (e *env) read() []line {
	e.t.Helper()
	all := e.from(0)
	streamed := []line{}
	require.NoError(e.t, e.logs.LogStream(e.t.Context(), e.step, func(entry *model.LogEntry) error {
		streamed = append(streamed, lineOf(entry))
		return nil
	}))
	require.Equal(e.t, all, streamed)

	entries, err := e.logs.LogFind(e.t.Context(), e.step)
	require.NoError(e.t, err)
	found := []line{}
	for _, entry := range entries {
		found = append(found, lineOf(entry))
	}
	require.Equal(e.t, all, found)

	last, err := e.logs.LogLastLine(e.t.Context(), e.step)
	require.NoError(e.t, err)
	meta, err := log.ReadMeta(e.t.Context(), e.logs, e.step)
	require.NoError(e.t, err)
	if len(all) == 0 {
		require.Equal(e.t, -1, last)
		require.Equal(e.t, log.Meta{}, meta)
		return all
	}
	end := all[len(all)-1]
	require.Equal(e.t, end.N, last)
	require.Equal(e.t, end.N+1, meta.Lines)
	require.Equal(e.t, end.Time, meta.Time)
	size := 0
	for _, l := range all {
		size += len(l.Data)
	}
	require.GreaterOrEqual(e.t, meta.Bytes, int64(size))
	for _, from := range []int{-1, 1, end.N / 2, end.N, end.N + 1} {
		want := []line{}
		for _, l := range all {
			if l.N >= from {
				want = append(want, l)
			}
		}
		require.Equal(e.t, want, e.from(from), "from %d", from)
	}
	return all
}

func many(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d %x", i, i*i*i)
	}
	return lines
}

// A log is read the same before it is sealed, after, once the store it was in
// has it no more, with lines that come later, and sealed again with those.
func TestReadsTheSameSealed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		assert.Empty(t, e.read())
		e.add(0, append([]string{"+ make", "", "\x1b[31mred\x1b[0m", "\xff\x00", "one\nmore", strings.Repeat("long ", 100_000)}, many(3000)...)...)
		e.add(3100, "after a gap")
		before := e.read()
		require.Len(t, before, 3007)

		e.seal()
		require.Equal(t, before, e.read())
		e.forget()
		require.Equal(t, before, e.read())

		e.add(3101, "late", "")
		with := e.read()
		require.Equal(t, before, with[:len(before)])
		require.Equal(t, []line{{3101, 3101, 0, "late", e.step.ID}, {3102, 3102, 1, "", e.step.ID}}, with[len(before):])

		e.seal()
		require.Equal(t, with, e.read())
		e.forget()
		require.Equal(t, with, e.read())

		// lines sent again are not there twice
		e.add(3100, "after a gap", "late", "", "later")
		again := e.read()
		require.Equal(t, with, again[:len(with)])
		require.Len(t, again, len(with)+1)
	})
}

func TestEntriesAreTheSame(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, "a", "", "b")
	before, err := e.logs.LogFind(t.Context(), e.step)
	require.NoError(t, err)
	e.seal()
	e.forget()
	after, err := e.logs.LogFind(t.Context(), e.step)
	require.NoError(t, err)
	assert.Equal(t, before, after, "also where an empty line is nil, which an answer of the API tells")
}

// The last page has the lines it should have also of a store that is read
// whole for it: the entries are used again by who reads.
// The pages of a log of several chunks, over the ends of the chunks too: what
// is kept of a line is no part of the buffer the next chunk is read into.
func TestPages(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		lines := make([]string, 5000)
		for i := range lines {
			lines[i] = strings.Repeat(fmt.Sprintf("%05d ", i), 20+i*7%31) // chunks of any size
		}
		e.add(0, lines...)
		windows := explain.NewWindows(e.logs, explain.New(e.logs, explain.Options{}))
		pages := func() []*explain.Window {
			var got []*explain.Window
			for from := 5; from <= 5005; from += 250 {
				q := explain.WindowQuery{From: -from, Lines: 250, MaxBytes: explain.MaxWindowBytes}
				page, err := windows.Window(t.Context(), e.step, q)
				require.NoError(t, err)
				require.NotEmpty(t, page.Lines)
				got = append(got, page)
			}
			return got
		}
		before := pages()
		require.Equal(t, 4996, before[0].Lines[0].N)
		e.seal()
		e.forget()
		require.Equal(t, before, pages())
	})
}

func TestAttemptsHaveTheirOwn(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.add(0, "first")
		e.seal()
		e.forget()
		e.step.Attempt = 2
		assert.Empty(t, e.read())
		e.add(0, "second", "run")
		require.Len(t, e.read(), 2)
		e.seal()
		e.forget()
		require.Len(t, e.read(), 2)

		require.NoError(t, e.logs.LogDelete(t.Context(), e.step))
		assert.Empty(t, e.read())
		e.step.Attempt = 1
		assert.Equal(t, "first", e.read()[0].Data)
	})
}

func TestDelete(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.add(0, "a", "b")
		e.seal()
		e.forget()
		e.add(2, "late")
		require.Len(t, e.read(), 3)
		require.NoError(t, e.logs.LogDelete(t.Context(), e.step))
		assert.Empty(t, e.read())
	})
}

type noDelete struct {
	log.Service
	Objects
}

func (noDelete) LogDelete(context.Context, *model.Step) error { return errors.New("not now") }

func (noDelete) LogObjectsDelete(context.Context, int64, int) error { return errors.New("not now") }

// If a half of it fails the rows of the objects stay, by which it is found again.
func TestDeleteFailsHalfway(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.add(0, "a", "b")
		e.seal()
		broken := noDelete{e.inner, e}
		for _, logs := range []*Store{New(broken, e, e.blobs), New(e.inner, broken, e.blobs)} {
			require.Error(t, logs.LogDelete(t.Context(), e.step))
			object, err := e.db.LogObjectFind(t.Context(), e.step.ID, e.step.Attempt, false)
			require.NoError(t, err)
			require.NotNil(t, object)
		}
		require.NoError(t, e.logs.LogDelete(t.Context(), e.step))
		assert.Empty(t, e.read())
	})
}

// While a log is read it may be sealed, and be deleted where it is read from.
func TestSealedWhileRead(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		check := func(want []line, hook func(look int)) {
			t.Helper()
			e.look, e.hook = 0, hook
			got := e.from(0)
			e.hook = nil
			require.Equal(t, want, got)
		}
		e.add(0, many(2000)...)
		want := e.read()
		sealAndForget := func() {
			e.seal()
			e.forget()
		}

		// after it was found to have no object
		e.look = 0
		got := []line{}
		first := true
		racing := New(sealsFirst{e.inner, func() {
			if first {
				first = false
				sealAndForget()
			}
		}}, e, e.blobs)
		require.NoError(t, racing.LogStreamFrom(t.Context(), e.step, 0, func(entry *model.LogEntry) error {
			got = append(got, lineOf(entry))
			return nil
		}))
		require.Equal(t, want, got)
		require.Equal(t, want, e.read())

		// after the lines of the object were read, and before the later ones
		e.add(2000, "late")
		want = e.read()
		got, first = []line{}, true
		require.NoError(t, racing.LogStreamFrom(t.Context(), e.step, 0, func(entry *model.LogEntry) error {
			got = append(got, lineOf(entry))
			return nil
		}))
		require.Equal(t, want, got)

		// the object found is deleted before it is read, as another took its place
		old, err := e.db.LogObjectFind(t.Context(), e.step.ID, 1, false)
		require.NoError(t, err)
		e.add(2001, "later")
		want = e.read()
		e.blobs = &deletesFirst{e.blobs, old.Key, sealAndForget}
		e.logs = New(e.inner, e, e.blobs)
		check(want, nil)
	})
}

// sealsFirst is a log store of which the log is sealed before it is read.
type sealsFirst struct {
	log.Service
	before func()
}

func (s sealsFirst) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	s.before()
	return s.Service.LogStreamFrom(ctx, step, from, fn)
}

// deletesFirst is a blob store of which an object is deleted before it is read.
type deletesFirst struct {
	blob.Store
	key    string
	before func()
}

func (d *deletesFirst) Get(ctx context.Context, key string, rng blob.Range) (io.ReadCloser, blob.Info, error) {
	if key == d.key {
		d.key = "" // once: what comes before reads it too
		d.before()
		if err := d.Delete(ctx, key); err != nil {
			return nil, blob.Info{}, err
		}
	}
	return d.Store.Get(ctx, key, rng)
}

// A line that came after the log was sealed and erased does not have those
// before it left out, whatever was sealed when the read began.
func TestSealedBeforeTheRestIsRead(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprint("sealed before ", again), func(t *testing.T) {
			eachStore(t, func(t *testing.T, e *env) {
				e.add(0, many(20)...)
				n := 20
				if again {
					e.seal()
					e.forget()
					e.add(20, "a", "b", "c", "d", "e")
					n = 25
				}
				inner := &hookedLogs{Service: e.inner}
				inner.before = func() {
					e.seal()
					e.forget()
					e.add(n, "late")
				}
				e.logs = New(inner, e, e.blobs)
				require.Len(t, e.from(0), n+1)
				inner.done = false
				inner.before = func() {
					e.seal()
					e.forget()
					e.add(n+1, "later")
				}
				got := e.from(3)
				require.Len(t, got, n-1)
				require.Equal(t, 3, got[0].N)
			})
		})
	}
}

// hookedLogs calls before once, before the log is read or asked about.
type hookedLogs struct {
	log.Service
	before func()
	done   bool
}

func (h *hookedLogs) call() {
	if !h.done && h.before != nil {
		h.done = true
		h.before()
	}
}

func (h *hookedLogs) LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error {
	h.call()
	return h.Service.LogStream(ctx, step, fn)
}

func (h *hookedLogs) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	h.call()
	return h.Service.LogStreamFrom(ctx, step, from, fn)
}

func (h *hookedLogs) LogLastLine(ctx context.Context, step *model.Step) (int, error) {
	h.call()
	return h.Service.LogLastLine(ctx, step)
}

func (h *hookedLogs) LogMeta(ctx context.Context, step *model.Step) (log.Meta, error) {
	h.call()
	return log.ReadMeta(ctx, h.Service, step)
}

// The log is sealed and erased between the two questions, whichever is first.
func TestSealedWhileAskedAbout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		for name, ask := range map[string]func(logs log.Service) int{
			"last line": func(logs log.Service) int {
				last, err := logs.LogLastLine(t.Context(), e.step)
				require.NoError(t, err)
				return last
			},
			"meta": func(logs log.Service) int {
				meta, err := log.ReadMeta(t.Context(), logs, e.step)
				require.NoError(t, err)
				return meta.Lines - 1
			},
		} {
			e.step.Attempt++
			e.add(0, many(20)...)
			asked := 0
			second := func() {
				if asked++; asked == 2 {
					e.hook = nil
					e.seal()
					e.forget()
				}
			}
			e.hook = func(int) { second() }
			assert.Equal(t, 19, ask(New(&hookedLogs{Service: e.inner, before: second}, e, e.blobs)), name)
			assert.Equal(t, 2, asked)
			e.hook = nil
		}
	})
}

func TestDeletedWhileRead(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, "a", "b")
	object := e.seal()
	e.forget()
	require.NoError(t, e.blobs.Delete(t.Context(), object.Key))
	looks := 0
	e.hook = func(int) {
		if looks++; looks == 2 {
			require.NoError(t, e.db.LogObjectsDelete(t.Context(), e.step.ID, 1))
		}
	}
	err := e.logs.LogStream(t.Context(), e.step, func(*model.LogEntry) error { return nil })
	require.ErrorIs(t, err, types.ErrLogDeleted)
}

func TestLostObjectIsNoEmptyLog(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, "a", "b")
	object := e.seal()
	e.forget()
	e.add(2, "late")
	require.NoError(t, e.blobs.Delete(t.Context(), object.Key))

	fn := func(*model.LogEntry) error { t.Error("a line of a log that is lost"); return nil }
	require.ErrorIs(t, e.logs.LogStream(t.Context(), e.step, fn), ErrLost)
	require.ErrorIs(t, e.logs.LogStreamFrom(t.Context(), e.step, 1, fn), ErrLost)
	_, err := e.logs.LogFind(t.Context(), e.step)
	require.ErrorIs(t, err, ErrLost)
	assert.Equal(t, "late", e.from(2)[0].Data, "what is not in it is there")
}

func TestErrors(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, many(100)...)
	object := e.seal()
	e.forget()

	stop := errors.New("enough")
	n := 0
	err := e.logs.LogStream(t.Context(), e.step, func(*model.LogEntry) error { n++; return stop })
	require.Equal(t, stop, err, "as it is, not as of the log")
	require.Equal(t, 1, n)
	// one of the caller that looks as if the object was lost
	require.Equal(t, blob.ErrNotFound, e.logs.LogStream(t.Context(), e.step, func(*model.LogEntry) error { return blob.ErrNotFound }))

	broken := bytes.Repeat([]byte{7}, int(object.Size))
	_, err = e.blobs.Put(t.Context(), object.Key, bytes.NewReader(broken), object.Size, blob.PutOptions{})
	require.NoError(t, err)
	require.ErrorIs(t, e.logs.LogStream(t.Context(), e.step, func(*model.LogEntry) error { return nil }), logchunk.ErrCorrupt)

	away := New(e.inner, e, blob.Unusable(blob.ErrTemporary))
	require.ErrorIs(t, away.LogStream(t.Context(), e.step, func(*model.LogEntry) error { return nil }), blob.ErrTemporary)
	last, err := away.LogLastLine(t.Context(), e.step)
	require.NoError(t, err)
	assert.Equal(t, 99, last, "told without the object")
}

func TestReadsWholeAsItsStore(t *testing.T) {
	assert.True(t, log.ReadsWhole(newEnv(t, "whole").logs))
	assert.False(t, log.ReadsWhole(newEnv(t, "file").logs))
}

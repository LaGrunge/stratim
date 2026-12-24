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

package textfile

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// memory is a source of one content. It counts the bytes read of it and those
// asked for.
type memory struct {
	content []byte
	read    atomic.Int64
	opens   atomic.Int64
	// stall, if set, is waited for by each read, or for its context.
	stall chan struct{}
	// breaks has reads fail after as many bytes.
	breaks int64
}

func (m *memory) ReadRange(ctx context.Context, _ *model.StoredFile, offset, length int64) (io.ReadCloser, error) {
	m.opens.Add(1)
	if m.stall != nil {
		select {
		case <-m.stall:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	part := m.content[offset:]
	if length > 0 {
		part = part[:min(length, int64(len(part)))]
	}
	var r io.Reader = bytes.NewReader(part)
	if m.breaks > 0 {
		r = io.MultiReader(io.LimitReader(r, m.breaks), iotest.ErrReader(io.ErrUnexpectedEOF))
	}
	return io.NopCloser(&countingReader{r, &m.read, ctx}), nil
}

type countingReader struct {
	io.Reader
	n   *atomic.Int64
	ctx context.Context //nolint:containedctx // of the read
}

func (c *countingReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.Reader.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func fileOf(content []byte) (*memory, *model.StoredFile) {
	sum := fmt.Sprintf("%x", sha256.Sum256(content))
	return &memory{content: content}, &model.StoredFile{Key: sum, SHA256: sum, Size: int64(len(content))}
}

func windowOf(t *testing.T, r *Reader, f *model.StoredFile, q explain.WindowQuery) *Window {
	t.Helper()
	w, err := r.Window(t.Context(), "me", f, q)
	require.NoError(t, err)
	assert.True(t, w.Untrusted)
	return w
}

func numbers(w *Window) []int {
	out := []int{}
	for _, l := range w.Lines {
		out = append(out, l.N)
	}
	return out
}

func zipped(t *testing.T, parts ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, p := range parts {
		z := gzip.NewWriter(&b)
		_, err := z.Write([]byte(p))
		require.NoError(t, err)
		require.NoError(t, z.Close())
	}
	return b.Bytes()
}

// numbered has the lines "line 1" to "line n", each filled to width bytes.
func numbered(n, width int) string {
	var b strings.Builder
	for i := range n {
		l := fmt.Sprint("line ", i+1)
		b.WriteString(l + strings.Repeat(" ", max(width-len(l)-1, 0)) + "\n")
	}
	return b.String()
}

func TestSmallFile(t *testing.T) {
	for name, content := range map[string][]byte{
		"plain": []byte("one\n\x1b[31mtwo\x1b[0m\r\nthree <b>\n\nfive"), "gzip": zipped(t, "one\n\x1b[31mtwo\x1b[0m\r\nthr", "", "ee <b>\n\nfive"),
	} {
		t.Run(name, func(t *testing.T) {
			src, f := fileOf(content)
			r := New(src, Options{})
			w := windowOf(t, r, f, explain.WindowQuery{From: 1})
			assert.Equal(t, KindText, w.Kind)
			assert.Equal(t, name == "gzip", w.Gzip)
			require.NotNil(t, w.LineCount)
			assert.Equal(t, 5, *w.LineCount)
			assert.Equal(t, []Line{{N: 1, Text: "one"}, {N: 2, Text: "two"}, {N: 3, Text: "three <b>"}, {N: 4}, {N: 5, Text: "five"}}, w.Lines)
			assert.True(t, w.EOF)
			assert.Zero(t, w.NextFrom)

			w = windowOf(t, r, f, explain.WindowQuery{From: -2})
			assert.Equal(t, []int{4, 5}, numbers(w))
			w = windowOf(t, r, f, explain.WindowQuery{From: -20, Lines: 2})
			assert.Equal(t, []int{1, 2}, numbers(w))
			assert.Equal(t, 3, w.NextFrom)
			assert.Equal(t, explain.StoppedByLines, w.StoppedBy)
			w = windowOf(t, r, f, explain.WindowQuery{AroundLine: -4, Lines: 3})
			assert.Equal(t, []int{1, 2, 3}, numbers(w))
			assert.Equal(t, 2, w.Around)
			w = windowOf(t, r, f, explain.WindowQuery{From: 1, Regex: regexp.MustCompile("^t"), Context: 1})
			assert.Equal(t, []int{1, 2, 3, 4}, numbers(w))
			assert.True(t, w.Lines[1].Match)
			w = windowOf(t, r, f, explain.WindowQuery{From: 9})
			assert.Empty(t, w.Lines)
			assert.True(t, w.EOF)
		})
	}
}

func TestNoLines(t *testing.T) {
	for name, content := range map[string][]byte{"empty": nil, "gzip of nothing": zipped(t, "", "")} {
		src, f := fileOf(content)
		for _, q := range []explain.WindowQuery{{From: 1}, {From: -5}, {AroundLine: 3}, {AroundLine: -3}} {
			w := windowOf(t, New(src, Options{}), f, q)
			assert.Equal(t, KindText, w.Kind, name)
			assert.Empty(t, w.Lines, name)
			assert.True(t, w.EOF, name)
			assert.Equal(t, 0, *w.LineCount, name)
		}
	}
}

func TestBinary(t *testing.T) {
	tar := "a.log" + strings.Repeat("\x00", 100) + "text\n"
	for name, c := range map[string]struct {
		content []byte
		gzip    bool
	}{
		"a core": {[]byte("\x7fELF\x02\x01\x00\x00"), false}, "a tgz": {zipped(t, tar), true}, "starts as a gzip": {[]byte("\x1f\x8bnot at all, a text without a NUL"), false},
	} {
		src, f := fileOf(c.content)
		w := windowOf(t, New(src, Options{}), f, explain.WindowQuery{From: 1})
		assert.Equal(t, &Window{Kind: KindBinary, Gzip: c.gzip, Lines: []Line{}, Untrusted: true}, w, name)
	}
}

// Of a large file only what is asked for is read, from either end, and what was
// read tells where to go on.
func TestLargeFile(t *testing.T) {
	const lines, width = 400_000, 100 // 40 MB
	src, f := fileOf([]byte(numbered(lines, width)))
	r := New(src, Options{Timeout: time.Minute}) // a busy machine takes longer than 10 s to search it
	read := func(q explain.WindowQuery) (*Window, int64) {
		src.read.Store(0)
		w := windowOf(t, r, f, q)
		return w, src.read.Load()
	}
	w, n := read(explain.WindowQuery{From: 1, Lines: 3})
	assert.Equal(t, []int{1, 2, 3}, numbers(w))
	assert.Nil(t, w.LineCount)
	assert.Less(t, n, int64(1<<20))

	w, n = read(explain.WindowQuery{From: -3, Lines: 2})
	assert.Equal(t, []int{-3, -2}, numbers(w))
	assert.Equal(t, "line 399998", strings.TrimSpace(w.Lines[0].Text))
	assert.Equal(t, -1, w.NextFrom)
	assert.Less(t, n, int64(1<<20))
	w, n = read(explain.WindowQuery{From: -50_000, Lines: 1})
	assert.Equal(t, "line 350001", strings.TrimSpace(w.Lines[0].Text))
	assert.Less(t, n, int64(15<<20))
	w, _ = read(explain.WindowQuery{AroundLine: -1000, Lines: 5})
	assert.Equal(t, []int{-1002, -1001, -1000, -999, -998}, numbers(w))
	assert.Equal(t, -1000, w.Around)
	w, _ = read(explain.WindowQuery{From: -1})
	assert.Equal(t, []int{-1}, numbers(w))
	assert.True(t, w.EOF)

	w, n = read(explain.WindowQuery{From: 200_000, Lines: 2})
	assert.Equal(t, []int{200_000, 200_001}, numbers(w))
	assert.Greater(t, n, int64(19<<20))
	_, n = read(explain.WindowQuery{From: 200_001, Lines: 2})
	assert.Less(t, n, int64(3<<20), "it starts near its line")

	// a search to the end counts the lines
	w, _ = read(explain.WindowQuery{From: 1, Grep: "line 39999"})
	assert.Equal(t, []int{39999, 399990, 399991, 399992, 399993, 399994, 399995, 399996, 399997, 399998, 399999}, numbers(w))
	require.NotNil(t, w.LineCount)
	assert.Equal(t, lines, *w.LineCount)
	w, n = read(explain.WindowQuery{From: -2})
	assert.Equal(t, []int{lines - 1, lines}, numbers(w))
	assert.Less(t, n, int64(3<<20))
}

// More lines asked for from the end than there are.
func TestFewLongLines(t *testing.T) {
	long := strings.Repeat("x", 9<<20)
	src, f := fileOf([]byte("first\n" + long + "\n" + long + "\nlast\n"))
	r := New(src, Options{Timeout: time.Minute})
	w := windowOf(t, r, f, explain.WindowQuery{From: -10, MaxBytes: 1000})
	assert.Equal(t, []int{1}, numbers(w), "the next does not fit")
	assert.Equal(t, explain.StoppedByBytes, w.StoppedBy)
	assert.Equal(t, 4, *w.LineCount)
	w = windowOf(t, r, f, explain.WindowQuery{From: w.NextFrom, MaxBytes: 1000})
	assert.Equal(t, []int{2}, numbers(w))
	assert.True(t, w.Lines[0].Cut)
	assert.LessOrEqual(t, len(w.Lines[0].Text), 1000)
	w = windowOf(t, r, f, explain.WindowQuery{From: 3, MaxBytes: explain.MaxWindowBytes})
	assert.Equal(t, []int{3, 4}, numbers(w))
	assert.True(t, w.Lines[0].Cut)
	assert.False(t, w.Lines[1].Cut)
	assert.True(t, w.EOF)
}

func TestNoLineBreak(t *testing.T) {
	for name, content := range map[string]string{"plain": strings.Repeat("{}", 10<<20), "gzip": string(zipped(t, strings.Repeat("{}", 10<<20)))} {
		src, f := fileOf([]byte(content))
		for _, q := range []explain.WindowQuery{{From: 1}, {From: -1}, {AroundLine: 1}} {
			w := windowOf(t, New(src, Options{}), f, q)
			require.Len(t, w.Lines, 1, name)
			assert.Equal(t, 1, max(w.Lines[0].N, -w.Lines[0].N), name)
			assert.True(t, w.Lines[0].Cut, name)
			assert.LessOrEqual(t, len(w.Lines[0].Text), explain.MaxWindowLineBytes, name)
			assert.True(t, w.EOF, name)
		}
	}
}

// What of a gzip can be read is given, and why it is not all.
func TestGzipNotWhole(t *testing.T) {
	text := numbered(1000, 0)
	whole := zipped(t, text)
	broken := bytes.Clone(zipped(t, text, text))
	copy(broken[len(whole):], "garbage")
	for name, c := range map[string]struct {
		content []byte
		opts    Options
		why     string
	}{
		"cut": {whole[:len(whole)/2], Options{}, StoppedByDamaged}, "cut before its sum": {whole[:len(whole)-8], Options{}, StoppedByDamaged},
		"a broken member": {broken, Options{}, StoppedByDamaged}, "too much": {whole, Options{Unpack: 5000}, StoppedByUnpackLimit},
	} {
		t.Run(name, func(t *testing.T) {
			src, f := fileOf(c.content)
			r := New(src, c.opts)
			w := windowOf(t, r, f, explain.WindowQuery{From: 1, Lines: 2})
			assert.Equal(t, []int{1, 2}, numbers(w))
			assert.Equal(t, explain.StoppedByLines, w.StoppedBy)
			w = windowOf(t, r, f, explain.WindowQuery{From: -1})
			require.Len(t, w.Lines, 1)
			last := w.Lines[0].N
			assert.Greater(t, last, 300)
			for _, q := range []explain.WindowQuery{{From: -1}, {From: 1, Grep: "nothing"}, {From: last + 9}, {AroundLine: last}} {
				w = windowOf(t, r, f, q)
				assert.Equal(t, c.why, w.StoppedBy, q)
				assert.False(t, w.EOF)
				assert.Zero(t, w.NextFrom)
				assert.Nil(t, w.LineCount, "not all lines are counted")
			}
		})
	}
}

// A store that fails is no damaged gzip, nor the end of a file.
func TestStoreFails(t *testing.T) {
	for _, content := range [][]byte{[]byte(numbered(100_000, 20)), zipped(t, numbered(100_000, 20))} {
		src, f := fileOf(content)
		r := New(src, Options{})
		for _, breaks := range []int64{5, 9000, 100_000} {
			src.breaks = breaks
			for _, q := range []explain.WindowQuery{{From: 1}, {From: -1}, {From: 90_000}} {
				_, err := r.Window(t.Context(), "me", f, q)
				require.ErrorIs(t, err, io.ErrUnexpectedEOF)
			}
		}
		src.breaks = 0
		assert.Equal(t, 100_000, *windowOf(t, r, f, explain.WindowQuery{From: 1}).LineCount)
	}
}

func TestReadsAreShared(t *testing.T) {
	src, f := fileOf([]byte("one\ntwo\n"))
	src.stall = make(chan struct{})
	r := New(src, Options{})
	started := func(n int64) {
		t.Helper()
		require.Eventually(t, func() bool { return src.opens.Load() == n }, 5*time.Second, time.Millisecond)
	}
	waiting := func(n int) {
		t.Helper()
		require.Eventually(t, func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, of := range r.reads {
				return of.waiting == n
			}
			return n == 0
		}, 5*time.Second, time.Millisecond)
	}
	var wg sync.WaitGroup
	first, leave := context.WithCancelCause(t.Context())
	wg.Go(func() {
		_, err := r.Window(first, "one", f, explain.WindowQuery{From: 1})
		assert.ErrorIs(t, err, context.Canceled)
	})
	started(1)
	for i := range 5 {
		wg.Go(func() {
			w, err := r.Window(t.Context(), fmt.Sprint("other ", i), f, explain.WindowQuery{From: 1})
			if assert.NoError(t, err) {
				assert.Len(t, w.Lines, 2)
			}
		})
	}
	waiting(6)
	leave(nil)
	waiting(5)
	assert.EqualValues(t, 1, src.opens.Load())
	close(src.stall)
	wg.Wait()

	// nobody is left: it ends
	src.stall, r = make(chan struct{}), New(src, Options{})
	src.opens.Store(0)
	alone, leave := context.WithCancelCause(t.Context())
	wg.Go(func() { _, _ = r.Window(alone, "one", f, explain.WindowQuery{From: 1}) })
	started(1)
	leave(nil)
	wg.Wait()
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.all == 0 && len(r.of) == 0 && len(r.reads) == 0
	}, 5*time.Second, time.Millisecond)
}

func TestReadsOfOneAreBounded(t *testing.T) {
	src, f := fileOf([]byte("one\n"))
	src.stall = make(chan struct{})
	r := New(src, Options{})
	var wg sync.WaitGroup
	from := 0
	fill := func(reader string, n int) {
		for range n {
			from++
			q := explain.WindowQuery{From: from}
			wg.Go(func() {
				_, err := r.Window(t.Context(), reader, f, q)
				assert.NoError(t, err)
			})
		}
		require.Eventually(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.of[reader] == n }, 5*time.Second, time.Millisecond)
	}
	refused := func(reader string) {
		t.Helper()
		_, err := r.Window(t.Context(), reader, f, explain.WindowQuery{From: 100})
		assert.ErrorIs(t, err, ErrBusy)
	}
	fill("a", ReadsOfOne)
	refused("a")
	fill("b", ReadsOfOne)
	fill("c", ReadsAtOnce-2*ReadsOfOne)
	refused("d")
	close(src.stall)
	wg.Wait()
	windowOf(t, r, f, explain.WindowQuery{From: 1})
}

// slow gives a few bytes at a time, each a while after the other.
type slow struct{ *memory }

func (s slow) ReadRange(ctx context.Context, f *model.StoredFile, offset, length int64) (io.ReadCloser, error) {
	r, err := s.memory.ReadRange(ctx, f, offset, length)
	return struct {
		io.Reader
		io.Closer
	}{readerFunc(func(p []byte) (int, error) {
		time.Sleep(time.Millisecond)
		return r.Read(p)
	}), r}, err
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A search that takes too long tells how far it came, and a line far away is
// got to in several reads.
func TestTimeout(t *testing.T) {
	src, f := fileOf([]byte(numbered(400_000, 100)))
	r := New(slow{src}, Options{Timeout: 40 * time.Millisecond})
	w := windowOf(t, r, f, explain.WindowQuery{From: 1, Grep: "nothing"})
	assert.Equal(t, explain.StoppedByTime, w.StoppedBy)
	assert.Greater(t, w.NextFrom, 1)
	assert.False(t, w.EOF)

	r = New(slow{src}, Options{Timeout: 40 * time.Millisecond})
	tries := 0
	for {
		tries++
		require.Less(t, tries, 200)
		w, err := r.Window(t.Context(), "me", f, explain.WindowQuery{From: 400_000})
		if err == nil {
			assert.Equal(t, []int{400_000}, numbers(w))
			break
		}
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
	assert.Greater(t, tries, 1)

	// far from the end too, each going on from where the last came to
	r = New(slow{src}, Options{Timeout: 10 * time.Millisecond})
	src.read.Store(0)
	for tries = 1; ; tries++ {
		require.Less(t, tries, 200)
		w, err := r.Window(t.Context(), "me", f, explain.WindowQuery{From: -350_000, Lines: 1})
		if err == nil {
			assert.Equal(t, []int{-350_000}, numbers(w))
			break
		}
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
	assert.Greater(t, tries, 1)
}

func TestLinesFromTheEndAreFoundFromMarks(t *testing.T) {
	src, f := fileOf([]byte(numbered(400_000, 100)))
	r := New(src, Options{})
	windowOf(t, r, f, explain.WindowQuery{From: -390_000, Lines: 1})
	for _, n := range []int{389_999, 200_000, 100_000, 10_001, 5, 1} {
		src.read.Store(0)
		w := windowOf(t, r, f, explain.WindowQuery{From: -n, Lines: 1})
		assert.Equal(t, []int{-n}, numbers(w))
		assert.Equal(t, fmt.Sprint("line ", 400_001-n), strings.TrimSpace(w.Lines[0].Text))
		assert.Less(t, src.read.Load(), int64(10<<20), n)
	}
	w := windowOf(t, r, f, explain.WindowQuery{From: -500_000, Lines: 1})
	assert.Equal(t, []int{1}, numbers(w))
	assert.Equal(t, 400_000, *w.LineCount)
	src.read.Store(0)
	w = windowOf(t, r, f, explain.WindowQuery{From: -3})
	assert.Equal(t, []int{399_998, 399_999, 400_000}, numbers(w))
	assert.Less(t, src.read.Load(), int64(3<<20), "the lines are counted, but it starts near the end")
}

// A search ends in time within a line too, and gives its place to others.
func TestTimeoutWithinALine(t *testing.T) {
	re, err := explain.CompileRegex(`[^b]{0,490}b`, false)
	require.NoError(t, err)
	src, f := fileOf(bytes.Repeat([]byte("a"), 4<<20))
	r := New(src, Options{Timeout: 100 * time.Millisecond})
	start := time.Now()
	_, err = r.Window(t.Context(), "me", f, explain.WindowQuery{From: 1, Regex: re})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Zero(t, r.all)
}

func TestCutLines(t *testing.T) {
	for line, cut := range map[string]bool{
		"ab" + strings.Repeat("😀", 2000):              true,
		strings.Repeat("x", 4096):                     false,
		strings.Repeat("x", 4093) + "…x":              true,
		strings.Repeat("x", 4093) + "…":               false,
		strings.Repeat("  10%\r", 400_000) + "done":   true,
		strings.Repeat("  10%\r", 1000) + "all of it": false,
	} {
		for _, q := range []explain.WindowQuery{{From: 1}, {AroundLine: 1}, {From: 1, Regex: regexp.MustCompile(".")}} {
			src, f := fileOf([]byte(line + "\nlast"))
			w := windowOf(t, New(src, Options{}), f, q)
			require.NotEmpty(t, w.Lines)
			assert.Equal(t, cut, w.Lines[0].Cut, "%.20q", line)
		}
	}
}

func TestIndexMemory(t *testing.T) {
	x := newIndexes(10 * (indexBase + 2*markBytes))
	f := func(i int, size int64) *model.StoredFile { return &model.StoredFile{SHA256: fmt.Sprint(i), Size: size} }
	first := x.of(f(0, 10))
	assert.Same(t, first, x.of(f(0, 10)))
	for i := range 20 {
		x.of(f(i+1, 10))
	}
	assert.Equal(t, 10, x.cache.Len())
	assert.NotSame(t, first, x.of(f(0, 10)))
	x.of(f(100, 100*markEvery))
	assert.Less(t, x.cache.Len(), 5, "by what they take, not by their number")

	big := &index{lines: -1}
	for i := range 5000 {
		big.add(mark{int64(i+1) * markEvery / 2, i + 1})
	}
	assert.Len(t, big.marks, 2500)
	assert.LessOrEqual(t, cap(big.marks)*16, 2500*markBytes)
}

func TestPanicIsAnError(t *testing.T) {
	_, f := fileOf([]byte("x"))
	_, err := New(nil, Options{}).Window(t.Context(), "me", f, explain.WindowQuery{From: 1})
	require.Error(t, err)
	assert.False(t, errors.Is(err, context.Canceled))
}

func TestKeepEnd(t *testing.T) {
	for _, lines := range []int{100, 400_000} {
		src, f := fileOf([]byte(numbered(lines, 100)))
		w := windowOf(t, New(src, Options{}), f, explain.WindowQuery{From: -50, Lines: 50, MaxBytes: 4096, KeepEnd: true})
		require.NotEmpty(t, w.Lines)
		assert.Less(t, len(w.Lines), 50)
		assert.Equal(t, fmt.Sprint("line ", lines), strings.TrimSpace(w.Lines[len(w.Lines)-1].Text))
		assert.True(t, w.EOF)
	}
}

// Pages back join, whatever fits in each, up to the first line.
func TestTo(t *testing.T) {
	for _, lines := range []int{120, 100_000} {
		src, f := fileOf([]byte(numbered(lines, 100)))
		r := New(src, Options{})
		w := windowOf(t, r, f, explain.WindowQuery{From: -50, Lines: 50, MaxBytes: 4096, KeepEnd: true})
		for range 3 {
			first := w.Lines[0]
			w = windowOf(t, r, f, explain.WindowQuery{To: first.N - 1, Lines: 50, MaxBytes: 4096})
			require.NotEmpty(t, w.Lines)
			assert.Less(t, len(w.Lines), 50)
			assert.Equal(t, first.N-1, w.Lines[len(w.Lines)-1].N)
			assert.Equal(t, first.N, w.NextFrom)
			var before, after int
			_, err := fmt.Sscanf(w.Lines[len(w.Lines)-1].Text+" "+first.Text, "line %d line %d", &before, &after)
			require.NoError(t, err)
			assert.Equal(t, after-1, before)
		}
	}

	// few lines before it in a file whose lines are not counted
	src, f := fileOf([]byte(numbered(30, 1<<20)))
	r := New(src, Options{})
	w := windowOf(t, r, f, explain.WindowQuery{To: -28, Lines: 50, MaxBytes: explain.MaxWindowBytes})
	assert.Equal(t, []int{1, 2, 3}, numbers(w), "all of it was read, so they are counted")
	assert.Equal(t, 4, w.NextFrom)
	for _, to := range []int{-31, -500} {
		assert.Empty(t, windowOf(t, r, f, explain.WindowQuery{To: to}).Lines)
	}
}

func TestNotSearched(t *testing.T) {
	long := strings.Repeat("x", 2<<20)
	src, f := fileOf([]byte("needle\n" + long + "needle\nneedle" + long + "\n" + long + "\n"))
	r := New(src, Options{})
	w := windowOf(t, r, f, explain.WindowQuery{From: 1, Grep: "needle"})
	assert.Equal(t, []int{1, 3}, numbers(w))
	assert.Equal(t, 2, w.NotSearched)
	w = windowOf(t, r, f, explain.WindowQuery{From: 1, Grep: "needle", Lines: 1})
	assert.Equal(t, 3, w.NextFrom)
	assert.Equal(t, 1, w.NotSearched, "the third is told of by the next window")
	assert.Equal(t, 1, windowOf(t, r, f, explain.WindowQuery{From: 3, Grep: "needle"}).NotSearched)
	assert.Zero(t, windowOf(t, r, f, explain.WindowQuery{From: 1}).NotSearched)
}

func TestPaths(t *testing.T) {
	src, _ := fileOf(nil)
	paths := []string{"a/one.log", "a/two.LOG", "b"}
	r := New(src, Options{Timeout: 200 * time.Millisecond})
	for want, q := range map[string]explain.WindowQuery{
		"a/one.log": {Grep: "log"}, "a/one.log a/two.LOG": {Grep: "log", IgnoreCase: true}, "b": {Regex: regexp.MustCompile("^.$")}, "a/one.log a/two.LOG b": {},
	} {
		found, err := r.Paths(t.Context(), "me", "1", paths, q)
		require.NoError(t, err)
		assert.Equal(t, want, strings.Join(found, " "))
	}

	// in time, with the slots of the reads of files
	re, err := explain.CompileRegex(`[^b]{0,490}b`, false)
	require.NoError(t, err)
	many := slices.Repeat([]string{strings.Repeat("a", 1000)}, 20_000)
	start := time.Now()
	var wg sync.WaitGroup
	for i := range ReadsOfOne {
		wg.Go(func() {
			_, err := r.Paths(t.Context(), "me", fmt.Sprint(i), many, explain.WindowQuery{Regex: re})
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		})
	}
	require.Eventually(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.of["me"] == ReadsOfOne }, time.Second, time.Millisecond)
	_, err = r.Paths(t.Context(), "me", "another", paths, explain.WindowQuery{Grep: "a"})
	require.ErrorIs(t, err, ErrBusy)
	wg.Wait()
	assert.Less(t, time.Since(start), 5*time.Second)
	_, err = r.Paths(t.Context(), "me", "another", paths, explain.WindowQuery{Grep: "a"})
	require.NoError(t, err)
}

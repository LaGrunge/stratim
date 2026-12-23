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

package logchunk

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const all = math.MaxInt

type lines = []*model.LogEntry

func line(n int, t int64, data string) *model.LogEntry {
	return &model.LogEntry{Line: n, Time: t, Data: []byte(data)}
}

// text makes the lines of a log of these, a second apart.
func text(data ...string) lines {
	log := lines{}
	for i, d := range data {
		log = append(log, line(i, int64(i), d))
	}
	return log
}

// numbered is a log of n lines that do not get small.
func numbered(n int) lines {
	rnd := rand.New(rand.NewPCG(1, 2))
	log := lines{}
	for i := range n {
		log = append(log, line(i, int64(i/7), fmt.Sprintf("line %d %x %x", i, rnd.Uint64(), rnd.Uint64())))
	}
	return log
}

func write(t testing.TB, log lines) ([]byte, Summary) {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for _, entry := range log {
		require.NoError(t, w.Add(entry))
	}
	sum, err := w.Close()
	require.NoError(t, err)
	return buf.Bytes(), sum
}

// object is a source that counts what is read of it.
type object struct {
	b     []byte
	reads int
	bytes int64
}

func (o *object) source(_ context.Context, offset, length int64) (io.ReadCloser, error) {
	o.reads++
	o.bytes += length
	r := io.NewSectionReader(bytes.NewReader(o.b), offset, length)
	return io.NopCloser(r), nil
}

func open(b []byte) (*Reader, error) {
	return Open(context.Background(), (&object{b: b}).source, int64(len(b)))
}

func readLines(r *Reader, from, to int) (lines, error) {
	got := lines{}
	err := r.Lines(context.Background(), from, to, func(entry *model.LogEntry) error {
		e := *entry
		e.Data = bytes.Clone(e.Data)
		got = append(got, &e)
		return nil
	})
	return got, err
}

func readAll(b []byte) (lines, error) {
	r, err := open(b)
	if err != nil {
		return nil, err
	}
	return readLines(r, 0, all)
}

func textOf(log lines) []byte {
	var b []byte
	for _, entry := range log {
		b = append(append(b, entry.Data...), '\n')
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	long := strings.Repeat("0123456789abcdef", chunkText/16)
	tests := map[string]lines{
		"no lines":            {},
		"one empty line":      text(""),
		"only empty lines":    text(make([]string, 300_000)...),
		"empty lines between": text("", "a", "", "", "b", ""),
		"no UTF-8":            text("\xff\xfe\x00", "\x00", "a\xc3", "\r\x1b[31mred\x1b[0m"),
		"a newline within":    text("a\nb", "\n", "\n\n", "c"),
		"as long as a chunk":  text("a", long[:chunkText-1], "b", long, "c"),
		"longer than a chunk": text("a", long+long+long+"!", "", "b"),
		"the longest line":    text("a", strings.Repeat("x", MaxLine), "b"),
		"many chunks":         numbered(30_000),
		"numbers left out":    {line(3, 0, "a"), line(4, 0, "b"), line(900, 1, "c"), line(math.MaxInt, 1, "d")},
		"times that go back":  {line(0, 50, "a"), line(1, -3, "b"), line(2, 70, "c"), line(3, 50, "d")},
		"times of any size":   {line(0, math.MaxInt64, "a"), line(1, math.MinInt64, "b"), line(2, 0, "c")},
		"types of system lines": {
			{Line: 0, Type: model.LogEntryStdout, Data: []byte("out")},
			{Line: 1, Type: model.LogEntryStderr, Data: []byte("err")},
			{Line: 2, Type: model.LogEntryMetadata, Data: []byte("meta")},
			{Line: 3, Type: model.LogEntryProgress, Data: []byte("50%")},
			{Line: 4, Type: model.LogEntryExitCode, Data: []byte("0")},
			{Line: 5, Type: 1 << 40, Data: []byte("of a later version")},
			{Line: 6, Type: -1, Data: []byte("of none")},
		},
	}
	for name, log := range tests {
		t.Run(name, func(t *testing.T) {
			b, sum := write(t, log)
			assert.EqualValues(t, len(b), sum.Size)
			assert.Equal(t, len(log), sum.Lines)
			assert.EqualValues(t, len(textOf(log)), sum.Text)
			assert.True(t, bytes.HasSuffix(b, sum.Catalog))
			last := -1
			if len(log) > 0 {
				last = log[len(log)-1].Line
			}
			assert.Equal(t, last, sum.LastLine)

			r, err := open(b)
			require.NoError(t, err)
			assert.Equal(t, sum, r.Summary())
			got, err := readLines(r, 0, all)
			require.NoError(t, err)
			// Lines ends before the number `to`
			if last == math.MaxInt {
				log = log[:len(log)-1]
			}
			// not ObjectsAreEqual on 16 MiB: its diff would never end
			require.Len(t, got, len(log))
			for i := range log {
				require.True(t, bytes.Equal(log[i].Data, got[i].Data), "line %d", i)
				got[i].Data = log[i].Data
				require.True(t, got[i].Line == log[i].Line && got[i].Time == log[i].Time && got[i].Type == log[i].Type, "line %d", i)
			}
		})
	}
}

// What was written once must be read by all that come after: this object is of
// version 1 and is never written anew.
func TestReadsVersion1(t *testing.T) {
	b, err := hex.DecodeString(version1Object)
	require.NoError(t, err)
	got, err := readAll(b)
	require.NoError(t, err)
	require.Equal(t, version1(), got)
}

// cspell:disable
const version1Object = "" +
	"534c470128b52ffd00000901002b206d616b650a1b5b33316d7265641b5b306d0a0a6f6e650a6d6f726520ff000a28b52ffd" +
	"0000b10000060c000b00020001000101020301000102010001060128b52ffda0e19304009c00005030313233343536373839" +
	"01540a0334f3ff0d5c0000000154001134fdff010002650000080a0154001133dd93ffff0128b52ffd0000410000e0a71200" +
	"0001000128b52ffd400088009d0200b2830a10a0090007ca4ccb6e4a9df31d2064560153a6d8b66ddbfeff5f555525499254" +
	"1083106c35053092030931a800be0e90d3d2011002c703ddadbb26251109c223878d18d8225cb146399810a19bfac80728b5" +
	"2ffd0000c50000700607010002780001013200320401031002110dcaa1b10128b52ffd00007101002a1f2116040005000103" +
	"1aceb8fa3c11e1a71208010100b20100003509ee395e2188036e330132026d0018dc24fe370000002e00000063e01037534c" +
	"4501"

// cspell:enable

func version1() lines {
	log := lines{
		{Line: 0, Time: 0, Data: []byte("+ make")},
		{Line: 1, Time: 1, Type: model.LogEntryStderr, Data: []byte("\x1b[31mred\x1b[0m")},
		{Line: 2, Time: 1, Data: []byte{}},
		{Line: 5, Time: 0, Type: model.LogEntryMetadata, Data: []byte("one\nmore \xff\x00")},
		{Line: 6, Time: 90, Data: bytes.Repeat([]byte("0123456789"), 30_000)},
	}
	for i := range 50 {
		log = append(log, line(7+i, int64(91+i), fmt.Sprintf("line %d", i)))
	}
	return append(log, &model.LogEntry{Line: 57, Time: 200, Type: model.LogEntryExitCode, Data: []byte("0")})
}

func TestFlags(t *testing.T) {
	flags := func(log lines) Flags {
		b, _ := write(t, log)
		r, err := open(b)
		require.NoError(t, err)
		return r.chunks[0].flags
	}
	assert.Zero(t, flags(text("a", "b")))
	assert.Equal(t, HasEscape, flags(text("a", "\x1b[1mb")))
	assert.Equal(t, HasNewline, flags(text("a\nb", "c")))
	assert.Equal(t, HasEscape|HasNewline, flags(text("a\nb", "\x1b")))
}

// The agent cuts lines at MaxLogLineLength, then puts 8 stars in the place of
// secrets of 4 bytes and more: a step never has a line that is too long.
func TestLongestLineOfAnAgentFits(t *testing.T) {
	assert.Greater(t, MaxLine, 4*pipeline.MaxLogLineLength)
}

func TestWriterRefuses(t *testing.T) {
	for name, tt := range map[string]struct {
		log  lines
		want error
	}{
		"a line that is too long": {text("a", strings.Repeat("x", MaxLine+1)), ErrTooLarge},
		"a number twice":          {lines{line(0, 0, "a"), line(0, 0, "a")}, ErrOrder},
		"a number below":          {lines{line(5, 0, "a"), line(4, 0, "b")}, ErrOrder},
		"a number below 0":        {lines{line(-1, 0, "a")}, ErrOrder},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewWriter(&buf)
			var err error
			for _, entry := range tt.log {
				err = w.Add(entry)
			}
			require.ErrorIs(t, err, tt.want)
			// it stays so, and what was written is no log
			require.ErrorIs(t, w.Add(line(100, 0, "b")), tt.want)
			_, err = w.Close()
			require.ErrorIs(t, err, tt.want)
			_, err = readAll(buf.Bytes())
			require.ErrorIs(t, err, ErrCorrupt)
		})
	}
	t.Run("a catalog that is too large", func(t *testing.T) {
		_, err := appendFooter(nil, make([]chunk, maxCatalog/8))
		require.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("anything after Close", func(t *testing.T) {
		w := NewWriter(io.Discard)
		_, err := w.Close()
		require.NoError(t, err)
		require.Error(t, w.Add(line(0, 0, "a")))
		_, err = w.Close()
		require.Error(t, err)
	})
}

type full struct{ left int }

var errFull = errors.New("full")

func (f *full) Write(p []byte) (int, error) {
	if f.left -= len(p); f.left < 0 {
		return 0, errFull
	}
	return len(p), nil
}

func TestWriterTellsAFailedWrite(t *testing.T) {
	log := numbered(20_000)
	_, sum := write(t, log)
	for _, room := range []int{0, 1000, int(sum.Size) / 2, int(sum.Size) - 1} {
		w := NewWriter(&full{left: room})
		for _, entry := range log {
			_ = w.Add(entry)
		}
		_, err := w.Close()
		require.ErrorIs(t, err, errFull)
	}
}

func TestLinesOfARange(t *testing.T) {
	log := numbered(30_000)
	for i, entry := range log {
		entry.Line = i * 2 // each other number is left out
	}
	b, sum := write(t, log)
	require.Greater(t, sum.Chunks, 5)
	o := &object{b: b}
	r, err := OpenCatalog(o.source, sum.Size, sum.Catalog)
	require.NoError(t, err)
	require.Zero(t, o.reads, "the catalog is there")

	ranges := [][2]int{{0, 0}, {0, 1}, {1, 2}, {1, 3}, {-5, 7}, {59_990, all}, {59_998, 59_999}, {60_000, all}, {9, 3}}
	for _, c := range r.chunks {
		ranges = append(ranges, [2]int{c.first, c.last + 1}, [2]int{c.last, c.last + 3}, [2]int{c.first - 1, c.first + 1})
	}
	for _, q := range ranges {
		want := lines{}
		for _, entry := range log {
			if entry.Line >= q[0] && entry.Line < q[1] {
				want = append(want, entry)
			}
		}
		o.reads, o.bytes = 0, 0
		got, err := readLines(r, q[0], q[1])
		require.NoError(t, err)
		require.Equal(t, want, got, q)
		require.LessOrEqual(t, o.reads, 1)
		if len(want) <= 3 {
			require.Less(t, o.bytes, 2*sum.Size/int64(sum.Chunks)+100_000, "only the chunks they are in")
		}
	}

	stop := errors.New("enough")
	n := 0
	err = r.Lines(t.Context(), 0, all, func(*model.LogEntry) error {
		n++
		return stop
	})
	require.ErrorIs(t, err, stop)
	require.Equal(t, 1, n)
}

func TestLineAt(t *testing.T) {
	log := numbered(30_000)
	log[4000].Time = 9000 // one that is far ahead
	b, _ := write(t, log)
	r, err := open(b)
	require.NoError(t, err)
	for _, at := range []int64{-1, 0, 1, 500, 571, 572, 2000, 4285, 9000, 9001} {
		want := -1
		for _, entry := range log {
			if entry.Time >= at {
				want = entry.Line
				break
			}
		}
		got, err := r.LineAt(t.Context(), at)
		require.NoError(t, err)
		require.Equal(t, want, got, "at %d", at)
	}
}

func TestText(t *testing.T) {
	log := append(numbered(20_000), line(20_000, 0, "\xff\n\x00"), line(20_001, 0, ""))
	b, sum := write(t, log)
	r, err := open(b)
	require.NoError(t, err)
	want := textOf(log)
	size := int64(len(want))
	for _, q := range [][2]int64{
		{0, size},
		{0, 0},
		{0, 1},
		{size - 1, 1},
		{size - 1, 50},
		{size, 5},
		{size + 9, 5},
		{0, math.MaxInt64},
		{17, math.MaxInt64},
		{chunkText - 5, 10},
		{chunkText - 100, 3 * chunkText},
		{size / 2, 1000},
	} {
		var got bytes.Buffer
		require.NoError(t, r.Text(t.Context(), &got, q[0], q[1]))
		from := min(q[0], size)
		require.True(t, bytes.Equal(want[from:from+min(q[1], size-from)], got.Bytes()), q)
	}
	require.EqualValues(t, size, sum.Text)
	require.ErrorIs(t, r.Text(t.Context(), io.Discard, -1, 5), blob.ErrInvalid)
	require.ErrorIs(t, r.Text(t.Context(), io.Discard, 0, -1), blob.ErrInvalid)
	require.ErrorIs(t, r.Text(t.Context(), &full{}, 0, 5), errFull)
}

// Wherever an object is cut or one of its bits is another, that is told, and
// the lines before are those written.
func TestDamageIsTold(t *testing.T) {
	log := text("first", "", strings.Repeat("0123456789", 30_000), "\x1b[1mlast\x1b[0m", "one\nmore")
	b, sum := write(t, log)
	require.Greater(t, sum.Chunks, 1)
	require.Less(t, len(b), 2000)

	told := func(b []byte, what string, at int) {
		t.Helper()
		r, err := open(b)
		if err == nil {
			var got lines
			got, err = readLines(r, 0, all)
			require.LessOrEqual(t, len(got), len(log))
			require.Equal(t, log[:len(got)], got)
		}
		require.Error(t, err, "%s at %d", what, at)
		require.True(t, errors.Is(err, ErrCorrupt) || errors.Is(err, ErrVersion), "%s at %d: %v", what, at, err)
	}
	for i := range b {
		told(b[:i], "cut", i)
		told(b[i+1:], "begins late", i)
		told(append(bytes.Clone(b[:i]), b[i+1:]...), "a byte is missing", i)
		for bit := range 8 {
			other := bytes.Clone(b)
			other[i] ^= 1 << bit
			told(other, "another bit", i)
		}
	}
	told(append(bytes.Clone(b), 0), "a byte more", len(b))
	told(append(bytes.Clone(b), b...), "twice", len(b))

	// the catalog was kept elsewhere, and the object is cut or is another
	for _, other := range [][]byte{b[:len(b)/2], b[:5], {}, bytes.Repeat([]byte{1}, len(b))} {
		r, err := OpenCatalog((&object{b: other}).source, sum.Size, sum.Catalog)
		require.NoError(t, err)
		_, err = readLines(r, 0, all)
		require.ErrorIs(t, err, ErrCorrupt)
	}
	_, err := OpenCatalog(nil, sum.Size-1, sum.Catalog)
	require.ErrorIs(t, err, ErrCorrupt)
	_, err = OpenCatalog(nil, sum.Size, sum.Catalog[1:])
	require.ErrorIs(t, err, ErrCorrupt)
	_, err = OpenCatalog(nil, sum.Size, nil)
	require.ErrorIs(t, err, ErrCorrupt)
}

// An object may be made to look right and to be large: its checksums are, its
// sizes are not. What is allocated is bounded by the limits, whatever it says.
func TestAnObjectThatPretends(t *testing.T) {
	bomb := encoder().EncodeAll(make([]byte, 64<<20), nil)
	columns := encoder().EncodeAll([]byte{0, 0, 0, 1, 0, 1}, nil)
	object := func(c chunk) []byte {
		body := append(append([]byte(head), bomb...), columns...)
		c.textZ, c.columnsZ = len(bomb), len(columns)
		c.crc = crc32.Checksum(body[len(head):], castagnoli)
		b, err := appendFooter(body, []chunk{c})
		require.NoError(t, err)
		return b
	}
	footer := func(packed, size uint32) []byte {
		b := append([]byte(head), bomb...)
		b = binary.LittleEndian.AppendUint32(b, packed)
		b = binary.LittleEndian.AppendUint32(b, size)
		b = binary.LittleEndian.AppendUint32(b, crc32.Checksum(b[len(head):], castagnoli))
		return append(b, tailMark+"\x01"...)
	}
	catalog := uint32(len(bomb))
	for name, tt := range map[string]struct {
		b    []byte
		most uint64
	}{
		"a text that unpacks to more":      {object(chunk{text: 100_000, columns: 6, lines: 1}), 4 << 20},
		"a line of the longest":            {object(chunk{text: MaxLine + 1, columns: 6, lines: 1}), 20 << 20},
		"a line longer than any":           {object(chunk{text: MaxLine + 2, columns: 6, lines: 1}), 4 << 20},
		"several lines longer than any":    {object(chunk{text: maxText + 1, columns: 6, lines: 2, last: 1}), 4 << 20},
		"more lines than text":             {object(chunk{text: 5, columns: 6, lines: 6, last: 5}), 4 << 20},
		"a catalog that unpacks to more":   {footer(catalog, maxCatalog), 12 << 20},
		"a catalog larger than any":        {footer(catalog, maxCatalog+1), 4 << 20},
		"a catalog of 4 GiB":               {footer(math.MaxUint32, math.MaxUint32), 4 << 20},
		"a catalog larger than its object": {footer(maxCatalog, maxCatalog), 4 << 20},
	} {
		t.Run(name, func(t *testing.T) {
			_, _ = readAll(tt.b) // the coders have their buffers
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := readAll(tt.b)
			runtime.ReadMemStats(&after)
			require.ErrorIs(t, err, ErrCorrupt)
			require.Less(t, after.TotalAlloc-before.TotalAlloc, tt.most)
		})
	}
}

func TestAnotherVersion(t *testing.T) {
	b, _ := write(t, text("a"))
	b[len(b)-1] = 2
	_, err := open(b)
	require.ErrorIs(t, err, ErrVersion)
	require.NotErrorIs(t, err, ErrCorrupt)
}

// A store that fails is not taken for a log that is damaged.
func TestAFailedReadIsNoDamage(t *testing.T) {
	b, sum := write(t, numbered(20_000))
	lost := errors.New("connection lost")
	source := func(_ context.Context, offset, length int64) (io.ReadCloser, error) {
		part := io.NewSectionReader(bytes.NewReader(b), offset, length/2)
		return io.NopCloser(io.MultiReader(part, failing{lost})), nil
	}
	_, err := Open(t.Context(), source, sum.Size)
	require.ErrorIs(t, err, lost)
	r, err := OpenCatalog(source, sum.Size, sum.Catalog)
	require.NoError(t, err)
	_, err = readLines(r, 0, all)
	require.ErrorIs(t, err, lost)
	require.NotErrorIs(t, err, ErrCorrupt)

	r, err = open(b)
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	n := 0
	err = r.Lines(ctx, 0, all, func(*model.LogEntry) error {
		n++
		cancel(nil)
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Less(t, n, 20_000)
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// A catalog larger than what is read of the end at once.
func TestALargeCatalog(t *testing.T) {
	one := chunk{text: 2, lines: 1, textZ: 11, columnsZ: 11, columns: 6}
	size := int64(len(head))
	var chunks []chunk
	rnd := rand.New(rand.NewPCG(3, 4))
	for i := range 20_000 {
		one.first, one.last, one.crc = i, i, rnd.Uint32()
		chunks = append(chunks, one)
		size += int64(one.size())
	}
	footer, err := appendFooter(nil, chunks)
	require.NoError(t, err)
	require.Greater(t, len(footer), 2*endRead)
	o := &object{b: append(append([]byte(head), make([]byte, size-int64(len(head)))...), footer...)}
	r, err := Open(t.Context(), o.source, int64(len(o.b)))
	require.NoError(t, err)
	require.Equal(t, 2, o.reads)
	require.EqualValues(t, len(footer), o.bytes)
	require.Equal(t, 20_000, r.Summary().Lines)
}

// Sealing and reading have a chunk or two in memory, however long the log is.
func TestMemoryDoesNotGrow(t *testing.T) {
	alive := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	part := numbered(20_000)
	write(t, part) // the coders have their buffers
	before := alive()

	object, err := os.Create(filepath.Join(t.TempDir(), "log"))
	require.NoError(t, err)
	defer object.Close()
	w := NewWriter(object)
	n := 0
	for range 25 {
		for _, entry := range part {
			require.NoError(t, w.Add(&model.LogEntry{Line: n, Data: entry.Data}))
			n++
		}
	}
	require.Less(t, alive(), before+4<<20)
	sum, err := w.Close()
	require.NoError(t, err)
	require.Greater(t, sum.Text, int64(20<<20))

	r, err := Open(t.Context(), func(_ context.Context, offset, length int64) (io.ReadCloser, error) {
		return io.NopCloser(io.NewSectionReader(object, offset, length)), nil
	}, sum.Size)
	require.NoError(t, err)
	got := 0
	require.NoError(t, r.Lines(t.Context(), 0, all, func(*model.LogEntry) error {
		if got++; got%200_000 == 0 {
			require.Less(t, alive(), before+4<<20)
		}
		return nil
	}))
	require.Equal(t, n, got)
}

func TestFromBlob(t *testing.T) {
	store, err := file.New(t.TempDir())
	require.NoError(t, err)
	defer store.Close()
	ctx := t.Context()
	log := numbered(20_000)

	// sealed as a stream of a size not known before
	pr, pw := io.Pipe()
	sums := make(chan Summary, 1)
	go func() {
		w := NewWriter(pw)
		for _, entry := range log {
			_ = w.Add(entry)
		}
		sum, err := w.Close()
		sums <- sum
		pw.CloseWithError(err)
	}()
	written, err := store.Put(ctx, "logs/a", pr, blob.SizeUnknown, blob.PutOptions{})
	require.NoError(t, err)
	sum := <-sums
	require.Equal(t, sum.Size, written.Size)

	r, err := Open(ctx, FromBlob(store, "logs/a"), written.Size)
	require.NoError(t, err)
	got, err := readLines(r, 15_000, 15_100)
	require.NoError(t, err)
	require.Equal(t, log[15_000:15_100], got)

	_, err = Open(ctx, FromBlob(store, "logs/a"), written.Size+endRead+5)
	require.ErrorIs(t, err, ErrCorrupt)
	_, err = Open(ctx, FromBlob(store, "logs/b"), written.Size)
	require.ErrorIs(t, err, blob.ErrNotFound)
}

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

// object is a source that counts what is asked of it, and what of that was not
// closed.
type object struct {
	b     []byte
	reads int
	bytes int64
	open  int
}

type body struct {
	io.Reader
	of     *object
	closed bool
}

func (b *body) Close() error {
	if !b.closed {
		b.of.open--
	}
	b.closed = true
	return nil
}

func (o *object) source(_ context.Context, offset, length int64) (io.ReadCloser, error) {
	o.reads++
	o.bytes += length
	o.open++
	return &body{Reader: io.NewSectionReader(bytes.NewReader(o.b), offset, length), of: o}, nil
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
		"numbers left out":    {line(3, 0, "a"), line(4, 0, "b"), line(900, 1, "c"), line(math.MaxInt-1, 1, "d")},
		"times that go back":  {line(0, 50, "a"), line(1, -3, "b"), line(2, 70, "c"), line(3, 50, "d")},
		"times above 0":       {line(0, 40, "a"), line(1, 41, long), line(2, 45, long)},
		"times below 0":       {line(0, -40, "a"), line(1, -41, long), line(2, -45, long)},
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
			least, most := int64(0), int64(0)
			for i, entry := range log {
				if i == 0 {
					least, most = entry.Time, entry.Time
				}
				least, most = min(least, entry.Time), max(most, entry.Time)
			}
			assert.Equal(t, least, sum.MinTime)
			assert.Equal(t, most, sum.MaxTime)

			r, err := open(b)
			require.NoError(t, err)
			assert.Equal(t, sum, r.Summary())
			got, err := readLines(r, 0, all)
			require.NoError(t, err)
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
	"534c470128b52ffd04000901002b206d616b650a1b5b33316d7265641b5b306d0a0a6f6e650a6d6f726520ff000ad02636ca" +
	"28b52ffd0400b10000060c000b0002000100010102030100010201000106011bb7bf1c28b52ffda4e19304009c0000503031" +
	"323334353637383901540a0334f3ff0d5c0000000154001134fdff010002650000080a0154001133dd93ffff014f51f3a728" +
	"b52ffd0400410000e0a7120000010001d9e6989d28b52ffd440088009d0200b2830a10a0090007ca4ccb6e4a9df31d206456" +
	"0153a6d8b66ddbfeff5f5555254992541083106c35053092030931a800be0e90d3d2011002c703ddadbb26251109c223878d" +
	"18d8225cb146399810a19bfac80750abaa0e28b52ffd0400c50000700607010002780001013200320401031002110dcaa1b1" +
	"01731b7b1828b52ffd04007101002e232116040005000103a8a553b54015e1a71208010100b2010000e21cdb53622588036e" +
	"330132026d0056592ccaa6ac16333b0000002e000000534c4501ad4d3ca2"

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

	// each chunk has its own
	long := strings.Repeat("x", chunkText)
	b, _ := write(t, text("\x1b"+long, long, "\n"+long, long))
	r, err := open(b)
	require.NoError(t, err)
	var got []Flags
	for _, c := range r.chunks {
		got = append(got, c.flags)
	}
	assert.Equal(t, []Flags{HasEscape, 0, HasNewline, 0}, got)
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
		"a line that is too long":  {text("a", strings.Repeat("x", MaxLine+1)), ErrTooLarge},
		"the last number there is": {lines{line(0, 0, "a"), line(math.MaxInt, 0, "a")}, ErrTooLarge},
		"a number twice":           {lines{line(0, 0, "a"), line(0, 0, "a")}, ErrOrder},
		"a number below":           {lines{line(5, 0, "a"), line(4, 0, "b")}, ErrOrder},
		"a number below 0":         {lines{line(-1, 0, "a")}, ErrOrder},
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

// Who reads on until it has enough does not ask for all there is, and has no read
// open meanwhile, however long it takes.
func TestReadsByAFewChunks(t *testing.T) {
	log := numbered(200_000)
	b, sum := write(t, log)
	require.Greater(t, sum.Size, int64(12*firstRead))
	o := &object{b: b}
	r, err := OpenCatalog(o.source, sum.Size, sum.Catalog)
	require.NoError(t, err)

	stop := errors.New("enough")
	require.ErrorIs(t, r.Lines(t.Context(), 100_000, all, func(*model.LogEntry) error { return stop }), stop)
	require.Equal(t, 1, o.reads)
	require.LessOrEqual(t, o.bytes, int64(firstRead))

	o.reads, o.bytes = 0, 0
	n := 0
	require.NoError(t, r.Lines(t.Context(), 0, all, func(*model.LogEntry) error {
		if o.open != 0 {
			return errors.New("a read is open")
		}
		n++
		return nil
	}))
	require.Equal(t, len(log), n)
	require.Equal(t, sum.Size-int64(len(sum.Catalog)), o.bytes, "each once")
	require.LessOrEqual(t, o.reads, 7, "more with each read")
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

// one is an object of one chunk, whose checksums are right whatever it is.
func one(t *testing.T, text, columns []byte, change func(c *chunk)) []byte {
	t.Helper()
	b := encoder().EncodeAll(text, []byte(head))
	c := chunk{textZ: len(b) - len(head), text: len(text), columns: len(columns), lines: 3, first: 5, last: 9, minTime: 10, maxTime: 30, flags: HasEscape}
	b = encoder().EncodeAll(columns, b)
	c.columnsZ = len(b) - len(head) - c.textZ
	c.crc = crc32.Checksum(b[len(head):], castagnoli)
	if change != nil {
		change(&c)
	}
	b, err := appendFooter(b, []chunk{c})
	require.NoError(t, err)
	return b
}

// One thing that is wrong at a time, with checksums that are right: what is
// told of a chunk is what it has.
func TestWhatDoesNotAgreeIsDamage(t *testing.T) {
	text := []byte("a\n\x1bbc\n\n")
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	var (
		lengths = []byte{1, 3, 0}
		times   = []byte{20, 20, 39} // zigzag: 10 more, 10 more, 20 less
		numbers = []byte{0, 1, 1, 1, 3, 1}
		types   = []byte{0, 3}
		columns = join(lengths, times, numbers, types)
	)
	got, err := readAll(one(t, text, columns, nil))
	require.NoError(t, err)
	require.Equal(t, lines{line(5, 20, "a"), line(6, 30, "\x1bbc"), line(9, 10, "")}, got)

	for name, change := range map[string]func(c *chunk){
		"a smaller text packed":     func(c *chunk) { c.textZ-- },
		"a larger text packed":      func(c *chunk) { c.textZ++ },
		"the parts split elsewhere": func(c *chunk) { c.textZ--; c.columnsZ++ },
		"smaller columns packed":    func(c *chunk) { c.columnsZ-- },
		"larger columns packed":     func(c *chunk) { c.columnsZ++ },
		"a shorter text":            func(c *chunk) { c.text-- },
		"a longer text":             func(c *chunk) { c.text++ },
		"shorter columns":           func(c *chunk) { c.columns-- },
		"longer columns":            func(c *chunk) { c.columns++ },
		"no lines":                  func(c *chunk) { c.lines = 0 },
		"a line less":               func(c *chunk) { c.lines-- },
		"a line more":               func(c *chunk) { c.lines++ },
		"the first line before":     func(c *chunk) { c.first-- },
		"the first line after":      func(c *chunk) { c.first++ },
		"the last line before":      func(c *chunk) { c.last-- },
		"the last line after":       func(c *chunk) { c.last++ },
		"no number after the last":  func(c *chunk) { c.last = math.MaxInt },
		"an earlier least time":     func(c *chunk) { c.minTime-- },
		"a later least time":        func(c *chunk) { c.minTime++ },
		"an earlier greatest time":  func(c *chunk) { c.maxTime-- },
		"a later greatest time":     func(c *chunk) { c.maxTime++ },
		"no ESC told":               func(c *chunk) { c.flags = 0 },
		"a newline told":            func(c *chunk) { c.flags |= HasNewline },
		"a flag of no version":      func(c *chunk) { c.flags |= 1 << 7 },
		"another checksum":          func(c *chunk) { c.crc++ },
	} {
		_, err := readAll(one(t, text, columns, change))
		require.ErrorIs(t, err, ErrCorrupt, name)
	}
	for name, columns := range map[string][]byte{
		"a shorter line":             join([]byte{0, 3, 0}, times, numbers, types),
		"a longer line":              join([]byte{2, 3, 0}, times, numbers, types),
		"a line over the next one":   join([]byte{5, 0, 0}, times, numbers, types),
		"a line past the text":       join([]byte{1, 3, 1}, times, numbers, types),
		"a time before the least":    join(lengths, []byte{20, 20, 41}, numbers, types),
		"a time after the greatest":  join(lengths, []byte{20, 22, 41}, numbers, types),
		"the first number again":     join(lengths, times, []byte{1, 1, 0, 1, 3, 1}, types),
		"a number twice":             join(lengths, times, []byte{0, 2, 4, 1}, types),
		"a number past the last":     join(lengths, times, []byte{0, 1, 1, 1, 4, 1}, types),
		"numbers of fewer lines":     join(lengths, times, []byte{0, 1, 1, 1}, types),
		"numbers of more lines":      join(lengths, times, []byte{0, 1, 1, 1, 3, 2}, types),
		"a run of none":              join(lengths, times, []byte{0, 1, 1, 1, 3, 0, 3, 1}, types),
		"types of fewer lines":       join(lengths, times, numbers, []byte{0, 2}),
		"types of more lines":        join(lengths, times, numbers, []byte{0, 4}),
		"no types":                   join(lengths, times, numbers),
		"something after the types":  join(columns, []byte{0}),
		"a number that does not end": join(lengths, times, numbers, []byte{0, 0x83}),
		"nothing":                    {},
	} {
		_, err := readAll(one(t, text, columns, nil))
		require.ErrorIs(t, err, ErrCorrupt, name)
	}

	// the checksum of the chunk is of what is packed: that it unpacks to what was
	// written only the one of zstd tells
	b := one(t, []byte("a\n\x1bbc\n\n"), columns, nil)
	at := bytes.Index(b, []byte("bc"))
	require.Positive(t, at, "not packed, as it is short")
	b[at]++
	r, err := open(b)
	require.NoError(t, err)
	c := r.chunks[0]
	b = b[:len(head)+c.size()]
	c.crc = crc32.Checksum(b[len(head):], castagnoli)
	b, err = appendFooter(b, []chunk{c})
	require.NoError(t, err)
	_, err = readAll(b)
	require.ErrorIs(t, err, ErrCorrupt)
}

func TestHeadOfALogOfNoLines(t *testing.T) {
	b, _ := write(t, nil)
	_, err := open(b)
	require.NoError(t, err)
	b[0]++
	_, err = open(b)
	require.ErrorIs(t, err, ErrCorrupt)
}

// Whatever a read comes to, what it opened is closed.
func TestSourceIsClosed(t *testing.T) {
	b, sum := write(t, numbered(20_000))
	broken := bytes.Clone(b)
	broken[len(b)/2]++
	stop := errors.New("enough")
	for name, tt := range map[string]struct {
		b    []byte
		fn   func(cancel context.CancelCauseFunc) error
		want error
	}{
		"to the end":  {b, func(context.CancelCauseFunc) error { return nil }, nil},
		"broken":      {broken, func(context.CancelCauseFunc) error { return nil }, ErrCorrupt},
		"cut":         {b[:len(b)/2], func(context.CancelCauseFunc) error { return nil }, ErrCorrupt},
		"stopped":     {b, func(context.CancelCauseFunc) error { return stop }, stop},
		"canceled":    {b, func(cancel context.CancelCauseFunc) error { cancel(nil); return nil }, context.Canceled},
		"another one": {bytes.Repeat([]byte{1}, len(b)), func(context.CancelCauseFunc) error { return nil }, ErrCorrupt},
	} {
		t.Run(name, func(t *testing.T) {
			o := &object{b: tt.b}
			_, _ = Open(t.Context(), o.source, sum.Size)
			require.Positive(t, o.reads)
			require.Zero(t, o.open)
			r, err := OpenCatalog(o.source, sum.Size, sum.Catalog)
			require.NoError(t, err)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			err = r.Lines(ctx, 0, all, func(*model.LogEntry) error { return tt.fn(cancel) })
			if tt.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.want)
			}
			require.Zero(t, o.open)
		})
	}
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
		b = append(b, tailMark+"\x01"...)
		return binary.LittleEndian.AppendUint32(b, crc32.Checksum(b[len(head):], castagnoli))
	}
	catalog := uint32(len(bomb))
	many := func(c chunk) []byte {
		chunks := make([]chunk, 500_000)
		for i := range chunks {
			c.first, c.last = i, i
			chunks[i] = c
		}
		b, err := appendFooter([]byte(head), chunks)
		require.NoError(t, err)
		return b
	}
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
		"chunks of no size":                {many(chunk{text: 1, columns: 6, lines: 1}), 12 << 20},
		"more chunks than there is room":   {many(chunk{text: 1, columns: 6, lines: 1, textZ: 9, columnsZ: 9}), 12 << 20},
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
	b, sum := write(t, text("a"))
	b[len(b)-5] = 2
	_, err := open(b)
	require.ErrorIs(t, err, ErrCorrupt, "a bit that is another is no version")
	footer := b[len(b)-len(sum.Catalog):]
	binary.LittleEndian.PutUint32(footer[len(footer)-4:], crc32.Checksum(footer[:len(footer)-4], castagnoli))
	_, err = open(b)
	require.ErrorIs(t, err, ErrVersion)
	require.NotErrorIs(t, err, ErrCorrupt)
}

// A store that fails is not taken for a log that is damaged.
func TestAFailedReadIsNoDamage(t *testing.T) {
	b, sum := write(t, numbered(20_000))
	for _, lost := range []error{
		errors.New("connection lost"),
		// as net/http tells of a body that is shorter than it should be
		io.ErrUnexpectedEOF,
		fmt.Errorf("%w: %w", blob.ErrTemporary, io.ErrUnexpectedEOF),
	} {
		source := func(_ context.Context, offset, length int64) (io.ReadCloser, error) {
			part := io.NewSectionReader(bytes.NewReader(b), offset, length/2)
			return io.NopCloser(io.MultiReader(part, failing{lost})), nil
		}
		_, err := Open(t.Context(), source, sum.Size)
		require.ErrorIs(t, err, lost)
		require.NotErrorIs(t, err, ErrCorrupt)
		r, err := OpenCatalog(source, sum.Size, sum.Catalog)
		require.NoError(t, err)
		_, err = readLines(r, 0, all)
		require.ErrorIs(t, err, lost)
		require.NotErrorIs(t, err, ErrCorrupt)
	}

	r, err := open(b)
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

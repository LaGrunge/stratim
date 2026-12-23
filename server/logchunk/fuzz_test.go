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
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func logs() map[string]lines {
	return map[string]lines{
		"none":  {},
		"small": text("first", "", "\xff\x00", "one\nmore", "\x1b[1mlast\x1b[0m"),
		"gaps":  {line(3, 9, "a"), {Line: 7, Time: -2, Type: 2, Data: []byte("b")}, line(math.MaxInt-1, 5, "")},
		"long":  text("a", string(bytes.Repeat([]byte("0123456789"), 60_000)), "b"),
	}
}

// Whatever the object is, it is a log or is told to be none, and one that is
// read is written again with the same lines.
func FuzzOpen(f *testing.F) {
	for _, log := range logs() {
		b, _ := write(f, log)
		f.Add(b)
	}
	v1, err := hex.DecodeString(version1Object)
	require.NoError(f, err)
	f.Add(v1)
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := open(b)
		if err != nil {
			require.True(t, errors.Is(err, ErrCorrupt) || errors.Is(err, ErrVersion), err)
			return
		}
		var got lines
		got, err = readLines(r, 0, all)
		if err != nil {
			require.ErrorIs(t, err, ErrCorrupt)
			return
		}
		require.Len(t, textOf(got), int(r.Summary().Text))
		again, _ := write(t, got)
		same, err := readAll(again)
		require.NoError(t, err)
		require.Equal(t, got, same)
	})
}

// The checksums keep FuzzOpen from what is behind them: here is a catalog
// whose checksum is right.
func FuzzCatalog(f *testing.F) {
	for _, log := range logs() {
		b, sum := write(f, log)
		size := int(binary.LittleEndian.Uint32(sum.Catalog[len(sum.Catalog)-tailSize+4:]))
		catalog, err := unpack(sum.Catalog[:len(sum.Catalog)-tailSize], nil, size)
		require.NoError(f, err)
		require.NotEmpty(f, b)
		f.Add(catalog, sum.Size-int64(len(sum.Catalog)))
	}
	f.Fuzz(func(t *testing.T, b []byte, end int64) {
		chunks, err := readCatalog(b, end)
		if err != nil {
			require.ErrorIs(t, err, ErrCorrupt)
			return
		}
		at, last := int64(len(head)), -1
		for _, c := range chunks {
			require.Equal(t, at, c.offset)
			require.Greater(t, c.first, last)
			require.GreaterOrEqual(t, c.last, c.first)
			require.LessOrEqual(t, c.minTime, c.maxTime)
			require.LessOrEqual(t, c.text, MaxLine+1)
			at, last = at+int64(c.size()), c.last
		}
		require.Equal(t, at, end)
		footer, err := appendFooter(nil, chunks)
		require.NoError(t, err)
		same, err := readFooter(footer, end+int64(len(footer)))
		require.NoError(t, err)
		require.Equal(t, chunks, same)
	})
}

// And here a chunk.
func FuzzColumns(f *testing.F) {
	for _, log := range logs() {
		b, _ := write(f, log)
		r, err := open(b)
		require.NoError(f, err)
		require.NoError(f, r.each(f.Context(), 0, len(r.chunks), func(c *chunk, text, columns []byte) error {
			f.Add(bytes.Clone(text), bytes.Clone(columns), c.lines, c.first, c.last, c.minTime, c.maxTime)
			return nil
		}))
	}
	f.Fuzz(func(t *testing.T, text, columns []byte, n, first, last int, least, most int64) {
		// what the catalog has made sure of
		if n < 1 || n > len(text) || first < 0 || last < first || last == math.MaxInt || last-first < n-1 || least > most {
			return
		}
		c := &chunk{lines: n, first: first, last: last, minTime: least, maxTime: most}
		if bytes.IndexByte(text, escape) >= 0 {
			c.flags |= HasEscape
		}
		if bytes.Count(text, []byte{'\n'}) != n {
			c.flags |= HasNewline
		}
		got, before := []byte{}, first-1
		err := c.each(text, columns, func(entry *model.LogEntry) error {
			require.Greater(t, entry.Line, before)
			before = entry.Line
			n--
			got = append(append(got, entry.Data...), '\n')
			return nil
		})
		if err != nil {
			require.ErrorIs(t, err, ErrCorrupt)
			return
		}
		require.Zero(t, n)
		require.Equal(t, last, before)
		require.True(t, bytes.Equal(text, got))
	})
}

// Any lines come back as they were: each byte of cuts is the length of one,
// what it adds to the time and the number, and how often its data is repeated,
// for a small input to make several chunks.
func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("some text\nthat is cut\xff\x00 in lines"), []byte{0, 3, 200, 9, 0, 0, 1})
	f.Add(bytes.Repeat([]byte("0123456789"), 100), []byte{255, 254, 251, 17, 249})
	f.Fuzz(func(t *testing.T, data, cuts []byte) {
		cuts = cuts[:min(len(cuts), 100)]
		log, at, now := lines{}, -1, int64(0)
		for _, cut := range cuts {
			size := min(len(data), int(cut))
			at += int(cut)%3 + 1
			now += int64(cut) - 100
			log = append(log, &model.LogEntry{Line: at, Time: now, Type: model.LogEntryType(cut % 5), Data: bytes.Repeat(data[:size], 1+int(cut)*int(cut)%700)})
			data = data[size:]
		}
		b, sum := write(t, log)
		got, err := readAll(b)
		require.NoError(t, err)
		require.Equal(t, log, got)
		r, err := OpenCatalog((&object{b: b}).source, sum.Size, sum.Catalog)
		require.NoError(t, err)
		half := at / 2
		want := lines{}
		for _, entry := range log {
			if entry.Line >= half {
				want = append(want, entry)
			}
		}
		got, err = readLines(r, half, all)
		require.NoError(t, err)
		require.Equal(t, want, got)
	})
}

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
	"errors"
	"hash/crc32"
	"io"
	"slices"
	"sort"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// endRead is how much of the end of an object is read at once: the catalog of
// most logs, up to some 700 MiB, is within.
const endRead = 32 << 10

// How much of the chunks is read at once, first and at most, unless one is
// larger.
const (
	firstRead = 256 << 10
	maxRead   = 4 << 20
)

// Source reads length bytes of an object from offset on. Reads that give
// fewer, and no error, tell that the object is cut.
type Source func(ctx context.Context, offset, length int64) (io.ReadCloser, error)

// FromBlob is the source of an object in a store.
func FromBlob(store blob.Store, key string) Source {
	return func(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
		r, _, err := store.Get(ctx, key, blob.Range{Offset: offset, Length: length})
		if errors.Is(err, blob.ErrRange) {
			return nil, corrupt("%v", err)
		}
		return r, err
	}
}

// Reader reads a log. It has the catalog in memory and nothing else, so it
// may be kept and be used by several goroutines at once.
//
// Its errors are ErrCorrupt, ErrVersion, those of the source, and those of
// what it is given to call.
type Reader struct {
	source Source
	chunks []chunk
	sum    Summary
}

// Open reads the catalog of an object of size bytes, from its end.
func Open(ctx context.Context, source Source, size int64) (*Reader, error) {
	if size < int64(len(head)+tailSize) {
		return nil, corrupt("%d bytes", size)
	}
	end, err := read(ctx, source, nil, max(0, size-endRead), int(min(size, endRead)))
	if err != nil {
		return nil, err
	}
	// that of a log without lines is read here only
	if size <= endRead && string(end[:len(head)]) != head {
		return nil, corrupt("no head")
	}
	n, err := footerSize(end)
	if err != nil {
		return nil, err
	}
	if int64(n) > size-int64(len(head)) {
		return nil, corrupt("a catalog of %d bytes in %d", n, size)
	}
	if n <= len(end) {
		return OpenCatalog(source, size, slices.Clone(end[len(end)-n:]))
	}
	rest, err := read(ctx, source, nil, size-int64(n), n-len(end))
	if err != nil {
		return nil, err
	}
	return OpenCatalog(source, size, append(rest, end...))
}

// OpenCatalog is Open with the Summary.Catalog of the object: it reads
// nothing.
func OpenCatalog(source Source, size int64, catalog []byte) (*Reader, error) {
	chunks, err := readFooter(catalog, size)
	if err != nil {
		return nil, err
	}
	return &Reader{source: source, chunks: chunks, sum: summary(chunks, size, catalog)}, nil
}

// Summary is what the writer told.
func (r *Reader) Summary() Summary { return r.sum }

// Lines calls fn on each line with a number from from on and below to, in
// their order, and stops at the first error fn returns. It reads the chunks
// these lines are in, some at a time, and has nothing open while fn runs. The
// entry and its data are fn's only until it returns.
func (r *Reader) Lines(ctx context.Context, from, to int, fn func(*model.LogEntry) error) error {
	i := sort.Search(len(r.chunks), func(i int) bool { return r.chunks[i].last >= from })
	j := sort.Search(len(r.chunks), func(j int) bool { return r.chunks[j].first >= to })
	return r.each(ctx, i, j, func(c *chunk, text, columns []byte) error {
		return c.each(text, columns, func(entry *model.LogEntry) error {
			if entry.Line < from || entry.Line >= to {
				return nil
			}
			return fn(entry)
		})
	})
}

// each reads the chunks from i on and before j, and calls fn on each with its
// parts, which are fn's until it returns. It reads them by a few at a time, more
// with each read: fn may stop soon, or take long, and the source is not to be
// kept open for it.
func (r *Reader) each(ctx context.Context, i, j int, fn func(c *chunk, text, columns []byte) error) error {
	var packed, text, columns []byte
	for most := firstRead; i < j; most = min(most+most, maxRead) {
		start, size := r.chunks[i].offset, r.chunks[i].size()
		end := i + 1
		for end < j && size+r.chunks[end].size() <= most {
			size += r.chunks[end].size()
			end++
		}
		if i == 0 {
			start, size = 0, size+len(head)
		}
		var err error
		if packed, err = read(ctx, r.source, packed, start, size); err != nil {
			return err
		}
		if i == 0 && string(packed[:len(head)]) != head {
			return corrupt("no head")
		}
		for ; i < end; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			c := &r.chunks[i]
			part := packed[c.offset-start:][:c.size()]
			if crc32.Checksum(part, castagnoli) != c.crc {
				return corrupt("the checksum of chunk %d", i)
			}
			if text, err = unpack(part[:c.textZ], text, c.text); err != nil {
				return err
			}
			if columns, err = unpack(part[c.textZ:], columns, c.columns); err != nil {
				return err
			}
			if err := fn(c, text, columns); err != nil {
				return err
			}
		}
	}
	return nil
}

// read reads size bytes of an object from offset on, into buf or a larger one.
func read(ctx context.Context, source Source, buf []byte, offset int64, size int) ([]byte, error) {
	body, err := source(ctx, offset, int64(size))
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return fill(body, buf, size)
}

// fill reads n bytes into buf, or a larger one. That there are fewer is told
// apart from a read that failed: that one may do better later.
func fill(r io.Reader, buf []byte, n int) ([]byte, error) {
	if cap(buf) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	for at := 0; at < n; {
		m, err := r.Read(buf[at:])
		at += m
		if at < n && errors.Is(err, io.EOF) {
			return nil, corrupt("it ends early")
		}
		if at < n && err != nil {
			return nil, err
		}
	}
	return buf, nil
}

// each calls fn on each line of the chunk.
func (c *chunk) each(text, columns []byte, fn func(*model.LogEntry) error) error {
	bad := func() error { return corrupt("the lines %d to %d", c.first, c.last) }
	// where each column begins
	lengths := fields{b: columns}
	times := lengths
	for range c.lines {
		times.uvarint()
	}
	numbers := runReader{fields: times}
	for range c.lines {
		numbers.uvarint()
	}
	types := numbers
	types.skip(c.lines)

	if (bytes.IndexByte(text, escape) >= 0) != (c.flags&HasEscape != 0) ||
		(bytes.Count(text, []byte{'\n'}) != c.lines) != (c.flags&HasNewline != 0) {
		return bad()
	}

	entry := &model.LogEntry{}
	line, t := c.first, c.minTime
	least, most := c.maxTime, c.minTime
	for i := range c.lines {
		n := lengths.int(MaxLine)
		t += times.varint()
		step := numbers.next()
		kind := types.next()
		if lengths.bad || times.bad || numbers.bad || types.bad ||
			n >= len(text) || text[n] != '\n' ||
			(i == 0) != (step == 0) || step > uint64(c.last-line) {
			return bad()
		}
		line += int(step)
		least, most = min(least, t), max(most, t)
		*entry = model.LogEntry{Line: line, Time: t, Type: model.LogEntryType(int64(kind>>1) ^ -int64(kind&1)), Data: text[:n:n]}
		if err := fn(entry); err != nil {
			return err
		}
		text = text[n+1:]
	}
	if len(text) > 0 || line != c.last || least != c.minTime || most != c.maxTime ||
		numbers.left > 0 || types.left > 0 || len(types.b) > 0 {
		return bad()
	}
	return nil
}

// runReader reads what runs wrote.
type runReader struct {
	fields
	value uint64
	left  uint64
}

func (r *runReader) next() uint64 {
	if r.left == 0 {
		r.value, r.left = r.uvarint(), r.uvarint()
		if r.left == 0 {
			r.bad = true
			return 0
		}
	}
	r.left--
	return r.value
}

// skip goes past the runs of n values.
func (r *runReader) skip(n int) {
	for left := uint64(n); left > 0 && !r.bad; {
		r.uvarint()
		took := r.uvarint()
		if took == 0 || took > left {
			r.b, r.bad = nil, true
			return
		}
		left -= took
	}
}

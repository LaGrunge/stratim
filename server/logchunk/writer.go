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
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Summary is what a Writer wrote.
type Summary struct {
	// Size is that of the object.
	Size int64
	// Lines are the lines in it, Text the bytes of their data and of a \n
	// after each.
	Lines int
	Text  int64
	// Chunks are the parts it can be read in.
	Chunks int
	// LastLine is the number of the last line, -1 without any.
	LastLine int
	// MinTime and MaxTime are the least and the greatest time of a line.
	MinTime, MaxTime int64
	// Catalog is the end of the object: kept elsewhere it spares a reader
	// to read it, see Open.
	Catalog []byte
}

// Writer writes a log to a stream, a chunk in memory at a time. It is not for
// several goroutines at once.
type Writer struct {
	w      io.Writer
	err    error
	offset int64
	chunks []chunk
	// the chunk being filled
	cur     chunk
	text    []byte
	lengths []byte
	times   []int64
	numbers runs
	types   runs
	buf     []byte
}

const escape = 0x1b

var errClosed = errors.New("the log is closed")

// NewWriter gives a writer to w. What is there is a log only after Close.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w, cur: chunk{last: -1}}
}

// Add writes a line, of which it keeps nothing; its time is in seconds since
// the step started. After an error the writer
// gives that one always.
func (w *Writer) Add(entry *model.LogEntry) error {
	if w.err == nil {
		w.err = w.add(entry)
	}
	return w.err
}

func (w *Writer) add(entry *model.LogEntry) error {
	c := &w.cur
	if entry.Line <= c.last {
		return fmt.Errorf("%w: %d after %d", ErrOrder, entry.Line, c.last)
	}
	if entry.Line == math.MaxInt { // there is no number after it, to read up to
		return fmt.Errorf("%w: line %d", ErrTooLarge, entry.Line)
	}
	if len(entry.Data) > MaxLine {
		return fmt.Errorf("%w: line %d has %d bytes", ErrTooLarge, entry.Line, len(entry.Data))
	}
	if c.lines > 0 && len(w.text)+len(entry.Data)+1 > chunkText {
		if err := w.seal(); err != nil {
			return err
		}
	}
	if c.lines == 0 {
		c.first, c.last = entry.Line, entry.Line
		c.minTime, c.maxTime = entry.Time, entry.Time
	}
	w.text = append(append(w.text, entry.Data...), '\n')
	w.lengths = binary.AppendUvarint(w.lengths, uint64(len(entry.Data)))
	w.times = append(w.times, entry.Time)
	w.numbers.add(uint64(entry.Line - c.last))
	w.types.add(zigzag(int64(entry.Type)))
	if bytes.IndexByte(entry.Data, escape) >= 0 {
		c.flags |= HasEscape
	}
	if bytes.IndexByte(entry.Data, '\n') >= 0 {
		c.flags |= HasNewline
	}
	c.lines++
	c.last = entry.Line
	c.minTime, c.maxTime = min(c.minTime, entry.Time), max(c.maxTime, entry.Time)
	return nil
}

// seal writes the chunk that was filled, and begins one.
func (w *Writer) seal() error {
	c := &w.cur
	columns, prev := w.lengths, c.minTime
	for _, t := range w.times {
		columns = binary.AppendVarint(columns, t-prev)
		prev = t
	}
	columns = w.types.appendTo(w.numbers.appendTo(columns))

	w.buf = encoder().EncodeAll(w.text, w.buf[:0])
	c.textZ, c.text = len(w.buf), len(w.text)
	w.buf = encoder().EncodeAll(columns, w.buf)
	c.columnsZ, c.columns = len(w.buf)-c.textZ, len(columns)
	c.crc = crc32.Checksum(w.buf, castagnoli)
	if err := w.write(w.buf); err != nil {
		return err
	}
	w.chunks = append(w.chunks, *c)
	*c = chunk{last: c.last}
	w.text, w.lengths, w.times = w.text[:0], columns[:0], w.times[:0]
	w.numbers, w.types = w.numbers[:0], w.types[:0]
	return nil
}

// write writes b, after the head if it is the first.
func (w *Writer) write(b []byte) error {
	if w.offset == 0 {
		b = append([]byte(head), b...)
	}
	n, err := w.w.Write(b)
	w.offset += int64(n)
	return err
}

// Close writes what is left and tells what was written. It does not close the
// stream. A log of no lines is one too.
func (w *Writer) Close() (Summary, error) {
	if w.err != nil {
		return Summary{}, w.err
	}
	sum, err := w.close()
	if w.err = err; err == nil {
		w.err = errClosed
	}
	return sum, err
}

func (w *Writer) close() (Summary, error) {
	if w.cur.lines > 0 {
		if err := w.seal(); err != nil {
			return Summary{}, err
		}
	}
	footer, err := appendFooter(nil, w.chunks)
	if err != nil {
		return Summary{}, err
	}
	if err := w.write(footer); err != nil {
		return Summary{}, err
	}
	return summary(w.chunks, w.offset, footer), nil
}

func summary(chunks []chunk, size int64, footer []byte) Summary {
	s := Summary{Size: size, Chunks: len(chunks), LastLine: -1, Catalog: footer}
	for i, c := range chunks {
		if i == 0 {
			s.MinTime, s.MaxTime = c.minTime, c.maxTime
		}
		s.Lines += c.lines
		s.Text += int64(c.text)
		s.LastLine = c.last
		s.MinTime, s.MaxTime = min(s.MinTime, c.minTime), max(s.MaxTime, c.maxTime)
	}
	return s
}

// runs are values that mostly are the one before.
type runs []run

type run struct {
	value uint64
	n     int
}

func (r *runs) add(v uint64) {
	if n := len(*r); n > 0 && (*r)[n-1].value == v {
		(*r)[n-1].n++
		return
	}
	*r = append(*r, run{v, 1})
}

func (r runs) appendTo(b []byte) []byte {
	for _, x := range r {
		b = binary.AppendUvarint(binary.AppendUvarint(b, x.value), uint64(x.n))
	}
	return b
}

// zigzag makes small numbers of those near 0, as a varint has it.
func zigzag(v int64) uint64 {
	if v < 0 {
		return ^(uint64(v) << 1)
	}
	return uint64(v) << 1
}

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

// Package logchunk is the format of a sealed log: the lines of one attempt of
// a step, in one object that is written once, as a stream, and read in parts.
//
//	head     "SLG" version
//	chunk    zstd(text) zstd(columns), one after another
//	catalog  zstd(an entry for each chunk)
//	tail     the size of the catalog packed and unpacked, "SLE" version, and
//	         CRC-32C of the catalog and of the tail before it; the numbers are
//	         little-endian uint32
//
// The text of a chunk is its lines, each with a \n after it. The columns are
// the lengths of the lines (uvarint), what the time of each adds to that of
// the one before, in the first to the least of the chunk (varint), and then in
// runs (a value, how many lines have it): what the number of each adds to
// that of the one before (uvarint), and the types (varint). An entry of the
// catalog has the sizes of both parts packed and unpacked, how many lines there are, the number of the first and what the last adds to it, the
// least time and what the greatest adds to it, the flags, and CRC-32C of both
// parts as they are in the object.
//
// A chunk has whole lines only: some 256 KiB of text, or one line that is
// longer. So a reader that has the catalog, from the end of the object or
// from where it was kept (Summary.Catalog), gets any lines by reading ranges.
//
// Of a line the number, the time, the type and the data are kept, whatever
// bytes those are. The numbers must grow, but may leave some out. The times are
// seconds since the step started.
//
// What is written differently, another unit of the times or a flag more, is
// another version. The tail stays as it is in all of them.
//
// What a reader is given may be cut or broken, by accident or on purpose:
// that is ErrCorrupt, never a log with less in it, and costs no more memory
// than the limits below allow.
package logchunk

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const (
	// MaxLine is the size of the longest line a log can have.
	MaxLine = 16 << 20

	// How much text a writer puts in a chunk.
	chunkText = 256 << 10
	// How much a reader takes in a chunk of several lines, for a
	// writer to be free to choose another chunkText.
	maxText = 1 << 20
	// The size of an unpacked catalog: that of a log of tens of
	// GiB.
	maxCatalog = 8 << 20

	version  = 1
	head     = "SLG\x01"
	tailMark = "SLE"
	tailSize = 4*3 + len(tailMark) + 1
)

var (
	// ErrCorrupt: the object is cut or is not what was written.
	ErrCorrupt = errors.New("the sealed log is damaged")
	// ErrVersion: the object is of a version this server does not know.
	ErrVersion = errors.New("the sealed log is of an unknown version")
	// ErrTooLarge: a line or a log is larger than the format allows.
	ErrTooLarge = errors.New("too large for a sealed log")
	// ErrOrder: the number of a line is not above that of the one before.
	ErrOrder = errors.New("the lines of the log are not in order")
)

func corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
}

// Flags tell what a chunk has, for who would have to look at each line.
type Flags uint8

const (
	// HasEscape: there is an ESC in the text.
	HasEscape Flags = 1 << iota
	// HasNewline: a line has a \n within, so the lines are told by their
	// lengths only.
	HasNewline

	knownFlags = HasEscape | HasNewline
)

// chunk is an entry of the catalog.
type chunk struct {
	offset int64
	// textZ and columnsZ are the sizes of the parts in the object, text and
	// columns those they have unpacked.
	textZ, columnsZ, text, columns int
	lines                          int
	first, last                    int
	minTime, maxTime               int64
	flags                          Flags
	crc                            uint32
}

func (c *chunk) size() int { return c.textZ + c.columnsZ }

// maxColumns is the size of the columns of n lines at most: three varints of
// 64 bits, the lengths of the runs and one of a length.
func maxColumns(n int) int { return n * (3*binary.MaxVarintLen64 + 3*binary.MaxVarintLen32) }

const (
	packedExtra = 64
	// What is packed is no smaller: that is what zstd has before the first byte.
	minPacked = 9
)

// maxPacked is the size of n bytes packed at most: zstd keeps in blocks as
// they are what does not get smaller.
func maxPacked(n int) int { return n + n>>7 + packedExtra }

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// encoders is how many chunks are packed at a time: the buffers of an encoder
// stay, so there are not as many as there are processors.
const encoders = 2

// The coders are shared: each has some MiB of buffers for as many calls as
// may run at a time.
var (
	encoder = sync.OnceValue(func() *zstd.Encoder {
		// the checksum of a chunk is of what is packed, that of zstd is of what
		// it was before
		e, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression),
			zstd.WithEncoderCRC(true), zstd.WithLowerEncoderMem(true), zstd.WithEncoderConcurrency(encoders))
		if err != nil {
			panic(err) //nolint:forbidigo // only wrong options do it, and they are constant
		}
		return e
	})
	decoder = sync.OnceValue(func() *zstd.Decoder {
		d, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecodeAllCapLimit(true))
		if err != nil {
			panic(err) //nolint:forbidigo // only wrong options do it, and they are constant
		}
		return d
	})
)

// unpack unpacks z, which must be size bytes then, into buf if it has room.
func unpack(z, buf []byte, size int) ([]byte, error) {
	if cap(buf) < size {
		buf = make([]byte, 0, size)
	}
	// the decoder stops at the end of the room
	b, err := decoder().DecodeAll(z, buf[:0:size])
	if err != nil {
		return nil, corrupt("%v", err)
	}
	if len(b) != size {
		return nil, corrupt("%d bytes in place of %d", len(b), size)
	}
	// b is at the start of buf, but has no more room than it needed
	return buf[:size], nil
}

// appendFooter appends the catalog and the tail.
func appendFooter(dst []byte, chunks []chunk) ([]byte, error) {
	var b []byte
	var prev chunk
	for _, c := range chunks {
		for _, n := range []int{c.textZ, c.columnsZ, c.text, c.columns, c.lines, c.first - prev.last, c.last - c.first} {
			b = binary.AppendUvarint(b, uint64(n))
		}
		b = binary.AppendVarint(b, c.minTime-prev.maxTime)
		b = binary.AppendUvarint(b, uint64(c.maxTime-c.minTime))
		b = append(b, byte(c.flags))
		b = binary.LittleEndian.AppendUint32(b, c.crc)
		prev = c
	}
	if len(b) > maxCatalog {
		return nil, fmt.Errorf("%w: %d chunks", ErrTooLarge, len(chunks))
	}
	start := len(dst)
	dst = encoder().EncodeAll(b, dst)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(dst)-start))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(b)))
	dst = append(append(dst, tailMark...), version)
	return binary.LittleEndian.AppendUint32(dst, crc32.Checksum(dst[start:], castagnoli)), nil
}

// footerSize tells from the end of an object how large its catalog and tail
// are together.
func footerSize(end []byte) (int, error) {
	if len(end) < tailSize {
		return 0, corrupt("no end")
	}
	tail := end[len(end)-tailSize:]
	if string(tail[8:11]) != tailMark {
		return 0, corrupt("no end")
	}
	packed, size := binary.LittleEndian.Uint32(tail), binary.LittleEndian.Uint32(tail[4:])
	if size > maxCatalog || packed > uint32(maxPacked(int(size))) {
		return 0, corrupt("a catalog of %d bytes", size)
	}
	return int(packed) + tailSize, nil
}

// readFooter reads the catalog of an object of size bytes.
func readFooter(footer []byte, size int64) ([]chunk, error) {
	n, err := footerSize(footer)
	if err != nil {
		return nil, err
	}
	if n != len(footer) {
		return nil, corrupt("a catalog of %d bytes in place of %d", len(footer), n)
	}
	z, tail := footer[:n-tailSize], footer[n-tailSize:]
	if crc32.Checksum(footer[:n-crc32.Size], castagnoli) != binary.LittleEndian.Uint32(tail[12:]) {
		return nil, corrupt("the checksum of the catalog")
	}
	if tail[11] != version {
		return nil, fmt.Errorf("%w: %d", ErrVersion, tail[11])
	}
	b, err := unpack(z, nil, int(binary.LittleEndian.Uint32(tail[4:])))
	if err != nil {
		return nil, err
	}
	return readCatalog(b, size-int64(n))
}

// readCatalog reads the entries, of chunks that end at end.
func readCatalog(b []byte, end int64) ([]chunk, error) {
	var chunks []chunk
	f := fields{b: b}
	next := chunk{offset: int64(len(head))}
	for len(f.b) > 0 {
		c := chunk{offset: next.offset}
		c.textZ, c.columnsZ = f.int(maxPacked(MaxLine+1)), f.int(maxPacked(maxColumns(maxText)))
		c.text, c.columns = f.int(MaxLine+1), f.int(maxColumns(maxText))
		c.lines = f.int(maxText)
		c.first = f.add(next.last)
		c.last = f.add(c.first)
		c.minTime = next.maxTime + f.varint()
		c.maxTime = c.minTime + int64(f.uvarint())
		c.flags, c.crc = Flags(f.byte()), f.uint32()
		switch {
		case f.bad, c.textZ < minPacked, c.columnsZ < minPacked, int64(c.size()) > end-c.offset,
			c.flags&^knownFlags != 0, c.last == math.MaxInt, c.lines == 0, c.lines > c.text,
			c.lines > 1 && c.text > maxText,
			c.columns > maxColumns(c.lines),
			c.textZ > maxPacked(c.text), c.columnsZ > maxPacked(c.columns),
			len(chunks) > 0 && c.first == next.last,
			c.last-c.first < c.lines-1, c.lines == 1 && c.last != c.first,
			c.maxTime < c.minTime:
			return nil, corrupt("entry %d of the catalog", len(chunks))
		}
		chunks = append(chunks, c)
		next = chunk{
			offset: c.offset + int64(c.size()), last: c.last, maxTime: c.maxTime,
		}
	}
	if next.offset != end {
		return nil, corrupt("the chunks end at %d in place of %d", next.offset, end)
	}
	return chunks, nil
}

// fields reads numbers; bad is set once one is not there or is too large,
// and they are 0 from then on.
type fields struct {
	b   []byte
	bad bool
}

func (f *fields) took(n int) bool {
	if f.bad || n <= 0 || n > len(f.b) {
		f.b, f.bad = nil, true
		return false
	}
	f.b = f.b[n:]
	return true
}

func (f *fields) uvarint() uint64 {
	v, n := binary.Uvarint(f.b)
	if !f.took(n) {
		return 0
	}
	return v
}

func (f *fields) varint() int64 {
	v, n := binary.Varint(f.b)
	if !f.took(n) {
		return 0
	}
	return v
}

func (f *fields) byte() byte {
	b := f.b
	if !f.took(1) {
		return 0
	}
	return b[0]
}

func (f *fields) uint32() uint32 {
	b := f.b
	if !f.took(crc32.Size) {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

func (f *fields) int(most int) int {
	v := f.uvarint()
	if v > uint64(most) {
		f.b, f.bad = nil, true
		return 0
	}
	return int(v)
}

// add gives n and what the next number adds to it.
func (f *fields) add(n int) int { return n + f.int(math.MaxInt-n) }

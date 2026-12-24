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
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"math"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// How many bytes are looked at to tell what a file is.
	lookBytes = 8 << 10
	// The buffer a file is read with.
	readBytes = 256 << 10
	// The end of a file is read in parts of backFirst bytes, then of more, up to
	// backMost.
	backFirst = 64 << 10
	backMost  = 4 << 20
)

// errAllRead is a file that has fewer lines than are asked for from its end.
var errAllRead = errors.New("the file has fewer lines")

// errNoGzip is a file that starts as a gzip and is none.
var errNoGzip = errors.New("no gzip")

var newline = []byte{'\n'}

// text is a file read for one window: the log server/explain makes it of.
type text struct {
	*Reader
	ctx   context.Context //nolint:containedctx // of the one read it is for
	file  *model.StoredFile
	index *index
	// virtual tells that the lines are numbered up to virtualEnd.
	virtual bool
	// last, if set, is the number of the last line, from which the first is found
	// reading back.
	last int
	// stopped is why the last stream ended before its file.
	stopped string
	// long are the numbers of the lines longer than MaxLine.
	long []int
}

// stream reads a file from a place on, unpacked. If a gzip cannot be read on it
// ends, and stopped tells why.
type stream struct {
	*bufio.Reader
	ctx     context.Context //nolint:containedctx // as that of text
	from    io.Reader
	src     *source
	packed  bool
	left    int64 // to unpack
	stopped string
}

// source remembers why a file could not be read: that is no fault of the gzip.
type source struct {
	io.ReadCloser
	err error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

func (t *text) open(offset int64) (*stream, error) {
	s := &stream{ctx: t.ctx, packed: t.index.gzip, left: t.opts.Unpack, src: &source{ReadCloser: io.NopCloser(bytes.NewReader(nil))}}
	if offset < t.file.Size {
		r, err := t.src.ReadRange(t.ctx, t.file, offset, 0)
		if err != nil {
			return nil, err
		}
		s.src.ReadCloser = r
	}
	s.from = s.src
	if s.packed {
		r, err := gzip.NewReader(s.src)
		if err != nil {
			s.src.Close()
			return nil, cmp.Or(s.src.err, errNoGzip)
		}
		s.from = r
	}
	s.Reader = bufio.NewReaderSize(unbuffered{s}, readBytes)
	return s, nil
}

func (s *stream) Close() { s.src.Close() }

// unbuffered is a stream without its buffer.
type unbuffered struct{ s *stream }

func (u unbuffered) Read(p []byte) (int, error) {
	s := u.s
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if !s.packed {
		return s.from.Read(p)
	}
	if s.left <= 0 {
		s.stopped = StoppedByUnpackLimit
		return 0, io.EOF
	}
	n, err := s.from.Read(p[:min(int64(len(p)), s.left)])
	s.left -= int64(n)
	switch {
	case err == nil, errors.Is(err, io.EOF):
	case s.src.err != nil:
		err = s.src.err
	default:
		s.stopped, err = StoppedByDamaged, io.EOF
	}
	return n, err
}

// look tells what the file is, by its first bytes: whatever its name says.
func (t *text) look() error {
	x := t.index
	x.look.Lock()
	defer x.look.Unlock()
	if x.looked {
		return nil
	}
	head := make([]byte, lookBytes)
	read := func() (int, error) {
		s, err := t.open(0)
		if err != nil {
			return 0, err
		}
		defer s.Close()
		n, err := io.ReadFull(s, head)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) && s.src.err == nil {
			err = nil
		}
		return n, err
	}
	n, err := read()
	if err != nil {
		return err
	}
	if bytes.HasPrefix(head[:n], []byte{0x1f, 0x8b}) {
		x.gzip = true
		switch n, err = read(); {
		case errors.Is(err, errNoGzip):
			x.gzip, x.binary, x.looked = false, true, true
			return nil
		case err != nil:
			x.gzip = false
			return err
		}
	}
	x.binary, x.looked = bytes.IndexByte(head[:n], 0) >= 0, true
	return nil
}

// place is where in a file, unpacked, a stream is: at the start of a line, with
// line lines before it.
type place struct {
	*stream
	mark
}

// seek opens the file at the start of the line that has line lines before it,
// or at its end, which found tells apart: then its lines are counted.
func (t *text) seek(line int) (p *place, found bool, err error) {
	var at mark
	if !t.index.gzip {
		at = t.index.before(line)
	}
	s, err := t.open(at.offset)
	if err != nil {
		return nil, false, err
	}
	p = &place{s, at}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	pos := at.offset
	for p.line < line {
		if _, err := s.Peek(1); err != nil {
			if !errors.Is(err, io.EOF) {
				return nil, false, err
			}
			if pos > p.offset {
				p.line++ // the last has no line break
			}
			t.index.setCount(p.line, s.stopped)
			t.stopped = s.stopped
			return p, false, nil
		}
		part, _ := s.Peek(s.Buffered())
		if n := bytes.Count(part, newline); p.line+n >= line {
			end := 0
			for ; p.line < line; p.line++ {
				end += bytes.IndexByte(part[end:], '\n') + 1
			}
			part = part[:end]
			p.offset = pos + int64(end)
		} else if n > 0 {
			p.line += n
			p.offset = pos + int64(bytes.LastIndexByte(part, '\n')) + 1
		}
		pos += int64(len(part))
		_, _ = s.Discard(len(part))
		t.mark(p.mark)
	}
	return p, true, nil
}

func (t *text) mark(m mark) {
	if !t.index.gzip && !t.virtual {
		t.index.add(m)
	}
}

// count counts the lines.
func (t *text) count() error {
	p, _, err := t.seek(math.MaxInt)
	if err != nil {
		return err
	}
	p.Close()
	return nil
}

// back finds where the last lines of the file start, as many as told: reading it
// from its end. It counts the lines of one that has fewer.
func (t *text) back(lines int) (int64, error) {
	// from where an earlier read came to, if that is not far enough back
	from := t.index.beforeEnd(lines)
	end, size, found := t.file.Size-from.offset, int64(backFirst), from.line
	buf := make([]byte, 0, backFirst)
	for end > 0 {
		start := max(end-size, 0)
		r, err := t.src.ReadRange(t.ctx, t.file, start, end-start)
		if err != nil {
			return 0, err
		}
		if int64(cap(buf)) < end-start {
			buf = make([]byte, end-start)
		}
		buf = buf[:end-start]
		_, err = io.ReadFull(r, buf)
		r.Close()
		if err != nil {
			return 0, err
		}
		part := buf
		if end == t.file.Size {
			// the break after the last line is before no other
			part = bytes.TrimSuffix(part, newline)
		}
		for at := bytes.LastIndexByte(part, '\n'); at >= 0; at = bytes.LastIndexByte(part[:at], '\n') {
			if found++; found == lines {
				return start + int64(at) + 1, nil
			}
		}
		t.index.addBack(mark{t.file.Size - start, found})
		end, size = start, min(size+size, backMost)
	}
	if t.file.Size > 0 {
		found++
	}
	if found < lines {
		t.index.setCount(found, "")
		return 0, errAllRead
	}
	return 0, nil
}

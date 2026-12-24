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
	"context"
	"errors"
	"io"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// LogLastLine implements explain.Logs.
func (t *text) LogLastLine(context.Context, *model.Step) (int, error) {
	return 0, errors.ErrUnsupported // no window is asked for from the end
}

// LogStreamFrom implements explain.Logs: the lines of the file as those of a log,
// each at second 0.
func (t *text) LogStreamFrom(_ context.Context, _ *model.Step, from int, fn func(*model.LogEntry) error) error {
	t.stopped, t.long = "", nil
	var p *place
	if t.last > 0 {
		offset, err := t.back(t.last - from)
		if err != nil {
			return err
		}
		s, err := t.open(offset)
		if err != nil {
			return err
		}
		p = &place{s, mark{offset, from}}
	} else {
		var found bool
		var err error
		if p, found, err = t.seek(from); err != nil {
			return err
		}
		if !found {
			p.Close()
			return nil
		}
	}
	defer p.Close()
	entry := new(model.LogEntry)
	var buf []byte
	for {
		line, whole, err := p.next(&buf)
		if errors.Is(err, io.EOF) {
			if t.stopped = p.stopped; !t.virtual {
				t.index.setCount(p.line, p.stopped)
			}
			return nil
		}
		if err != nil {
			return err
		}
		*entry = model.LogEntry{Line: p.line, Data: line}
		p.line++
		if !whole {
			t.long = append(t.long, p.line)
		}
		if err := fn(entry); err != nil {
			return err
		}
		if !whole {
			// only now: the window may be full with its start
			if err := p.skip(); err != nil {
				return err
			}
		}
		t.mark(p.mark)
	}
}

// next reads a line without its break, MaxLine bytes of it: whole tells whether
// it has no more. It is valid until the next read; buf is for one longer than the
// buffer of the stream.
func (p *place) next(buf *[]byte) (line []byte, whole bool, err error) {
	*buf = (*buf)[:0]
	for {
		part, err := p.ReadSlice('\n')
		p.offset += int64(len(part))
		switch {
		case err == nil:
			part = part[:len(part)-1]
			if len(*buf) == 0 {
				return part, true, nil
			}
			*buf = append(*buf, part...)
			return *buf, true, nil
		case errors.Is(err, bufio.ErrBufferFull):
			if *buf = append(*buf, part...); len(*buf) >= MaxLine {
				return *buf, false, nil
			}
		case errors.Is(err, io.EOF) && len(*buf)+len(part) > 0:
			// the last line; the next read is the end again
			*buf = append(*buf, part...)
			return *buf, true, nil
		default:
			return nil, false, err
		}
	}
}

// skip goes to the end of the line.
func (p *place) skip() error {
	for {
		part, err := p.ReadSlice('\n')
		p.offset += int64(len(part))
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
}

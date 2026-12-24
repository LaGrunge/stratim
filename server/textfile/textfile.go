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

// Package textfile reads windows of text files that are kept as blobs, such as
// a log among the outputs of a step: as those of a step's log (server/explain),
// without the file ever being in memory or read further than needed.
//
// A line is known by its number. Where the lines of a file are is found as it is
// read, and kept in memory (index): a later read starts near its first line, and
// one that was cut goes on from there. The end of a large file is read
// backwards, and its lines are numbered from the end, -1 the last, until
// something counted them all.
package textfile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// ReadsAtOnce are the most reads of files at a time, ReadsOfOne those of
	// one reader.
	ReadsAtOnce = 8
	ReadsOfOne  = 3
	// MaxLine is how much of a line is looked at: a search finds nothing in what
	// comes after.
	MaxLine = 1 << 20

	// The lines of files so large are counted before the first read of them.
	countPlain = 16 << 20
	countGzip  = 1 << 20

	defaultTimeout = 10 * time.Second
	defaultUnpack  = 1 << 30
)

// What a file is.
const (
	KindText   = "text"
	KindBinary = "binary"
)

// What stopped a window besides lines, max_bytes and timeout (server/explain):
// nothing after it can be read.
const (
	// StoppedByUnpackLimit is a gzip that unpacks to more than is unpacked for a
	// read.
	StoppedByUnpackLimit = "unpack_limit"
	// StoppedByDamaged is a gzip that is cut off or broken.
	StoppedByDamaged = "damaged"
)

// ErrBusy is a read refused as there are too many.
var ErrBusy = errors.New("too many files are being read, try again")

// Source gives the bytes of files, length of them from the offset on, or all to
// the end if length is 0. The reads fail once ctx is done.
type Source interface {
	ReadRange(ctx context.Context, file *model.StoredFile, offset, length int64) (io.ReadCloser, error)
}

// Line is a line of a window.
type Line struct {
	// N is its number from 1, or from the end if the lines are not counted: -1 is
	// the last.
	N    int    `json:"n"`
	Text string `json:"text"`
	// Match marks, of a window filtered by grep or regex, the lines that match,
	// as opposed to the lines of context around them.
	Match bool `json:"match,omitempty"`
	// Cut tells that the line is longer than its text here.
	Cut bool `json:"cut,omitempty"`
} //	@name	TextLine

// Window is a window of a file.
type Window struct {
	// Kind is text, or binary for a file with no lines to read.
	Kind string `json:"kind"`
	// Gzip tells that the file is a gzip, and the text what is in it.
	Gzip bool `json:"gzip,omitempty"`
	// LineCount are the lines of the file, once they are counted.
	LineCount *int   `json:"line_count,omitempty"`
	Lines     []Line `json:"lines"`
	// NextFrom is the line to go on from for the next window; none at the end,
	// nor where the file cannot be read on.
	NextFrom int `json:"next_from,omitempty"`
	// EOF tells the window ends at the end of the file.
	EOF bool `json:"eof"`
	// StoppedBy tells what ended the window before the end of the file: lines,
	// max_bytes, timeout, unpack_limit or damaged.
	StoppedBy string `json:"stopped_by,omitempty"`
	// Around is the line the window is around, of a window asked around one.
	Around int `json:"around,omitempty"`
	// NotSearched are the lines, of a window filtered by grep or regex, that are
	// longer than a MiB and do not match in it: their rest was not searched.
	NotSearched int `json:"not_searched,omitempty"`
	// Untrusted is always true: the lines are text of the file.
	Untrusted bool `json:"untrusted"`
}

// Options are the limits of a Reader.
type Options struct {
	// Timeout is how long a read may take.
	Timeout time.Duration
	// Unpack is how many bytes are unpacked of a gzip for a read.
	Unpack int64
}

// Reader reads windows of files.
type Reader struct {
	src     Source
	opts    Options
	indexes indexes

	mu    sync.Mutex
	reads map[string]*read
	of    map[string]int // the reads of each reader
	all   int
}

// New makes a Reader; an option not set has its default.
func New(src Source, opts Options) *Reader {
	opts.Timeout = cmp.Or(opts.Timeout, defaultTimeout)
	opts.Unpack = cmp.Or(opts.Unpack, defaultUnpack)
	return &Reader{src: src, opts: opts, indexes: newIndexes(indexBytes), reads: make(map[string]*read), of: make(map[string]int)}
}

// read is a read under way, and those who wait for it.
type read struct {
	cancel  context.CancelFunc
	waiting int
	done    chan struct{}
	got     any
	err     error
}

// Window reads a window of the file, for the reader of the name, who may read it:
// that is not checked here. Who asks for the same at the same time gets the same,
// read once, and not to be changed. A read ends once all who wait for it left.
// In time, a window that is not full gives what it has and the line to go on
// from; one that got to none of its lines is context.DeadlineExceeded, but the
// next goes on from where it came to.
func (r *Reader) Window(ctx context.Context, reader string, file *model.StoredFile, q explain.WindowQuery) (*Window, error) {
	key := fmt.Sprintf("%q %d %d %d %d %d %d %t %s", file.Key, q.From, q.To, q.Lines, q.MaxBytes, q.Context, q.AroundLine, q.KeepEnd, filterKey(q))
	return do(ctx, r, reader, key, func(ctx context.Context) (*Window, error) { return r.window(ctx, file, q) })
}

// Paths are those of the paths that match the grep or regex of the query, all if
// it has none. It takes as long and as many at once as reads of files do; key
// names the list.
func (r *Reader) Paths(ctx context.Context, reader, key string, paths []string, q explain.WindowQuery) ([]string, error) {
	return do(ctx, r, reader, fmt.Sprintf("paths %q %s", key, filterKey(q)), func(ctx context.Context) ([]string, error) {
		match := q.Matcher(ctx)
		if match == nil {
			return paths, nil
		}
		var found []string
		for _, p := range paths {
			matches := match([]byte(p))
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if matches {
				found = append(found, p)
			}
		}
		return found, nil
	})
}

func filterKey(q explain.WindowQuery) string {
	regex := ""
	if q.Regex != nil {
		regex = "/" + q.Regex.String()
	}
	return fmt.Sprintf("%t %q %q", q.IgnoreCase, q.Grep, regex)
}

// do does a read for the reader, or waits for the same one, which the key names.
func do[T any](ctx context.Context, r *Reader, reader, key string, fn func(context.Context) (T, error)) (T, error) {
	var none T
	r.mu.Lock()
	of := r.reads[key]
	if of == nil {
		if r.all >= ReadsAtOnce || r.of[reader] >= ReadsOfOne {
			r.mu.Unlock()
			return none, ErrBusy
		}
		// it goes on for the others if the first of them leaves
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.opts.Timeout)
		of = &read{cancel: cancel, done: make(chan struct{})}
		r.reads[key] = of
		r.of[reader]++
		r.all++
		go func() {
			defer cancel()
			func() {
				defer func() {
					// not in the goroutine of a request, whose panics are caught
					if p := recover(); p != nil {
						of.err = fmt.Errorf("reading a file panicked: %v", p)
					}
				}()
				of.got, of.err = fn(readCtx)
			}()
			if of.err != nil && readCtx.Err() != nil {
				of.err = readCtx.Err()
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.reads[key] == of {
				delete(r.reads, key)
			}
			if r.of[reader]--; r.of[reader] == 0 {
				delete(r.of, reader)
			}
			r.all--
			close(of.done)
		}()
	}
	of.waiting++
	r.mu.Unlock()
	select {
	case <-of.done:
		if of.err != nil {
			return none, of.err
		}
		got, _ := of.got.(T)
		return got, nil
	case <-ctx.Done():
		r.mu.Lock()
		defer r.mu.Unlock()
		if of.waiting--; of.waiting == 0 {
			of.cancel()
			// who comes now needs another
			if r.reads[key] == of {
				delete(r.reads, key)
			}
		}
		return none, ctx.Err()
	}
}

func (r *Reader) window(ctx context.Context, file *model.StoredFile, q explain.WindowQuery) (*Window, error) {
	x := r.indexes.of(file)
	t := &text{Reader: r, ctx: ctx, file: file, index: x}
	if err := t.look(); err != nil {
		return nil, err
	}
	if x.binary {
		return &Window{Kind: KindBinary, Gzip: x.gzip, Lines: []Line{}, Untrusted: true}, nil
	}
	fromEnd := q.From < 0 || q.To < 0 || q.AroundLine < 0
	most := int64(countPlain)
	if x.gzip {
		most = countGzip
	}
	// a gzip has no end to start at
	if _, counted := x.counted(); !counted && (file.Size <= most || x.gzip && fromEnd) {
		if err := t.count(); err != nil {
			return nil, err
		}
	}
	w, err := t.window(q, fromEnd)
	if errors.Is(err, errAllRead) {
		// it has fewer lines than were asked for from its end: now they are counted
		w, err = t.window(q, fromEnd)
	}
	return w, err
}

// virtualEnd is the number the last line of a file is given while its lines are
// not counted: far from any real one.
const virtualEnd = 1 << 40

// window reads a window of a text file, whose index knows what it is.
func (t *text) window(q explain.WindowQuery, fromEnd bool) (*Window, error) {
	count, counted := t.index.counted()
	last := count
	if t.virtual = fromEnd && !counted; t.virtual {
		last = virtualEnd
	}
	if t.last = 0; fromEnd && !t.index.gzip {
		t.last = last
	}
	if q.From < 0 {
		q.From = max(last+q.From+1, 1)
	}
	if q.To < 0 {
		if q.To += last + 1; q.To < 1 {
			q.To = -1
		}
	}
	if q.AroundLine < 0 {
		q.AroundLine = max(last+q.AroundLine+1, 1)
	}
	t.stopped = ""
	got, err := explain.NewWindows(t, nil).Window(t.ctx, &model.Step{}, q)
	if err != nil {
		return nil, err
	}
	number := func(n int) int {
		if n > 0 && t.virtual {
			return n - virtualEnd - 1
		}
		return n
	}
	w := &Window{
		Kind: KindText, Gzip: t.index.gzip, Lines: make([]Line, len(got.Lines)), NextFrom: number(got.NextFrom), EOF: got.EOF,
		StoppedBy: got.StoppedBy, Around: number(got.Around), Untrusted: true,
	}
	if got.EOF && t.stopped != "" {
		w.EOF, w.StoppedBy = false, t.stopped
	}
	for i, l := range got.Lines {
		w.Lines[i] = Line{N: number(l.N), Text: l.Text, Match: l.Match, Cut: l.Cut || slices.Contains(t.long, l.N)}
	}
	if q.Grep != "" || q.Regex != nil {
		matches := make(map[int]bool, len(got.Lines))
		for _, l := range got.Lines {
			matches[l.N] = l.Match
		}
		for _, n := range t.long {
			// one from NextFrom on is told of by the window that begins there
			if !matches[n] && (got.NextFrom == 0 || n < got.NextFrom) {
				w.NotSearched++
			}
		}
	}
	if count, counted := t.index.counted(); counted && t.index.ends() {
		w.LineCount = &count
	}
	return w, nil
}

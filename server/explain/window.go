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

package explain

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

const (
	// DefaultWindowLines are the lines of a log window unless asked.
	DefaultWindowLines = 100
	// MaxWindowLines are the most lines of a log window.
	MaxWindowLines = 500
	// MaxWindowLineBytes is the most bytes a line of a log window has; the
	// rest is cut.
	MaxWindowLineBytes = 4096
	// MaxGrepBytes is the longest text or regular expression a log window
	// can be filtered by.
	MaxGrepBytes = 256
	// DefaultWindowBytes, MinWindowBytes and MaxWindowBytes bound the bytes
	// of a window: the bytes of its lines' text, and WindowLineBytes more
	// for each line.
	DefaultWindowBytes = 8 << 10
	MinWindowBytes     = 256
	MaxWindowBytes     = 1 << 20
	// WindowLineBytes is what a line of a window counts for besides its
	// text, about what its number and time take in the answer.
	WindowLineBytes = 32
	// MaxWindowContext are the most lines of context before and after each
	// line a window is filtered for.
	MaxWindowContext = 20
)

// What stopped a window before the end of the log.
const (
	// StoppedByLines is a window that has as many lines as asked.
	StoppedByLines = "lines"
	// StoppedByBytes is a window that has as many bytes as asked.
	StoppedByBytes = "max_bytes"
	// StoppedByTime is a window the log could not be read for in time.
	StoppedByTime = "timeout"
)

// Window is a window of a step's log.
type Window struct {
	StepID int64 `json:"step_id"`
	// Lines are the lines of the window, without escape sequences.
	Lines []WindowLine `json:"lines"`
	// Next is the line to go on from for the next window; none at the end
	// of the log.
	Next int `json:"next,omitempty"`
	// StoppedBy tells what ended the window before the end of the log:
	// lines, max_bytes or timeout.
	StoppedBy string `json:"stopped_by,omitempty"`
	// Around is the line the window is around, of a window asked around a
	// line or the first cause; none of one around a cause asked of a step
	// with no cause at a line, which is the end of the log instead.
	Around int `json:"around,omitempty"`
	// Untrusted is always true: the lines are text of the log.
	Untrusted bool `json:"untrusted"`
} //	@name	LogWindow

// WindowLine is a line of a log window.
type WindowLine struct {
	// N is its number as the UI shows it, from 1.
	N int `json:"n"`
	// T is its time, in seconds since the step started.
	T    int64  `json:"t"`
	Text string `json:"text"`
	// Match marks, of a window filtered by grep or regex, the lines that
	// match, as opposed to the lines of context around them.
	Match bool `json:"match,omitempty"`
} //	@name	LogWindowLine

// WindowQuery is what a window is asked for.
type WindowQuery struct {
	// From is the first line, from 1; a negative one counts from the end.
	From int
	// Lines are the most lines, at most MaxWindowLines.
	Lines int
	// MaxBytes are the most bytes, DefaultWindowBytes if 0.
	MaxBytes int
	// Grep, if set, keeps only the lines that contain it.
	Grep string
	// Regex, if set, keeps only the lines that match it.
	Regex      *regexp.Regexp
	IgnoreCase bool
	// Context are the lines kept before and after each line kept by Grep
	// or Regex.
	Context int
	// AroundLine, if set, is the line the window is around instead of
	// starting at From; AroundCause is a window around the first cause the
	// explainer finds at a line.
	AroundLine  int
	AroundCause bool
}

// CompileRegex compiles a regular expression a window is filtered by.
func CompileRegex(expr string, ignoreCase bool) (*regexp.Regexp, error) {
	if len(expr) > MaxGrepBytes {
		return nil, fmt.Errorf("at most %d bytes", MaxGrepBytes)
	}
	if ignoreCase {
		expr = "(?i)" + expr
	}
	return regexp.Compile(expr)
}

// Windows gives windows of the steps' logs.
type Windows struct {
	logs      Logs
	explainer *Explainer
}

// NewWindows gives windows of the logs; the explainer finds the causes the
// windows around a cause are around.
func NewWindows(logs Logs, x *Explainer) *Windows {
	return &Windows{logs: logs, explainer: x}
}

// LogMeta is what a step's log is, as told without reading it if the store
// can.
type LogMeta struct {
	StepID int64 `json:"step_id"`
	// Status is the step's.
	Status string `json:"status"`
	// Lines are the lines of the log, 0 of none.
	Lines int `json:"lines"`
	// Bytes are the bytes the log takes in the store; its text takes at
	// most as many.
	Bytes int64 `json:"bytes"`
	// Time is the time of its last line, in seconds since the step started.
	Time int64 `json:"time"`
} //	@name	LogMeta

// Meta tells what the step's log is.
func (w *Windows) Meta(ctx context.Context, step *model.Step) (*LogMeta, error) {
	m, err := log.ReadMeta(ctx, w.logs, step)
	if err != nil {
		return nil, err
	}
	return &LogMeta{StepID: step.ID, Status: string(step.State), Lines: m.Lines, Bytes: m.Bytes, Time: m.Time}, nil
}

// errWindowFull stops reading a log once the window is.
var errWindowFull = errors.New("the window is full")

// Window reads a window of a step's log: only its lines, and of a window
// from the end, the log's last line first. A window not full when the
// context ends gives what it has, with the line to go on from; one that got
// to none of its lines gives the context's error.
func (w *Windows) Window(ctx context.Context, step *model.Step, q WindowQuery) (*Window, error) {
	q.Lines = min(cmp.Or(max(q.Lines, 0), DefaultWindowLines), MaxWindowLines)
	q.MaxBytes = min(max(cmp.Or(q.MaxBytes, DefaultWindowBytes), MinWindowBytes), MaxWindowBytes)
	q.Context = min(max(q.Context, 0), MaxWindowContext)
	switch {
	case q.AroundLine > 0:
		return w.around(ctx, step, q, q.AroundLine)
	case q.AroundCause:
		line, err := w.causeLine(ctx, step)
		if err != nil {
			return nil, err
		}
		if line > 0 {
			return w.around(ctx, step, q, line)
		}
		q.From = -q.Lines // no cause at a line: the end of the log
	}
	if q.From < 0 && log.ReadsWhole(w.logs) {
		return w.windowFromEnd(ctx, step, q)
	}
	from := max(q.From, 1) // from 1
	if q.From < 0 {
		last, err := w.logs.LogLastLine(ctx, step)
		if err != nil {
			return nil, err
		}
		from = max(last+1+q.From+1, 1)
	}
	f := newWindowFiller(step, q)
	scanned := 0 // the last line looked at
	err := w.logs.LogStreamFrom(ctx, step, from-1, func(entry *model.LogEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := entry.Line + 1
		if !f.add(n, entry.Time, entry.Data) {
			return errWindowFull
		}
		scanned = n
		return nil
	})
	window := f.window
	switch {
	case err == nil, errors.Is(err, errWindowFull):
		return window, nil
	case ctx.Err() != nil && scanned > 0:
		// what was found in time, and where to go on from
		window.Next, window.StoppedBy = scanned+1, StoppedByTime
		return window, nil
	}
	return nil, err
}

// causeLine is the line of the first cause of the step at a line, 0 if it
// has none.
func (w *Windows) causeLine(ctx context.Context, step *model.Step) (int, error) {
	if w.explainer == nil {
		return 0, nil
	}
	r, err := w.explainer.Explain(ctx, step)
	if err != nil {
		return 0, err
	}
	for _, c := range r.Causes {
		if c.Line > 0 {
			return c.Line, nil
		}
	}
	return 0, nil
}

// around is a window around the line n: the lines asked before and after
// it, as many as fit its bytes, the line itself always. Of a log that ends
// before n, it is around the last line of those asked, and has none when
// the log ends before them all.
func (w *Windows) around(ctx context.Context, step *model.Step, q WindowQuery, n int) (*Window, error) {
	window := &Window{StepID: step.ID, Lines: []WindowLine{}, Around: n, Untrusted: true}
	from := max(n-(q.Lines-1)/2, 1)
	var got []WindowLine
	more, cut := false, false
	var buf []byte
	err := w.logs.LogStreamFrom(ctx, step, from-1, func(entry *model.LogEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(got) == q.Lines {
			more = true
			return errWindowFull
		}
		buf = ansi.StripLine(buf[:0], entry.Data)
		got = append(got, WindowLine{N: entry.Line + 1, T: entry.Time, Text: truncateBytes(string(buf), MaxWindowLineBytes)})
		return nil
	})
	switch {
	case err == nil, errors.Is(err, errWindowFull):
	case ctx.Err() != nil && len(got) > 0:
		more, cut = true, true
	default:
		return nil, err
	}
	if len(got) == 0 {
		return window, nil
	}
	at := len(got) - 1 // the line n, or the last before it
	for at > 0 && got[at].N > n {
		at--
	}
	cost := func(l WindowLine) int { return len(l.Text) + WindowLineBytes }
	first := got[at]
	first.Text = truncateBytes(first.Text, q.MaxBytes-WindowLineBytes)
	got[at] = first
	lo, hi, used := at, at, cost(first)
	for grew := true; grew; {
		grew = false
		if hi+1 < len(got) && used+cost(got[hi+1]) <= q.MaxBytes {
			hi++
			used += cost(got[hi])
			grew = true
		}
		if lo > 0 && used+cost(got[lo-1]) <= q.MaxBytes {
			lo--
			used += cost(got[lo])
			grew = true
		}
	}
	window.Lines = got[lo : hi+1]
	switch {
	case hi+1 < len(got):
		window.Next, window.StoppedBy = got[hi].N+1, StoppedByBytes
	case cut:
		window.Next, window.StoppedBy = got[hi].N+1, StoppedByTime
	case more:
		window.Next, window.StoppedBy = got[hi].N+1, StoppedByLines
	}
	return window, nil
}

// windowFromEnd is a window from the end of a log a store reads only whole:
// it is read once, keeping its last lines as many as the window starts
// before its end.
func (w *Windows) windowFromEnd(ctx context.Context, step *model.Step, q WindowQuery) (*Window, error) {
	keep := -q.From
	var ring []*model.LogEntry
	err := w.logs.LogStreamFrom(ctx, step, 0, func(entry *model.LogEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(ring) == keep {
			ring[0] = nil
			ring = ring[1:]
		}
		ring = append(ring, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	f := newWindowFiller(step, q)
	for _, entry := range ring {
		if !f.add(entry.Line+1, entry.Time, entry.Data) {
			break
		}
	}
	return f.window, nil
}

// windowFiller fills a window with the lines it is given: all of them, or
// those that match and the lines of context around them.
type windowFiller struct {
	window *Window
	limit  int
	budget int
	used   int
	// match, if set, tells the lines kept.
	match func([]byte) bool
	// context are the lines kept before and after a match; before holds
	// the last of the lines before the next match, after counts the lines
	// still kept after the last one.
	context int
	before  []WindowLine
	after   int
	full    bool
	buf     []byte
	lower   []byte
}

func newWindowFiller(step *model.Step, q WindowQuery) *windowFiller {
	f := &windowFiller{
		window: &Window{StepID: step.ID, Lines: []WindowLine{}, Untrusted: true},
		limit:  q.Lines,
		budget: q.MaxBytes,
	}
	switch {
	case q.Regex != nil:
		f.match = q.Regex.Match
	case q.Grep != "":
		grep := []byte(q.Grep)
		if !q.IgnoreCase {
			f.match = func(text []byte) bool { return bytes.Contains(text, grep) }
			break
		}
		grep = appendLower(nil, grep)
		f.match = func(text []byte) bool {
			f.lower = appendLower(f.lower[:0], text)
			return bytes.Contains(f.lower, grep)
		}
	}
	if f.match != nil {
		f.context = q.Context
	}
	return f
}

// add adds the line n at time t to the window if it is kept; false, with
// the window's next line set, once the window is full.
func (f *windowFiller) add(n int, t int64, data []byte) bool {
	if f.full {
		return false
	}
	f.buf = ansi.StripLine(f.buf[:0], data)
	if f.match == nil {
		return f.put(WindowLine{N: n, T: t, Text: truncateBytes(string(f.buf), MaxWindowLineBytes)})
	}
	if f.match(f.buf) {
		line := WindowLine{N: n, T: t, Text: truncateBytes(string(f.buf), MaxWindowLineBytes), Match: true}
		if len(f.before) > 0 && len(f.window.Lines) > 0 {
			// a match comes with all its context before it or in the next
			// window, which goes on from that context
			cost := len(line.Text) + WindowLineBytes
			for _, l := range f.before {
				cost += len(l.Text) + WindowLineBytes
			}
			if len(f.window.Lines)+len(f.before)+1 > f.limit {
				return f.stop(f.before[0].N, StoppedByLines)
			}
			if f.used+cost > f.budget {
				return f.stop(f.before[0].N, StoppedByBytes)
			}
		}
		for _, l := range f.before {
			if !f.put(l) {
				return false
			}
		}
		f.before = f.before[:0]
		f.after = f.context
		return f.put(line)
	}
	switch {
	case f.after > 0:
		f.after--
		return f.put(WindowLine{N: n, T: t, Text: truncateBytes(string(f.buf), MaxWindowLineBytes)})
	case f.context > 0:
		if len(f.before) == f.context {
			f.before = append(f.before[:0], f.before[1:]...)
		}
		f.before = append(f.before, WindowLine{N: n, T: t, Text: truncateBytes(string(f.buf), MaxWindowLineBytes)})
	}
	return true
}

// put puts a line in the window; false, with the line to go on from, when
// it is full. The first line is cut to the window's bytes if it is longer.
func (f *windowFiller) put(l WindowLine) bool {
	if len(f.window.Lines) == f.limit {
		return f.stop(l.N, StoppedByLines)
	}
	cost := len(l.Text) + WindowLineBytes
	if f.used+cost > f.budget {
		if len(f.window.Lines) > 0 {
			return f.stop(l.N, StoppedByBytes)
		}
		l.Text = truncateBytes(l.Text, f.budget-WindowLineBytes)
		cost = len(l.Text) + WindowLineBytes
	}
	f.window.Lines = append(f.window.Lines, l)
	f.used += cost
	return true
}

func (f *windowFiller) stop(next int, by string) bool {
	f.window.Next, f.window.StoppedBy, f.full = next, by, true
	return false
}

// appendLower appends s in lower case to dst, rune by rune; an invalid byte
// is kept as it is.
func appendLower(dst, s []byte) []byte {
	for len(s) > 0 {
		r, size := utf8.DecodeRune(s)
		if r == utf8.RuneError && size <= 1 {
			dst = append(dst, s[0])
			s = s[1:]
			continue
		}
		dst = utf8.AppendRune(dst, unicode.ToLower(r))
		s = s[size:]
	}
	return dst
}

// ForgetDeleted wraps a log store so that deleting the log of a step drops
// what the explainer keeps of it.
func ForgetDeleted(logs log.Service, x *Explainer) log.Service {
	return forgetting{Service: logs, explainer: x}
}

type forgetting struct {
	log.Service
	explainer *Explainer
}

// ReadsWhole is that of the store it wraps.
func (f forgetting) ReadsWhole() bool {
	return log.ReadsWhole(f.Service)
}

// LogMeta is that of the store it wraps.
func (f forgetting) LogMeta(ctx context.Context, step *model.Step) (log.Meta, error) {
	return log.ReadMeta(ctx, f.Service, step)
}

func (f forgetting) LogDelete(ctx context.Context, step *model.Step) error {
	err := f.Service.LogDelete(ctx, step)
	f.explainer.Forget(step.ID)
	return err
}

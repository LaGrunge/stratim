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
	"regexp"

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

// StoppedBy are all that may stop a window.
var StoppedBy = []string{StoppedByLines, StoppedByBytes, StoppedByTime}

// Window is a window of a step's log.
type Window struct {
	StepID int64 `json:"step_id"`
	// StepStatus is the step's: of one that runs, more lines may come after
	// the end of the log.
	StepStatus string `json:"step_status"`
	// Lines are the lines of the window, without escape sequences.
	Lines []WindowLine `json:"lines"`
	// NextFrom is the line to go on from for the next window; none at the
	// end of the log.
	NextFrom int `json:"next_from,omitempty"`
	// EOF tells the window ends at the end of the log, as it is now.
	EOF bool `json:"eof"`
	// StoppedBy tells what ended the window before the end of the log:
	// lines, max_bytes or timeout.
	StoppedBy string `json:"stopped_by,omitempty"`
	// Around is the line the window is around, of a window asked around a
	// line or the first cause; none of one around a cause asked of a step
	// with no cause at a line, which is the end of the log instead.
	Around int `json:"around,omitempty"`
	// Untrusted is always true: the lines are text of the log.
	Untrusted bool `json:"untrusted"`
	Gone
} //	@name	LogWindow

// WindowLine is a line of a log window.
type WindowLine struct {
	// N is its number as the UI shows it, from 1.
	N int `json:"n"`
	// TS is its time, in seconds since the step started.
	TS   int64  `json:"t_s"`
	Text string `json:"text"`
	// Styles are, of a window asked with styles, the colored pieces of the
	// text, in order: of each its start, its end and its style. The offsets
	// count UTF-16 code units. The style has in the bits 0-4 the color of the
	// text, 1 to 16 for the 16 colors of a terminal or 0 for none, in the bits
	// 5-8 the color behind it, 1 to 8 or 0, and then a bit each for bold, dim
	// and underlined. A line has 16 at most.
	Styles []ansi.Span `json:"s,omitempty" swaggertype:"array,array,integer"`
	// Match marks, of a window filtered by grep or regex, the lines that
	// match, as opposed to the lines of context around them.
	Match bool `json:"match,omitempty"`
	// Cut tells that the text is not all of the line.
	Cut bool `json:"-"`
} //	@name	LogWindowLine

// WindowQuery is what a window is asked for.
type WindowQuery struct {
	// From is the first line, from 1; a negative one counts from the end.
	From int
	// To, if set, is the last line, instead of From: of the lines up to it the
	// last that fit. One below 1 has none before it.
	To int
	// Lines are the most lines, at most MaxWindowLines.
	Lines int
	// KeepEnd gives of those lines the last that fit MaxBytes, not the first.
	KeepEnd bool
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
	// Part, if set, keeps only the lines of that part of a step with an after,
	// as if the log had no others; they keep their numbers.
	Part model.StepPart
	// Styles gives the lines with their Styles.
	Styles bool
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

// errWindowFull stops reading a log once the window is.
var errWindowFull = errors.New("the window is full")

// Window reads a window of a step's log: only its lines, and of a window
// from the end, the log's last line first. A window not full when the
// context ends gives what it has, with the line to go on from; one that got
// to none of its lines gives the context's error.
func (w *Windows) Window(ctx context.Context, step *model.Step, q WindowQuery) (*Window, error) {
	part := &Windows{logs: partOf(w.logs, step, q.Part), explainer: w.explainer}
	window, err := part.window(ctx, step, q)
	if err != nil {
		return nil, err
	}
	window.StepStatus, window.EOF = string(step.State), window.StoppedBy == ""
	if len(window.Lines) == 0 && step.LogGone(step.Attempt) {
		// a search finds nothing in a log that is there too
		meta, err := w.Meta(ctx, step)
		if err != nil {
			return nil, err
		}
		window.Gone = meta.Gone
	}
	return window, nil
}

func (w *Windows) window(ctx context.Context, step *model.Step, q WindowQuery) (*Window, error) {
	q.Lines = min(cmp.Or(max(q.Lines, 0), DefaultWindowLines), MaxWindowLines)
	q.MaxBytes = min(max(cmp.Or(q.MaxBytes, DefaultWindowBytes), MinWindowBytes), MaxWindowBytes)
	q.Context = min(max(q.Context, 0), MaxWindowContext)
	switch {
	case q.To < 0:
		return newWindowFiller(ctx, step, q).window, nil
	case q.To > 0:
		q.From, q.KeepEnd = max(q.To-q.Lines+1, 1), true
		q.Lines = q.To - q.From + 1
	case q.AroundLine > 0:
		return w.around(ctx, step, q, q.AroundLine)
	case q.AroundCause:
		line, err := w.causeLine(ctx, step, q.Part)
		if err != nil {
			return nil, err
		}
		if line > 0 {
			return w.around(ctx, step, q, line)
		}
		q.From, q.KeepEnd = -q.Lines, true // no cause at a line: the end of the log
	}
	if !q.KeepEnd {
		return w.read(ctx, step, q)
	}
	most := q.MaxBytes
	q.MaxBytes = q.Lines * (MaxWindowLineBytes + WindowLineBytes) // all of them
	window, err := w.read(ctx, step, q)
	if err != nil {
		return nil, err
	}
	if q.To > 0 {
		// a file numbered from its end begins at a line that is found, not known
		for i, l := range window.Lines {
			if l.N > q.To {
				window.Lines, window.NextFrom, window.StoppedBy = window.Lines[:i], l.N, StoppedByLines
				break
			}
		}
	}
	window.Lines = lastOf(window.Lines, most)
	return window, nil
}

// read reads a window from a line on, or from the end.
func (w *Windows) read(ctx context.Context, step *model.Step, q WindowQuery) (*Window, error) {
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
	f := newWindowFiller(ctx, step, q)
	scanned := 0 // the last line looked at
	err := w.logs.LogStreamFrom(ctx, step, from-1, func(entry *model.LogEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := entry.Line + 1
		more := f.add(n, entry.Time, entry.Data)
		if err := f.err; err != nil {
			return err
		}
		if !more {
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
		window.NextFrom, window.StoppedBy = scanned+1, StoppedByTime
		return window, nil
	}
	return nil, err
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
		// the entry is the store's again after this
		line := *entry
		line.Data = bytes.Clone(entry.Data)
		ring = append(ring, &line)
		return nil
	})
	if err != nil {
		return nil, err
	}
	f := newWindowFiller(ctx, step, q)
	for i, entry := range ring {
		if f.add(entry.Line+1, entry.Time, entry.Data) {
			continue
		}
		if f.err != nil {
			if i == 0 {
				return nil, f.err
			}
			f.window.NextFrom, f.window.StoppedBy = entry.Line+1, StoppedByTime
		}
		break
	}
	return f.window, nil
}

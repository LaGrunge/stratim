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
	"context"
	"unicode"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// lineCost is what a line of a window counts for against its bytes.
func lineCost(text string) int {
	return len(text) + WindowLineBytes
}

// windowFiller fills a window with the lines it is given: all of them, or
// those that match and the lines of context around them. A line that is
// not kept is not made a string.
type windowFiller struct {
	window *Window
	limit  int
	budget int
	used   int
	// match, if set, tells the lines kept.
	match func([]byte) bool
	// ctx bounds the time; once it is done no line is added, and err tells.
	ctx context.Context //nolint:containedctx // of the one window it is for
	err error
	// context are the lines kept before and after a match; before holds
	// the last of the lines before the next match as a ring from start, and
	// after counts the lines still kept after the last one.
	context     int
	before      []contextLine
	start, held int
	after       int
	full        bool
	buf         []byte
}

// contextLine is a line of the ring of a filler, its text reused.
type contextLine struct {
	n    int
	t    int64
	text []byte
}

func newWindowFiller(ctx context.Context, step *model.Step, q WindowQuery) *windowFiller {
	f := &windowFiller{
		ctx:    ctx,
		window: &Window{StepID: step.ID, Lines: []WindowLine{}, Untrusted: true},
		limit:  q.Lines,
		budget: q.MaxBytes,
		match:  q.Matcher(ctx),
	}
	if f.match != nil {
		f.context = q.Context
		f.before = make([]contextLine, q.Context)
	}
	return f
}

// windowLine is the line n at time t of a window, its text cut.
func windowLine(n int, t int64, text []byte, match bool) WindowLine {
	l := WindowLine{N: n, TS: t, Text: string(text), Match: match}
	l.cut(MaxWindowLineBytes)
	return l
}

// cut cuts the text to at most n bytes.
func (l *WindowLine) cut(n int) {
	if len(l.Text) > n {
		l.Text, l.Cut = truncateBytes(l.Text, n), true
	}
}

// add adds the line n at time t to the window if it is kept; false, with
// the window's next line set, once the window is full, or with err set once
// there is no more time.
func (f *windowFiller) add(n int, t int64, data []byte) bool {
	if f.full {
		return false
	}
	f.buf = ansi.StripLine(f.buf[:0], data)
	if f.match == nil {
		return f.put(windowLine(n, t, f.buf, false))
	}
	matches := f.match(f.buf)
	if f.err = f.ctx.Err(); f.err != nil {
		return false
	}
	if matches {
		return f.matched(windowLine(n, t, f.buf, true))
	}
	switch {
	case f.after > 0:
		f.after--
		return f.put(windowLine(n, t, f.buf, false))
	case f.context > 0:
		i := (f.start + f.held) % f.context
		if f.held == f.context {
			f.start = (f.start + 1) % f.context
		} else {
			f.held++
		}
		// enough to be cut as windowLine cuts it
		f.before[i] = contextLine{n: n, t: t, text: append(f.before[i].text[:0], f.buf[:min(len(f.buf), MaxWindowLineBytes+1)]...)}
	}
	return true
}

// matched adds a line that matches with its context before it: all of
// them, or, in a window that has lines, none, the next window going on from
// that context.
func (f *windowFiller) matched(line WindowLine) bool {
	context := make([]WindowLine, f.held)
	cost := lineCost(line.Text)
	for i := range f.held {
		b := f.before[(f.start+i)%f.context]
		context[i] = windowLine(b.n, b.t, b.text, false)
		cost += lineCost(context[i].Text)
	}
	f.start, f.held = 0, 0
	if len(context) > 0 && len(f.window.Lines) > 0 {
		if len(f.window.Lines)+len(context)+1 > f.limit {
			return f.stop(context[0].N, StoppedByLines)
		}
		if f.used+cost > f.budget {
			return f.stop(context[0].N, StoppedByBytes)
		}
	}
	for _, l := range context {
		if !f.put(l) {
			return false
		}
	}
	f.after = f.context
	return f.put(line)
}

// put puts a line in the window; false, with the line to go on from, when
// it is full. The first line is cut to the window's bytes if it is longer.
func (f *windowFiller) put(l WindowLine) bool {
	if len(f.window.Lines) == f.limit {
		return f.stop(l.N, StoppedByLines)
	}
	cost := lineCost(l.Text)
	if f.used+cost > f.budget {
		if len(f.window.Lines) > 0 {
			return f.stop(l.N, StoppedByBytes)
		}
		l.cut(f.budget - WindowLineBytes)
		cost = lineCost(l.Text)
	}
	f.window.Lines = append(f.window.Lines, l)
	f.used += cost
	return true
}

// lastOf are the last of the lines that fit in as many bytes: the very last
// always, cut if it is longer.
func lastOf(lines []WindowLine, most int) []WindowLine {
	first, used := len(lines), 0
	for first > 0 && used+lineCost(lines[first-1].Text) <= most {
		first--
		used += lineCost(lines[first].Text)
	}
	if first == len(lines) && first > 0 {
		first--
		lines[first].cut(most - WindowLineBytes)
	}
	return lines[first:]
}

func (f *windowFiller) stop(next int, by string) bool {
	f.window.NextFrom, f.window.StoppedBy, f.full = next, by, true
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

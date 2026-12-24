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

package ansi

import (
	"bytes"
	"unicode/utf16"
	"unicode/utf8"
)

// Style is how a piece of a line looks: the bits 0–4 are the color of its
// text, 1 to 16 for the 16 colors of a terminal and 0 for none, the bits 5–8
// the color behind it, 1 to 8 or 0, and then a bit each for bold, dim and
// underlined.
type Style int

const (
	bgShift = 5

	Bold      Style = 1 << 9
	Dim       Style = 1 << 10
	Underline Style = 1 << 11
)

// Span is a styled piece of the visible text of a line: from, to and the
// Style. Both offsets count UTF-16 code units, as the strings of JavaScript
// do, with an invalid byte as one: JSON makes it U+FFFD.
type Span [3]int

// MaxSpans are the most spans of a line; what follows them has no style. A log
// with as many in every line still scrolls within the budget of the log page
// (web-next/tests/budgets.spec.ts), one with 24 does not.
const MaxSpans = 16

// maxMarks bounds what is kept of a part of a line, whatever it has: a span
// takes two marks at most.
const maxMarks = 2 * MaxSpans

// Styler strips lines as StripLine does and keeps the styles of the last one.
// Each line starts with none, whatever the line before it left on: so a line
// looks the same wherever reading starts. A nil one only strips.
type Styler struct {
	now pen
	// marks tell from where in the text on which style holds: those of the
	// part of the line to keep so far, and from part on of the current one.
	marks []mark
	part  int
}

type mark struct {
	at    int
	style Style
}

// StripLine is the function StripLine.
func (s *Styler) StripLine(dst, line []byte) []byte {
	if s != nil {
		s.now, s.marks, s.part = pen{}, s.marks[:0], 0
	}
	return strip(dst, line, s)
}

// AppendSpans appends to dst the spans of the last line stripped, in order and
// apart from each other. The text is what StripLine appended, or its start.
func (s *Styler) AppendSpans(dst []Span, text []byte) []Span {
	if s == nil {
		return dst
	}
	first := len(dst)
	at, units := 0, 0
	// upTo is the offset in UTF-16 of the byte n; of one within a rune, of the
	// rune's end
	upTo := func(n int) int {
		for n = min(n, len(text)); at < n; {
			r, size := rune(text[at]), 1
			if r >= utf8.RuneSelf {
				r, size = utf8.DecodeRune(text[at:])
			}
			at += size
			units += utf16.RuneLen(r)
		}
		return units
	}
	for i, m := range s.marks {
		if m.style == 0 {
			continue
		}
		end := len(text)
		if i+1 < len(s.marks) {
			end = s.marks[i+1].at
		}
		from := upTo(m.at)
		to := upTo(end)
		if from == to {
			continue
		}
		if n := len(dst); n > first && dst[n-1][1] == from && dst[n-1][2] == int(m.style) {
			dst[n-1][1] = to
			continue
		}
		if len(dst)-first == MaxSpans {
			break
		}
		dst = append(dst, Span{from, to, int(m.style)})
	}
	return dst
}

// escape takes the escape sequence before the byte at of the text.
func (s *Styler) escape(seq []byte, at int) {
	if len(seq) < 3 || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return
	}
	s.now.sgr(seq[2 : len(seq)-1])
	s.mark(at, s.now.style())
}

// mark tells the style from the byte at on. The last mark of a part that has
// too many ends the styles.
func (s *Styler) mark(at int, style Style) {
	n := len(s.marks)
	if n-s.part == maxMarks {
		return
	}
	if n > s.part && s.marks[n-1].at == at {
		s.marks[n-1].style = style
		return
	}
	var was Style
	if n > s.part {
		was = s.marks[n-1].style
	}
	if style == was {
		return
	}
	if n-s.part == maxMarks-1 {
		style = 0
	}
	s.marks = append(s.marks, mark{at, style})
}

// back tells that the text now ends at the byte at.
func (s *Styler) back(at int) {
	n := len(s.marks)
	if n == s.part || s.marks[n-1].at <= at {
		return
	}
	style := s.marks[n-1].style
	for n > s.part && s.marks[n-1].at > at {
		n--
	}
	s.marks = s.marks[:n]
	s.mark(at, style)
}

// cut ends a part of the line, which has text or not, at the byte at.
func (s *Styler) cut(text bool, at int) {
	if text {
		s.marks = s.marks[:copy(s.marks, s.marks[s.part:])]
		s.part = len(s.marks)
	} else {
		s.marks = s.marks[:s.part]
	}
	s.mark(at, s.now.style())
}

// finish leaves the marks of the last part, or those of the one before it to
// keep, with the text from the byte start on.
func (s *Styler) finish(last bool, start int) {
	if last {
		s.marks = s.marks[:copy(s.marks, s.marks[s.part:])]
	} else {
		s.marks = s.marks[:s.part]
	}
	s.part = 0
	for i := range s.marks {
		s.marks[i].at -= start
	}
}

// pen is what the sequences so far have set; the colors as in Style.
type pen struct {
	fg, bg                        int
	bold, dim, underline, inverse bool
}

func (p *pen) style() Style {
	fg, bg := p.fg, p.bg
	if p.inverse {
		// the color of the text behind it
		if fg == 0 {
			fg = 8
		}
		fg, bg = 0, behind(fg)
	}
	s := Style(fg | bg<<bgShift)
	if p.bold {
		s |= Bold
	}
	if p.dim {
		s |= Dim
	}
	if p.underline {
		s |= Underline
	}
	return s
}

// behind is a color of the 16 as one of the 8 behind a text.
func behind(color int) int {
	return (color-1)&7 + 1
}

// sgr takes the parameters of a sequence ESC [ … m.
func (p *pen) sgr(params []byte) {
	if bytes.ContainsFunc(params, func(r rune) bool { return (r < '0' || r > '9') && r != ';' && r != ':' }) {
		return // a private one
	}
	r := paramReader{params: params}
	for more := true; more; {
		n, sep := r.next()
		switch n {
		case 38, 48, 58: //nolint:mnd // the color of the text, behind it, and of the line under it
			var color int
			color, sep = r.color(sep)
			switch {
			case color == 0:
			case n == 38: //nolint:mnd
				p.fg = color
			case n == 48: //nolint:mnd
				p.bg = behind(color)
			}
		case 4: //nolint:mnd
			p.underline = true
			if sep == ':' {
				// the kind of the line, 0 for none
				n, sep = r.next()
				p.underline = n != 0
			}
		default:
			p.set(n)
		}
		for sep == ':' {
			_, sep = r.next()
		}
		more = sep != 0
	}
}

// set takes a parameter that needs no other.
//
//nolint:mnd // the numbers of ECMA-48
func (p *pen) set(n int) {
	switch {
	case n == 0:
		*p = pen{}
	case n == 1:
		p.bold = true
	case n == 2:
		p.dim = true
	case n == 7:
		p.inverse = true
	case n == 21:
		p.underline = true
	case n == 22:
		p.bold, p.dim = false, false
	case n == 24:
		p.underline = false
	case n == 27:
		p.inverse = false
	case n >= 30 && n <= 37:
		p.fg = n - 30 + 1
	case n == 39:
		p.fg = 0
	case n >= 40 && n <= 47:
		p.bg = n - 40 + 1
	case n == 49:
		p.bg = 0
	case n >= 90 && n <= 97:
		p.fg = n - 90 + 9
	case n >= 100 && n <= 107:
		p.bg = n - 100 + 1
	}
}

// paramReader reads parameters apart by ; or, within one, by a colon.
type paramReader struct {
	params []byte
	i      int
}

// next is the next number, 0 if it is left out, and what comes after it: 0 at
// the end.
func (r *paramReader) next() (n int, sep byte) {
	for ; r.i < len(r.params); r.i++ {
		c := r.params[r.i]
		if c == ';' || c == ':' {
			r.i++
			return n, c
		}
		n = min(n*10+int(c-'0'), 1<<16) //nolint:mnd
	}
	return n, 0
}

// color reads a color of the 256 (5;n) or a true one (2;r;g;b), apart by ; or
// by colons, then maybe with a color space before r; 0 if it is none. It
// returns what comes after it, too.
func (r *paramReader) color(sep byte) (color int, after byte) {
	if sep == 0 {
		return 0, 0
	}
	apart := sep
	kind, sep := r.next()
	want := 0
	switch kind {
	case 5: //nolint:mnd
		want = 1
	case 2: //nolint:mnd
		want = 3
	}
	var n [4]int
	got := 0
	for sep == apart && (got < want || apart == ':' && got < len(n)) {
		n[got], sep = r.next()
		got++
	}
	switch {
	case want == 0 || got < want:
		return 0, sep
	case want == 1:
		return of256(n[0]), sep
	case got == len(n):
		return ofRGB(n[1], n[2], n[3]), sep
	}
	return ofRGB(n[0], n[1], n[2]), sep
}

// of256 is a color of the 256 as one of the 16, 0 if there is no such.
//
//nolint:mnd // the palette of xterm: 16 colors, a cube of 6×6×6, 24 greys
func of256(n int) int {
	switch {
	case n < 16:
		return n + 1
	case n < 232:
		level := func(v int) int {
			if v == 0 {
				return 0
			}
			return 55 + 40*v
		}
		n -= 16
		return ofRGB(level(n/36), level(n/6%6), level(n%6))
	case n < 256:
		grey := 8 + 10*(n-232)
		return ofRGB(grey, grey, grey)
	}
	return 0
}

// ofRGB is the one of the 16 nearest to a color, 0 if it is none: by its hue,
// as a pale red is a red and not the white that its numbers are nearest to; one
// with hardly any hue by its lightness.
//
//nolint:mnd // the 16 colors of xterm are each their own nearest
func ofRGB(r, g, b int) int {
	most, least := max(r, g, b), min(r, g, b)
	if most > 255 {
		return 0
	}
	if hue := most - least; hue < 16 || hue*6 < most {
		switch {
		case most < 64:
			return 1
		case most < 178:
			return 9
		case most < 242:
			return 8
		}
		return 16
	}
	// red, green and blue are the bits of the number of a color
	color := 1
	for i, v := range [3]int{r, g, b} {
		if 2*v > most+least {
			color += 1 << i
		}
	}
	if most > 240 {
		color += 8
	}
	return color
}

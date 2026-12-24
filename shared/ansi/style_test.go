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
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bg is a color behind a text, from 1.
func bg(color int) int { return color << bgShift }

func TestStyler(t *testing.T) {
	const bold, dim, underline = int(Bold), int(Dim), int(Underline)
	tests := []struct {
		name string
		in   string
		want []Span
	}{
		{"plain", "hello", nil},
		{"empty", "", nil},
		{"color and reset", "a \x1b[31merror\x1b[0m: boom", []Span{{2, 7, 2}}},
		{"reset without a number", "\x1b[32mok\x1b[m.", []Span{{0, 2, 3}}},
		{"to the end of the line", "\x1b[34mblue", []Span{{0, 4, 5}}},
		{"bright", "\x1b[90ma\x1b[97mb", []Span{{0, 1, 9}, {1, 2, 16}}},
		{"behind", "\x1b[41ma\x1b[107mb\x1b[49mc", []Span{{0, 1, bg(2)}, {1, 2, bg(8)}}},
		{"both", "\x1b[33;44mab\x1b[39mc", []Span{{0, 2, 4 | bg(5)}, {2, 3, bg(5)}}},
		{"bold, dim, underlined", "\x1b[1ma\x1b[2mb\x1b[22;4mc\x1b[24md", []Span{{0, 1, bold}, {1, 2, bold | dim}, {2, 3, underline}}},
		{"underlined by kind", "\x1b[4:3ma\x1b[4:0mb\x1b[21mc", []Span{{0, 1, underline}, {2, 3, underline}}},
		{"inverse is the color behind", "\x1b[7ma\x1b[31mb\x1b[92mc\x1b[27md", []Span{{0, 1, bg(8)}, {1, 2, bg(2)}, {2, 3, bg(3)}, {3, 4, 11}}},
		{"left out: italic, blink, hidden, font", "\x1b[3;5;8;11;53mtext", nil},
		{"the same again is one", "\x1b[31ma\x1b[31mb\x1b[0;31mc", []Span{{0, 3, 2}}},
		{"off and on at one place is one", "\x1b[31ma\x1b[0m\x1b[31mb", []Span{{0, 2, 2}}},
		{"with no text", "\x1b[31m\x1b[0mtext\x1b[32m", nil},
		{"an empty number is 0", "\x1b[31;ma", nil},
		{"private", "\x1b[>4;2ma\x1b[?31mb\x1b[31 mc", nil},
		{"not colors", "\x1b[31Ka\x1b]31mb\x07c", nil},

		{"256", "\x1b[38;5;1ma\x1b[38;5;12mb\x1b[38;5;208mc\x1b[38;5;196md", []Span{{0, 1, 2}, {1, 2, 13}, {2, 3, 12}, {3, 4, 10}}},
		{"256 behind", "\x1b[48;5;9ma", []Span{{0, 1, bg(2)}}},
		{"true color", "\x1b[38;2;255;0;0ma\x1b[48;2;0;0;200mb", []Span{{0, 1, 10}, {1, 2, 10 | bg(5)}}},
		{"by colons", "\x1b[38:5:2ma\x1b[38:2:205:0:0mb\x1b[38:2::0:0:238mc", []Span{{0, 1, 3}, {1, 2, 2}, {2, 3, 5}}},
		{"what follows a color", "\x1b[38;5;1;1ma\x1b[0;38:5:2;4mb", []Span{{0, 1, 2 | bold}, {1, 2, 3 | underline}}},
		{"the color of an underline", "\x1b[58;5;1ma\x1b[58;2;1;4;7mb", nil},
		{"no such color", "\x1b[38;5;256ma\x1b[38;2;1;2;256mb\x1b[38;9mc\x1b[38md\x1b[38;5me\x1b[38;2;255;0mf", nil},

		{"cyrillic", "тест \x1b[31mошибка\x1b[0m да", []Span{{5, 11, 2}}},
		{"emoji are two", "🚀\x1b[32m✓ 🚀\x1b[0m!", []Span{{2, 6, 3}}},
		{"an invalid byte is one", "\xff\x1b[31ma\xfeb", []Span{{1, 4, 2}}},
		{"within a rune", "\xd0\x1b[31m\x96x", []Span{{1, 2, 2}}},

		{"what a carriage return leaves", "\x1b[31m10%\r\x1b[32m100%\x1b[0m", []Span{{0, 4, 3}}},
		{"a color holds past one", "\x1b[31m10%\r100%", []Span{{0, 4, 2}}},
		{"the part before one", "a\x1b[31mb\x1b[0m\r\x1b[32m  ", []Span{{1, 2, 2}}},
		{"parts without text", "\x1b[31mred\r \r\x1b[32m \r", []Span{{0, 3, 2}}},
		{"an erased line", "\x1b[31mold\x1b[2K\x1b[0mnew", nil},
		{"backspace", "\x1b[31mab\x1b[32mc\b\b\x1b[34md", []Span{{0, 1, 2}, {1, 2, 5}}},
		{"backspace over a color", "a\x1b[31mb\x1b[32m\bc", []Span{{1, 2, 3}}},

		{"never ended", "a\x1b[31", nil},
		{"broken by another", "\x1b[31\x1b[32mb", []Span{{0, 1, 3}}},
		{"a huge number", "\x1b[" + strings.Repeat("9", 1<<16) + "mtext\x1b[31m!", []Span{{4, 5, 2}}},
		{"many numbers", "\x1b[" + strings.Repeat("1;", 1<<16) + "31mtext", []Span{{0, 4, 2 | bold}}},
	}
	var styler Styler
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := styler.StripLine(nil, []byte(tt.in))
			assert.Equal(t, string(StripLine(nil, []byte(tt.in))), string(text), "the text is that of StripLine")
			assert.Equal(t, tt.want, styler.AppendSpans(nil, text))
		})
	}
}

// The 16 colors of a terminal, given as true ones, are themselves.
func TestNearestOfThe16(t *testing.T) {
	for i, c := range [16][3]int{
		{0, 0, 0},
		{205, 0, 0},
		{0, 205, 0},
		{205, 205, 0},
		{0, 0, 238},
		{205, 0, 205},
		{0, 205, 205},
		{229, 229, 229},
		{127, 127, 127},
		{255, 0, 0},
		{0, 255, 0},
		{255, 255, 0},
		{92, 92, 255},
		{255, 0, 255},
		{0, 255, 255},
		{255, 255, 255},
	} {
		assert.Equal(t, i+1, ofRGB(c[0], c[1], c[2]), "color %d", i)
	}
	assert.Equal(t, 2, ofRGB(240, 139, 168), "a pale red is a red")
	for n := range 256 {
		got := of256(n)
		assert.True(t, got >= 1 && got <= 16, "%d: %d", n, got)
	}
}

func TestStylerBoundsTheSpans(t *testing.T) {
	var line strings.Builder
	for i := range 10_000 {
		fmt.Fprintf(&line, "\x1b[%dmx", 31+i%2)
	}
	var styler Styler
	text := styler.StripLine(nil, []byte(line.String()))
	assert.Len(t, text, 10_000)
	spans := styler.AppendSpans(nil, text)
	assert.Len(t, spans, MaxSpans)
	assert.Equal(t, Span{MaxSpans - 1, MaxSpans, 3}, spans[MaxSpans-1])

	// apart from each other, as a line of dots
	text = styler.StripLine(nil, []byte(strings.Repeat("\x1b[31mx\x1b[0m.", 10_000)))
	assert.Len(t, styler.AppendSpans(nil, text), MaxSpans)

	// the parts a line does not keep take no room of the last one
	text = styler.StripLine(nil, []byte(strings.Repeat("\x1b[31mx\x1b[0m.\r", 10_000)+"\x1b[32mdone"))
	assert.Equal(t, []Span{{0, 4, 3}}, styler.AppendSpans(nil, text))
	assert.LessOrEqual(t, cap(styler.marks), 4*maxMarks)
}

func TestNilStyler(t *testing.T) {
	var none *Styler
	text := none.StripLine([]byte("> "), []byte("\x1b[31mred\x1b[0m"))
	assert.Equal(t, "> red", string(text))
	assert.Nil(t, none.AppendSpans(nil, text))
}

func FuzzStyler(f *testing.F) {
	for _, s := range []string{"a\x1b[31mb\x1b[0m", "\x1b[38;2;1;2;3m🚀\b\r\x1b[7mж", "\xff\x1b[4:3m\x1b[2K", "\x1b[1mx\by\r \b"} {
		f.Add([]byte(s), 3)
	}
	f.Fuzz(func(t *testing.T, line []byte, cut int) {
		var styler Styler
		text := styler.StripLine([]byte("ж "), line)[len("ж "):]
		require.Equal(t, string(StripLine(nil, line)), string(text))
		text = text[:min(max(cut, 0), len(text))]
		units := 0
		for _, r := range string(text) {
			units += utf16.RuneLen(r)
		}
		spans := styler.AppendSpans(nil, text)
		require.LessOrEqual(t, len(spans), MaxSpans)
		at := 0
		for _, s := range spans {
			require.True(t, at <= s[0] && s[0] < s[1] && s[1] <= units && s[2] > 0, "%v of %d", spans, units)
			at = s[1]
		}
	})
}

func BenchmarkStripLine(b *testing.B) {
	plain := []byte("[ 42%] Building CXX object storage/columnstore/CMakeFiles/joblist.dir/joblist.cpp.o\n")
	colored := []byte("\x1b[0m[ 42%] \x1b[32mBuilding CXX object storage/columnstore/CMakeFiles/joblist.dir/joblist.cpp.o\x1b[0m\n")
	for name, line := range map[string][]byte{"plain": plain, "colored": colored} {
		for how, styler := range map[string]*Styler{"text": nil, "styles": {}} {
			b.Run(name+"/"+how, func(b *testing.B) {
				b.ReportAllocs()
				var buf []byte
				var spans []Span
				for b.Loop() {
					buf = styler.StripLine(buf[:0], line)
					spans = styler.AppendSpans(spans[:0], buf)
				}
			})
		}
	}
}

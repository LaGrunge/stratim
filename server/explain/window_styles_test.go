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
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// Styles in the numbers of ansi.Style.
const (
	red    = 2
	green  = 3
	yellow = 4
)

func TestWindowStyles(t *testing.T) {
	colored := strings.Join([]string{
		"plain",
		"\x1b[31mred\x1b[0m",
		"\x1b[32mтест 🚀\x1b[0m ok",
		"\x1b[33mwarn",
		"after it",
	}, "\n")
	letters := MaxWindowLineBytes / 2 // of two bytes each
	tests := []struct {
		name string
		log  string
		q    WindowQuery
		want map[int][]ansi.Span // by line
	}{
		{"from a line", colored, WindowQuery{From: 1}, map[int][]ansi.Span{1: nil, 2: {{0, 3, red}}, 3: {{0, 7, green}}, 4: {{0, 4, yellow}}, 5: nil}},
		{"from the end", colored, WindowQuery{From: -2}, map[int][]ansi.Span{4: {{0, 4, yellow}}, 5: nil}},
		{"up to a line", colored, WindowQuery{To: 2, Lines: 1}, map[int][]ansi.Span{2: {{0, 3, red}}}},
		{"around a line", colored, WindowQuery{AroundLine: 3, Lines: 3}, map[int][]ansi.Span{2: {{0, 3, red}}, 3: {{0, 7, green}}, 4: {{0, 4, yellow}}}},
		{
			"a match and its context", colored,
			WindowQuery{From: 1, Regex: regexp.MustCompile("warn"), Context: 2},
			map[int][]ansi.Span{2: {{0, 3, red}}, 3: {{0, 7, green}}, 4: {{0, 4, yellow}}, 5: nil},
		},
		{"a match is of the text", colored, WindowQuery{From: 1, Grep: "31m"}, make(map[int][]ansi.Span)},
		{
			"cyrillic cut at the limit", "\x1b[31m" + strings.Repeat("ж", letters+10) + "\x1b[32mend",
			WindowQuery{From: 1, MaxBytes: MaxWindowBytes},
			map[int][]ansi.Span{1: {{0, letters - 2, red}}}, // the … takes 3 bytes, of a letter one too many
		},
		{
			"emoji cut at the limit", "a\x1b[31m" + strings.Repeat("🚀", 2000),
			WindowQuery{From: 1, MaxBytes: MaxWindowBytes},
			map[int][]ansi.Span{1: {{1, 1 + 2*1023, red}}},
		},
		{
			"a color past the limit", strings.Repeat("x", MaxWindowLineBytes-1) + "\x1b[31mred",
			WindowQuery{From: 1, MaxBytes: MaxWindowBytes},
			map[int][]ansi.Span{1: {}},
		},
		{
			"cut to the window", "\x1b[31m" + strings.Repeat("ж", 100) + "\x1b[32m" + strings.Repeat("ж", 200),
			WindowQuery{From: 1, MaxBytes: MinWindowBytes},
			map[int][]ansi.Span{1: {{0, 100, red}, {100, 110, green}}},
		},
		{
			"cut to the window around it", "\x1b[31m" + strings.Repeat("ж", 200),
			WindowQuery{AroundLine: 1, MaxBytes: MinWindowBytes},
			map[int][]ansi.Span{1: {{0, 110, red}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, tt.log)}), nil)
			plain, err := w.Window(t.Context(), &model.Step{ID: 1}, tt.q)
			require.NoError(t, err)
			tt.q.Styles = true
			styled, err := w.Window(t.Context(), &model.Step{ID: 1}, tt.q)
			require.NoError(t, err)

			got := make(map[int][]ansi.Span)
			for i, l := range styled.Lines {
				got[l.N] = l.Styles
				styled.Lines[i].Styles = nil
			}
			assert.Equal(t, tt.want, got)
			assert.Equal(t, plain, styled, "the same window otherwise")
			for _, l := range plain.Lines {
				assert.Nil(t, l.Styles)
			}
		})
	}
}

// Whatever a log has, the colors add no more to a window than their bound.
func TestWindowStylesAreBounded(t *testing.T) {
	line := strings.Repeat("\x1b[1;4;38;5;196;48;5;21mx\x1b[0m.", 5000)
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, strings.Repeat(line+"\n", 20))}), nil)
	got, err := w.Window(t.Context(), &model.Step{ID: 1}, WindowQuery{From: 1, MaxBytes: MaxWindowBytes, Styles: true})
	require.NoError(t, err)
	require.Len(t, got.Lines, 20)
	for _, l := range got.Lines {
		assert.Len(t, l.Styles, ansi.MaxSpans)
	}
	answer, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Less(t, len(answer), 20*(MaxWindowLineBytes+64+ansi.MaxSpans*len("[4095,4096,3722],")))
}

// BenchmarkWindowStyles is a page of the log view out of a log of 300,000
// lines, one in four of them with colors, with its answer.
func BenchmarkWindowStyles(b *testing.B) {
	var log strings.Builder
	for i := range 300_000 {
		if i%4 == 0 {
			fmt.Fprintf(&log, "[%3d%%] \x1b[32mBuilding CXX object storage/x/CMakeFiles/x.dir/f%06d.cc.o\x1b[0m\n", i/3000, i)
		} else {
			fmt.Fprintf(&log, "[ RUN      ] Suite.Name/%06d of the tests of a store with columns\n", i)
		}
	}
	w := NewWindows(newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, log.String())}), nil)
	for _, styles := range []bool{false, true} {
		b.Run(fmt.Sprintf("styles=%t", styles), func(b *testing.B) {
			b.ReportAllocs()
			size := 0
			for b.Loop() {
				got, err := w.Window(b.Context(), &model.Step{ID: 1}, WindowQuery{From: 200_001, Lines: 200, MaxBytes: 262_144, Styles: styles})
				if err != nil {
					b.Fatal(err)
				}
				answer, err := json.Marshal(got)
				if err != nil {
					b.Fatal(err)
				}
				size = len(answer)
			}
			b.ReportMetric(float64(size), "answer-bytes")
		})
	}
}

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

package loggroup

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// scan gives the groups of lines "seconds text", as "from-to kind title t_s+duration_s", and
// "..." for the duration of one that goes on.
func scan(t *testing.T, step *model.Step, log string) []string {
	t.Helper()
	s := NewScanner(step)
	lines := 0
	for i, line := range strings.Split(strings.Trim(log, "\n"), "\n") {
		var at int64
		_, err := fmt.Sscanf(line, "%d", &at)
		require.NoError(t, err)
		_, text, _ := strings.Cut(line, " ")
		s.Add(&model.LogEntry{Line: i, Time: at, Data: []byte(text)})
		lines = i + 1
	}
	data, err := s.Table().Encode()
	require.NoError(t, err)
	table, err := Decode(data)
	require.NoError(t, err)
	return told(table.Of(step, lines))
}

func told(table Table) []string {
	var got []string
	for _, g := range table.Groups {
		took := "..."
		if !g.Open {
			took = strconv.FormatInt(*g.DurationS, 10)
		}
		got = append(got, fmt.Sprintf("%d-%d %s %s %d+%s", g.From, g.To, g.Kind, g.Title, g.TS, took))
	}
	return got
}

func TestGroups(t *testing.T) {
	running := &model.Step{State: model.StatusRunning, Started: 1000}
	passed := &model.Step{State: model.StatusSuccess, Started: 1000, Finished: 1060}
	after := func(from int, state model.StatusValue, finished int64) *model.Step {
		return &model.Step{State: state, Started: 1000, Finished: finished, After: &model.StepAfter{
			CommandsState: model.StatusFailure, CommandsFinished: 1020, Started: 1021, Finished: finished, LogFrom: from,
		}}
	}
	for _, tt := range []struct {
		name string
		step *model.Step
		log  string
		want []string
	}{
		{"none", passed, "0 a\n1 b", nil},
		{"commands, the first lines of none, a quiet one", passed, `
0 pulling
1 ▶  make
5 cc a.c
9 ▶  sleep 40
50 ▶  make test
51 ok`, []string{"2-3 command make 1+8", "4-4 command sleep 40 9+41", "5-6 command make test 50+10"}},
		{"the last one of a running step goes on", running, "0 ▶  a\n1 ▶  b\n7 x", []string{"1-1 command a 0+1", "2-3 command b 1+..."}},
		{"colored, and rewritten", passed, "0 \x1b[32m▶  a\x1b[0m\r\n1 \x1b[36m::group::b\x1b[0m\n60 \x1b[1mno", []string{"1-3 command a 0+60", "2-3 group b 1+59"}},
		{"groups in a command: one ends the one before, a command both", passed, `
0 ▶  bash x.sh
1 ::group::build
2 cc
3 ::group::test
4 ok
5 ::endgroup::
6 ::endgroup::
7 ::group::never ends
8 ▶  true`, []string{
			"1-8 command bash x.sh 0+8", "2-3 group build 1+2", "4-6 group test 3+2", "8-8 group never ends 7+1", "9-9 command true 8+52",
		}},
		{"a group of a plugin, without commands", passed, "0 ::group::a\n9 ::endgroup::\n9 x", []string{"1-2 group a 0+9"}},
		{"after spaces", passed, "0  \t▶    a  \n60 \x1b[1m \x1b[0m▶  b", []string{"1-1 command a 0+60", "2-2 command b 60+0"}},
		{"a command that begins with empty lines", passed, "0 ▶  \n0 \n0   \x1b[1mmake -j8\x1b[0m\n0 make test\n9 ▶  \n10 ▶  b", []string{"1-4 command make -j8 0+9", "5-5 command  9+1", "6-6 command b 10+50"}},
		{"one before the after", after(1, model.StatusSuccess, 1030), "0 ▶  \n21 x", []string{"1-1 command  0+21", "2-2 after after: 21+9"}},
		{"not at the start of a line", passed, "0 echo ▶  a\n1 see ::group::b\n2 ▶ c\n3 :: d\n4 ▶", nil},
		{"the after ends the groups before it", after(2, model.StatusFailure, 1030), `
0 ▶  make
1 ::group::x
22 ▶  tail log
23 line`, []string{"1-2 command make 0+22", "2-2 group x 1+21", "3-4 after after: 21+9", "3-4 command tail log 22+8"}},
		{"an after that wrote nothing yet", after(2, model.StatusRunning, 0), "0 ▶  make\n1 x", []string{"1-2 command make 0+21", "3-2 after after: 21+..."}},
		{"an after whose lines did not come yet", after(90, model.StatusRunning, 0), "0 ▶  make\n1 x", []string{"1-2 command make 0+21", "3-2 after after: 21+..."}},
		{"the clock went back", passed, "9 ▶  a\n3 ▶  b", []string{"1-1 command a 9+0", "2-2 command b 3+57"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, scan(t, tt.step, tt.log))
		})
	}
}

func TestTitleIsCut(t *testing.T) {
	s := NewScanner(new(model.Step))
	s.Add(&model.LogEntry{Data: []byte("▶  " + strings.Repeat("ж", 1<<20))})
	assert.Equal(t, strings.Repeat("ж", 100), s.Table().Groups[0].Title)
	s.Add(&model.LogEntry{Line: 1, Data: []byte("▶  a" + strings.Repeat("ж", 1<<20))})
	assert.Equal(t, "a"+strings.Repeat("ж", 99), s.Table().Groups[1].Title, "between two characters")
}

func TestTooManyGroups(t *testing.T) {
	step := &model.Step{State: model.StatusRunning}
	s := NewScanner(step)
	line := 0
	add := func(text string) {
		s.Add(&model.LogEntry{Line: line, Data: []byte(text)})
		line++
	}
	add("▶  a")
	for range MaxGroups - 1 {
		add("::group::b")
	}
	table := s.Table()
	assert.Len(t, table.Groups, MaxGroups)
	assert.False(t, table.TooMany)

	add("::group::b")
	add("::group::b")
	add("::endgroup::")
	table = s.Table()
	assert.True(t, table.TooMany)
	assert.Equal(t, []string{"1-2003 command a 0+..."}, told(table), "the commands stay, and the one that runs goes on")
	add("▶  c")
	assert.Equal(t, []string{"1-2003 command a 0+0", "2004-2004 command c 0+..."}, told(s.Table()))

	for range MaxGroups - 2 {
		add("▶  c")
	}
	assert.Len(t, s.Table().Groups, MaxGroups)
	add("▶  c")
	add("▶  c")
	assert.Equal(t, Table{TooMany: true}, s.Table())
	assert.Equal(t, line, s.Next())
	step.After = &model.StepAfter{Started: 5, LogFrom: line - 1}
	assert.Equal(t, []string{"4004-4004 after after: 5+..."}, told(s.Table().Of(step, line)))
}

func TestGoes(t *testing.T) {
	step := &model.Step{State: model.StatusRunning}
	s := NewScanner(step)
	for i := range 3 {
		s.Add(&model.LogEntry{Line: i})
	}
	assert.True(t, s.Goes(step))
	step.After = &model.StepAfter{Started: 1, LogFrom: 2}
	assert.False(t, s.Goes(step), "a line of the after was taken for one of the commands")
	step.After.LogFrom = 3
	assert.True(t, s.Goes(step))
	step.After.LogFrom = 2
	assert.False(t, s.Goes(step), "it moved")
}

func BenchmarkScanner(b *testing.B) {
	lines := [][]byte{[]byte("[ 12%] Building CXX object a.cpp.o"), []byte("\x1b[32m[ 13%] Building\x1b[0m CXX object b.cpp.o"), []byte("::group::a"), []byte("x")}
	b.ReportAllocs()
	for b.Loop() {
		s := NewScanner(new(model.Step))
		for i := range 300_000 {
			s.Add(&model.LogEntry{Line: i, Data: lines[i%2+2*(i%200/199)]})
		}
	}
}

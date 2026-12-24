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
	"context"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// slowRegex is about the most expensive that is taken: on a line of a MiB that
// it does not match it runs for seconds.
const slowRegex = `[^b]{0,490}b`

func TestCompileRegexSize(t *testing.T) {
	for _, expr := range []string{slowRegex, `(?:a|\pL|\w){1,100}!`, strings.Repeat("(a|b)", 51)} {
		_, err := CompileRegex(expr, true)
		require.NoError(t, err, expr)
	}
	for _, expr := range []string{`[^b]{0,1000}b`, strings.Repeat(`a{1000}`, 30), `((a{10}){10}){10}`} {
		_, err := CompileRegex(expr, false)
		require.ErrorContains(t, err, "make the numbers in {} smaller", expr)
	}
}

func TestRegexMatcherLongLines(t *testing.T) {
	filler := strings.Repeat("ж\xff page ", 1<<17)
	for expr, line := range map[string]string{
		`end$`:           filler + "the end",
		`^start.*end$`:   "start" + filler + "end",
		`\bneedle\b`:     filler + " needle " + filler,
		`needle`:         filler + "needle",
		`needle \d+x`:    "needle " + filler + "needle 12x",
		`(?i)NEEDLE|foo`: filler + "Needle",
	} {
		re, err := CompileRegex(expr, false)
		require.NoError(t, err)
		match := regexMatcher(t.Context(), re)
		assert.True(t, match([]byte(line)), expr)
		assert.False(t, match([]byte(filler)), expr)
		assert.Equal(t, re.MatchString(line+"\nneedles"), match([]byte(line+"\nneedles")), expr)
	}
}

// Long and short lines are matched by the same rules.
func TestRegexMatcherIsMatch(t *testing.T) {
	reader := func(re *regexp.Regexp, text []byte) bool {
		return re.MatchReader(&runeReader{ctx: t.Context(), text: text, left: matchRunes})
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	pick := func(of []string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(of[rnd.IntN(len(of))])
		}
		return b.String()
	}
	for range 3000 {
		expr := pick([]string{"^", "$", `\A`, `\z`, `\b`, `\B`, "a", "ab", "b", "[^a]", "a*", "(a|b)", "|", ".", `\x{FFFD}`, "ж", "(?i:B)", "(?m:^a)"}, 1+rnd.IntN(4))
		re, err := CompileRegex(expr, false)
		if err != nil {
			continue
		}
		for range 20 {
			text := []byte(pick([]string{"a", "b", "B", " ", "ж", "\xff", "\uFFFD", "\n"}, rnd.IntN(8)))
			require.Equal(t, re.Match(text), reader(re, text), "%q in %q", expr, text)
		}
	}
	filler := strings.Repeat("ab cd ", 1<<18)
	for expr, line := range map[string]string{`^needle$`: filler + "needle" + filler, `\Aabc\z`: filler + "abc", `^needle`: filler + "needle"} {
		re, err := CompileRegex(expr, false)
		require.NoError(t, err)
		require.Greater(t, len(line), matchAtOnce/regexSize(re))
		assert.False(t, regexMatcher(t.Context(), re)([]byte(line)), expr)
	}
}

func TestWindowTimeHoldsWithinALine(t *testing.T) {
	re, err := CompileRegex(slowRegex, false)
	require.NoError(t, err)
	logs := newFakeLogs(map[int64][]*model.LogEntry{1: {
		{Line: 0, Data: []byte("ab")},
		{Line: 1, Data: bytes.Repeat([]byte("a"), 4<<20)},
		{Line: 2, Data: []byte("ab")},
	}})
	step := &model.Step{ID: 1}
	read := func(from int) (*Window, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		w, err := NewWindows(logs, nil).Window(ctx, step, WindowQuery{From: from, Regex: re})
		assert.Less(t, time.Since(start), 3*time.Second)
		return w, err
	}
	w, err := read(1)
	require.NoError(t, err)
	assert.Equal(t, []int{1}, numbers(w))
	assert.Equal(t, StoppedByTime, w.StoppedBy)
	assert.Equal(t, 2, w.NextFrom)
	_, err = read(2)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

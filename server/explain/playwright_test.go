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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestPlaywright(t *testing.T) {
	const header = "  1) [webkit] › tests/menus.spec.ts:430:5 › on a phone › the menus ─────\n\n"
	const failed = "  1 failed\n    [webkit] › tests/menus.spec.ts:430:5 › on a phone › the menus ─────\n  4 passed (1.2m)\n"
	for name, tc := range map[string]struct {
		log, title string
		line       int
	}{
		"a timeout the error does not tell": {
			header + "    Test timeout of 60000ms exceeded.\n\n    Error: expect(locator).toBeVisible() failed\n\n" + failed,
			"menus.spec.ts:430 › on a phone › the menus: Test timeout of 60000ms exceeded: expect(locator).toBeVisible() failed", 5,
		},
		"a timeout alone": {
			header + "    Test timeout of 60000ms exceeded.\n\n    Error Context: test-results/error-context.md\n\n    Retry #1 ───\n\n    Error: later\n\n" + failed,
			"menus.spec.ts:430 › on a phone › the menus: Test timeout of 60000ms exceeded", 3,
		},
		"an error of another kind": {
			header + "    TypeError: x is not a function\n\n" + failed,
			"menus.spec.ts:430 › on a phone › the menus: TypeError: x is not a function", 3,
		},
		"an error with a code": {
			header + "    AssertionError [ERR_ASSERTION]: 1 == 2\n\n" + failed,
			"menus.spec.ts:430 › on a phone › the menus: AssertionError: 1 == 2", 3,
		},
		"a run of other tests passed after it": {
			header + "    Error: boom\n\n" + failed + "Running 2 tests using 1 worker\n\n  2 passed (1.0s)\n",
			"menus.spec.ts:430 › on a phone › the menus: boom", 3,
		},
		"a config without projects": {
			"  1) tests/a.spec.ts:3:1 › adds ───\n\n    Error: boom\n\n  1 failed\n    tests/a.spec.ts:3:1 › adds ───\n",
			"a.spec.ts:3 › adds: boom", 3,
		},
		"one test in two browsers": {
			"  1) [chromium] › a.spec.ts:3:1 › adds ───\n\n    Error: boom\n\n  2) [webkit] › a.spec.ts:3:1 › adds ───\n\n    Error: other\n\n" +
				"  2 failed\n    [chromium] › a.spec.ts:3:1 › adds ───\n    [webkit] › a.spec.ts:3:1 › adds ───\n",
			"a.spec.ts:3 › adds: boom", 3,
		},
		"its failure is not in the log": {
			failed, "menus.spec.ts:430 › on a phone › the menus: failed", 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var lines []Line
			for i, l := range strings.Split(tc.log, "\n") {
				lines = append(lines, Line{N: i + 1, Text: l})
			}
			c := analyze(t, &Input{Lines: lines, ExitCode: 1, State: model.StatusFailure})
			require.NotEmpty(t, c)
			assert.Equal(t, playwrightKind, c[0].Kind)
			assert.Equal(t, tc.title, c[0].Title)
			assert.Equal(t, tc.line, c[0].Line)
		})
	}
	assert.False(t, headMark("  ✓   1 [webkit] › tests/menus.spec.ts:2:1 › passes (4ms)"), "of a long log the tests that passed are not kept")
	assert.True(t, headMark(strings.SplitN(header, "\n", 2)[0]))
}

// A failure that a later run passed gives way to what failed the step after
// it, one that no later run passed does not; also far before the end of the log.
func TestPlaywrightRunAgain(t *testing.T) {
	const failed = "Running 5 tests using 1 worker\n\n  1) a.spec.ts:3:1 › adds ───\n\n    Error: boom\n\n  1 failed\n    a.spec.ts:3:1 › adds ───\n  4 passed (1.0s)\n"
	const compile = "a.cc:1:2: error: no such thing\n"
	far := strings.Repeat("noise\n", 100)
	for name, tc := range map[string]struct{ log, kind string }{
		"passed":           {failed + "Running 1 test using 1 worker\n\n  1 passed (1.0s)\n" + compile, "compile"},
		"passed on retry":  {failed + "Running 1 test using 1 worker\n\n  1 flaky\n    a.spec.ts:3:1 › adds ───\n" + compile, "compile"},
		"failed again":     {failed + failed, playwrightKind},
		"passed, no error": {compile + failed + "Running 1 test using 1 worker\n\n  1 passed (1.0s)\n", playwrightKind},
		"did not end":      {failed + "Running 1 test using 1 worker\n", playwrightKind},
		"passed, far":      {failed + far + "Running 1 test using 1 worker\n" + far + "  1 passed (1.0s)\n" + far + compile, "compile"},
		"only failed once": {far + failed, playwrightKind},
	} {
		for where, end := range map[string]string{"in the tail": "", "before the tail": filler()} {
			t.Run(name+"/"+where, func(t *testing.T) {
				logs := newFakeLogs(map[int64][]*model.LogEntry{1: entries(1, tc.log+end)})
				r, err := New(logs, Options{}).Explain(t.Context(), failedStep(1))
				require.NoError(t, err)
				require.NotEmpty(t, r.Causes)
				assert.Equal(t, tc.kind, r.Causes[0].Kind, r.Causes[0].Title)
				if tc.kind == playwrightKind {
					assert.Equal(t, "a.spec.ts:3 › adds: boom", r.Causes[0].Title)
				}
			})
		}
	}
}

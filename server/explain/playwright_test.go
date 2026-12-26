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

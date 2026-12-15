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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLooksLikeError: a warning is not an error, whatever words it has.
func TestLooksLikeError(t *testing.T) {
	for line, want := range map[string]bool{
		"npm warn exec The following package was not found and will be installed: x":          false,
		"WARNING: cannot find the cache, building from scratch":                               false,
		"warning: failed to read .git/FETCH_HEAD":                                             false,
		"  WARN something failed":                                                             false,
		"[warn] fatal flag ignored":                                                           false,
		"W: Failed to fetch http://deb.example.com/Release":                                   false,
		"#5 1.2 W: Failed to fetch http://deb.example.com/Release":                            false,
		"src/a.c:3:1: warning: unused variable 'error'":                                       false,
		"my dir/a.c:3:1: warning: unused variable 'error'":                                    false,
		`a.c(3): warning C4101: 'error': unreferenced local variable`:                         false,
		"the warning count is fine, 0 errors":                                                 false,
		"warnings: 0":                                                                         false,
		"+ ctest --test-dir build --output-on-failure":                                        false,
		"Package size limit has exceeded by 332 B":                                            true,
		"a.ts:12:4 - Unknown word (testparse)":                                                true,
		"src/a.c:3:1: error: expected ';'":                                                    true,
		"#7 3.4 main.c:12:5: error: unknown type name 'sizet'":                                true,
		"npm ERR! Missing script: \"build\"":                                                  true,
		"Warnings were treated as errors: the build failed":                                   true,
		"[warn] Code style issues found in the above file. Run Prettier with --write to fix.": true,
		"[warn] Code style issues found in 3 files. Forgot to run Prettier?":                  true,
		"[warn] docs/20-usage/97-mcp.md":                                                      false,
	} {
		assert.Equal(t, want, looksLikeError(line), line)
	}
}

// TestIsExitLine: a line that only says a command failed, or where its log
// is; not one that says why.
func TestIsExitLine(t *testing.T) {
	for line, want := range map[string]bool{
		"[ELIFECYCLE] Command failed with exit code 1.":                                true,
		"error Command failed with exit code 2.":                                       true,
		"make: *** [Makefile:12: install] Error 1":                                     true,
		"make[2]: *** [src/CMakeFiles/x.dir/build.make:76: a.o] Error 1":               true,
		"make: Target 'all' not remade because of errors.":                             true,
		"the build exited with code 2":                                                 true,
		"Error: Process completed with exit code 1.":                                   true,
		"ERROR: script returned exit code 1":                                           true,
		"npm ERR! A complete log of this run can be found in: /root/.npm/_logs/x.log":  true,
		"npm error A complete log of this run can be found in: /root/.npm/_logs/x.log": true,
		"npm error errno 1": true,
		`ERROR: failed to solve: process "/bin/sh -c make" did not complete successfully: exit code: 2`: true,
		`#7 ERROR: process "/bin/sh -c make" did not complete successfully: exit code: 2`:               true,
		"make: *** No rule to make target 'x'.  Stop.":                                                  false,
		"npm ERR! Missing script: \"build\"":                                                            false,
		"npm error code E404":                                                                           false,
		"error: cargo build exited with code 101: linker 'cc' not found":                                false,
		"error: script failed to compile":                                                               false,
	} {
		assert.Equal(t, want, isExitLine(line), line)
	}
}

func lines(text ...string) []Line {
	out := make([]Line, len(text))
	for i, s := range text {
		out[i] = Line{N: i + 1, Text: s}
	}
	return out
}

// TestGenericTitle: the title is the first line of the last group of error
// lines, without the lines a runner ends on.
func TestGenericTitle(t *testing.T) {
	c := generic(&Input{ExitCode: 2, Lines: lines(
		"cc: error: first",
		"ld: error: the cascade",
		"make: *** [Makefile:3: all] Error 1",
		"[ELIFECYCLE] Command failed with exit code 2.",
	)})
	assert.Equal(t, "exit code 2: cc: error: first", c.Title)
	assert.Equal(t, 1, c.Line)
	assert.Len(t, c.Excerpt, 4, "the group and the lines the runner ended on")

	far := append(lines("setup: cannot find a config file"), make([]Line, genericGap)...)
	for i := range far {
		far[i].N = i + 1
	}
	far = append(far, Line{N: len(far) + 1, Text: "the size limit has exceeded by 3 B"})
	c = generic(&Input{ExitCode: 1, Lines: far})
	assert.Equal(t, "exit code 1: the size limit has exceeded by 3 B", c.Title, "a line further than the gap is another group")
	assert.Len(t, c.Excerpt, 1, "an error of one line")

	c = generic(&Input{ExitCode: 2, Lines: lines("make: *** [Makefile:3: all] Error 1", "[ELIFECYCLE] Command failed with exit code 2.")})
	assert.Equal(t, "exit code 2: make: *** [Makefile:3: all] Error 1", c.Title, "only the lines a runner ends on: the first")

	long := lines("e1 error", "e2 error", "e3 error", "e4 error", "e5 error", "e6 error", "[ELIFECYCLE] Command failed with exit code 1.")
	c = generic(&Input{ExitCode: 1, Lines: long})
	assert.Equal(t, "exit code 1: e1 error", c.Title)
	require.Len(t, c.Excerpt, tailLines)
	assert.Equal(t, 1, c.Excerpt[0].N, "the excerpt starts at the title")
	assert.Equal(t, 7, c.Excerpt[tailLines-1].N, "and ends on the runner's line")

	old := append(lines("an old error"), make([]Line, genericWindow)...)
	for i := 1; i < len(old); i++ {
		old[i] = Line{N: i + 1, Text: "fine"}
	}
	c = generic(&Input{ExitCode: 1, Lines: old})
	assert.Equal(t, "exit code 1", c.Title, "an error out of the window is not read")

	// a warning just before the runner's line does not take the title from
	// an error before it, however far
	makeJ := append(lines("main.c:12:5: error: unknown type name 'sizet'"), make([]Line, genericGap+1)...)
	for i := 1; i < len(makeJ); i++ {
		makeJ[i] = Line{N: i + 1, Text: "cc -c f.c"}
	}
	n := len(makeJ)
	makeJ = append(makeJ, Line{N: n + 1, Text: "util.c:3:1: warning: unused variable 'x'"}, Line{N: n + 2, Text: "make: *** [Makefile:3: all] Error 1"})
	c = generic(&Input{ExitCode: 2, Lines: makeJ})
	assert.Equal(t, "exit code 2: main.c:12:5: error: unknown type name 'sizet'", c.Title)

	// prettier --check run straight, with no runner's line after it
	c = generic(&Input{ExitCode: 1, Lines: lines("[warn] a.md", "[warn] Code style issues found in the above file. Run Prettier with --write to fix.")})
	assert.Equal(t, "exit code 1: [warn] Code style issues found in the above file. Run Prettier with --write to fix.", c.Title)

	c = generic(&Input{ExitCode: 1})
	assert.Equal(t, "exit code 1, the log is empty", c.Title)
	assert.Equal(t, 0, c.Line)
}

// TestGenericLogs: logs of tools whose own rules may take them first.
func TestGenericLogs(t *testing.T) {
	for name, want := range map[string]string{
		"compiler_cascade_make": "exit code 2: main.c:12:5: error: unknown type name 'sizet'",
		"docker_buildkit":       "exit code 1: #7 3.4 main.c:12:5: error: unknown type name 'sizet'",
		"ninja_compile_error":   "exit code 1: FAILED: storage/columnstore/utils/CMakeFiles/x.dir/a.cpp.o",
		"ctest_summary":         "exit code 8: 2/3 Test #2: dataconvert ...................***Failed    0.20 sec",
		// a check that fails on warnings alone, not the setup notice before
		"prettier_check": "exit code 1: [warn] Code style issues found in the above file. Run Prettier with --write to fix.",
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "generic", name+".log"))
			require.NoError(t, err)
			code := map[string]int{"compiler_cascade_make": 2, "ctest_summary": 8}[name]
			if code == 0 {
				code = 1
			}
			c := generic(&Input{ExitCode: code, Lines: lines(strings.Split(strings.TrimSpace(string(data)), "\n")...)})
			assert.Equal(t, want, c.Title)
		})
	}
}

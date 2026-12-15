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
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLooksLikeError: a warning is not an error, whatever words it has.
func TestLooksLikeError(t *testing.T) {
	for line, want := range map[string]bool{
		"npm warn exec The following package was not found and will be installed: x": false,
		"WARNING: cannot find the cache, building from scratch":                      false,
		"warning: failed to read .git/FETCH_HEAD":                                    false,
		"[warn] fatal flag ignored":                                                  false,
		"W: Failed to fetch http://deb.example.com/Release":                          false,
		"src/a.c:3:1: warning: unused variable 'error'":                              false,
		"Package size limit has exceeded by 332 B":                                   true,
		"a.ts:12:4 - Unknown word (testparse)":                                       true,
		"src/a.c:3:1: error: expected ';'":                                           true,
		"npm ERR! Missing script: \"build\"":                                         true,
		"the warning count is fine, 0 errors":                                        false,
	} {
		assert.Equal(t, want, looksLikeError(line), line)
	}
}

// TestGenericTitle: the title is the last error-like line that says more
// than that a command failed.
func TestGenericTitle(t *testing.T) {
	in := &Input{ExitCode: 2, Lines: []Line{
		{N: 1, Text: "cc: error: first"},
		{N: 2, Text: "ld: error: the real one"},
		{N: 3, Text: "make: *** [Makefile:3: all] Error 1"},
		{N: 4, Text: "[ELIFECYCLE] Command failed with exit code 2."},
	}}
	c := generic(in)
	assert.Equal(t, "exit code 2: ld: error: the real one", c.Title)
	assert.Equal(t, 2, c.Line)
	assert.Len(t, c.Excerpt, 4)

	in.Lines = in.Lines[2:]
	c = generic(in)
	assert.Equal(t, "exit code 2: [ELIFECYCLE] Command failed with exit code 2.", c.Title, "only wrappers: the last")
}

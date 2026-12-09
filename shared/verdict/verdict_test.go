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

package verdict

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLine(t *testing.T) {
	assert.Equal(t, "END success", Line(End, "success"))
	assert.Equal(t, "END unknown", Line(End, ""), "an empty status still has a word after END")
	assert.Equal(t, "MET step:a b · step_finished", Line(Met, "step:a\nb", "step_finished", ""))
	assert.Equal(t, "WAIT x [2J y", Line(Wait, "x\x1b[2J\ty"), "control characters are spaces")
	assert.LessOrEqual(t, len(Line(End, strings.Repeat("é", 300))), len("END ")+200)
}

func TestEndLine(t *testing.T) {
	assert.Equal(t, "END failure", EndLine("failure", "finished", true))
	assert.Equal(t, "END failure", EndLine("failure", "", false))
	assert.Equal(t, "END failure · met failed", EndLine("failure", "failed", true))
	assert.Equal(t, "END success · failed never came", EndLine("success", "failed", false))
	assert.Equal(t, "END failure · met step:t · step failure", EndLine("failure", "step:t", true, "step failure"))
}

func TestFinal(t *testing.T) {
	for line, final := range map[string]bool{
		"END success": true, "MET failed": true, "NEVER step:x · step_skipped": true,
		"WAIT not ended": false, "ERROR the watch could not run": false, "ENDING": false, "": false,
	} {
		assert.Equal(t, final, Final(line), line)
	}
}

func TestWaitLine(t *testing.T) {
	assert.Equal(t, "WAIT not ended after 50s — call ci_wait again", WaitLine("running", "not ended after 50s", "call ci_wait again"))
	assert.Equal(t, "WAIT not ended after 50s: the pipeline was blocked when last seen, it waits for the approval of a person — call ci_wait again",
		WaitLine(Blocked, "not ended after 50s", "call ci_wait again"))
	assert.False(t, Final(WaitLine(Blocked, "x", "y")), "a blocked pipeline is no verdict")
}

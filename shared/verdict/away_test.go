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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestServerAway(t *testing.T) {
	assert.Equal(t, "WAIT the server is restarting — call ci_wait again", WaitLine("running", ServerAway(0), CallWaitAgain))
	assert.Equal(t, "WAIT the server is restarting or cannot be reached, away for 3m — call ci_wait again",
		WaitLine("", ServerAway(3*time.Minute+20*time.Second), CallWaitAgain))
	assert.Equal(t, "WAIT the server is restarting: the pipeline was blocked when last seen, it waits for the approval of a person — call ci_wait again",
		WaitLine(Blocked, ServerAway(0), CallWaitAgain))
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second: "0s", 0: "0s", 1500 * time.Millisecond: "1s", 59 * time.Second: "59s",
		time.Minute: "1m", 10*time.Minute + 59*time.Second: "10m", 65 * time.Minute: "1h05m",
	} {
		assert.Equal(t, want, Duration(d), d)
	}
}

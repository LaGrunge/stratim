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
	"fmt"
	"time"
)

// WaitTool is the name of the MCP tool that waits for a pipeline.
const WaitTool = "ci_wait"

// CallWaitAgain is what to do on a WAIT of WaitTool.
const CallWaitAgain = "call " + WaitTool + " again"

// serverAway is why a wait is not decided while the server restarts.
const serverAway = "the server is restarting"

// ServerAway is why a wait is not decided while the server is away: it
// restarts, as the server itself tells; of a client that could not reach it
// for the time given, also how long it has been away.
func ServerAway(away time.Duration) string {
	if away <= 0 {
		return serverAway
	}
	return serverAway + " or cannot be reached, away for " + Duration(away)
}

// Duration is a duration as a verdict tells it: whole seconds under a
// minute, whole minutes under an hour, else hours and minutes.
func Duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	default:
		return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
}

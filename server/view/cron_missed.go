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

package view

import (
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// cronLate is how long after it was due a cron nobody tried is told as missed:
// the scheduler looks every minute.
const cronLate = 5 * time.Minute

// HeadMissed is the last run of a cron that could not start, told until one
// does.
type HeadMissed struct {
	// At is when it was due.
	At string `json:"at"`
	// Code is why: forge, token, repo, branch, owner, unsettled, store, no_config,
	// filtered, schedule, stopped, or late when the server has not tried yet. More may
	// come.
	Code string `json:"code"`
	// Text says so in words.
	Text string `json:"text"`
	// RetryAt is when it is tried again; none when it is given up.
	RetryAt string `json:"retry_at,omitempty"`
} //	@name	HeadMissed

func newHeadMissed(repo *model.Repo, c *model.Cron, now time.Time) *HeadMissed {
	switch {
	case !c.Enabled || !repo.IsActive: // it is not to run
		return nil
	case c.NextExec > 0 && now.Sub(time.Unix(c.NextExec, 0)) > cronLate:
		return &HeadMissed{At: TimeAt(c.NextExec), Code: string(model.CronMissedLate), Text: model.CronMissedLate.Text()}
	case c.MissedAt == 0:
		return nil
	}
	m := &HeadMissed{At: TimeAt(c.MissedAt), Code: string(c.MissedReason), Text: c.MissedReason.Text()}
	if c.DueAt == c.MissedAt {
		m.RetryAt = TimeAt(c.RetryAt)
	}
	return m
}

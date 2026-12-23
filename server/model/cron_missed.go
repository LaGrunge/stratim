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

package model

// CronMissed is why a run of a cron could not start.
type CronMissed string //	@name	CronMissed

const (
	// CronMissedForge: the forge did not answer, or with an error.
	CronMissedForge CronMissed = "forge"
	// CronMissedToken: the forge refused the token of the repo's user.
	CronMissedToken CronMissed = "token"
	// CronMissedBranch: the forge tells of no such branch.
	CronMissedBranch CronMissed = "branch"
	// CronMissedOwner: the repo's user is not known any more.
	CronMissedOwner CronMissed = "owner"
	// CronMissedStore: the database failed.
	CronMissedStore CronMissed = "store"
	// CronMissedNoConfig: there is no config.
	CronMissedNoConfig CronMissed = "no_config"
	// CronMissedFiltered: no workflow can run on the cron, on any night.
	CronMissedFiltered CronMissed = "filtered"
	// CronMissedSchedule: the schedule gives no next time.
	CronMissedSchedule CronMissed = "schedule"
	// CronMissedLate: the server has not tried yet. It is not stored.
	CronMissedLate CronMissed = "late"
)

// Text tells users the reason, and nothing the forge or the database said.
func (m CronMissed) Text() string {
	switch m {
	case CronMissedForge:
		return "the forge did not answer as it should"
	case CronMissedToken:
		return "the forge refused the access token of the user the repository was enabled by: that user has to log in again"
	case CronMissedBranch:
		return "the forge has no such branch, or the access token may not read it"
	case CronMissedOwner:
		return "the user the repository was enabled by is gone: repair the repository in its settings"
	case CronMissedStore:
		return "the server's database failed"
	case CronMissedNoConfig:
		return "the branch has no config, or the access token may not read it"
	case CronMissedFiltered:
		return "no workflow can run on this cron: the when of each leaves it out"
	case CronMissedSchedule:
		return "the schedule gives no next time"
	case CronMissedLate:
		return "the server has not started it yet"
	}
	return "it could not start"
}

// OweNone has the cron owe no run any more.
func (c *Cron) OweNone() {
	c.DueAt, c.RetryAt, c.RetryUntil, c.Tries = 0, 0, 0, 0
}

// Started is that the run the cron owed is made: no run is missed any more.
func (c *Cron) Started() {
	c.OweNone()
	c.MissedAt, c.MissedReason = 0, ""
}

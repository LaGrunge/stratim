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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestNewHeadMissed(t *testing.T) {
	now := time.Unix(10_000, 0)
	active := &model.Repo{IsActive: true}
	const soon, late = 10_060, 10_000 - 301
	forge := model.CronMissedForge
	for _, tt := range []struct {
		name string
		repo *model.Repo
		cron model.Cron
		want *HeadMissed
	}{
		{"none", active, model.Cron{NextExec: soon}, nil},
		{"due, the scheduler comes each minute", active, model.Cron{NextExec: 10_000 - 300}, nil},
		{"late", active, model.Cron{NextExec: late}, &HeadMissed{At: TimeAt(late), Code: "late", Text: model.CronMissedLate.Text()}},
		{"late, and the one before missed", active, model.Cron{NextExec: late, MissedAt: 5000, MissedReason: forge}, &HeadMissed{At: TimeAt(late), Code: "late", Text: model.CronMissedLate.Text()}},
		{"of a repo that is off", &model.Repo{}, model.Cron{NextExec: late}, nil},
		{"given up", active, model.Cron{NextExec: soon, MissedAt: 9000, MissedReason: forge}, &HeadMissed{At: TimeAt(9000), Code: "forge", Text: forge.Text()}},
		{"tried again", active, model.Cron{NextExec: soon, MissedAt: 9000, DueAt: 9000, RetryAt: 10_010, MissedReason: forge}, &HeadMissed{At: TimeAt(9000), Code: "forge", Text: forge.Text(), RetryAt: TimeAt(10_010)}},
		{"the next is on its way", active, model.Cron{NextExec: soon, MissedAt: 9000, DueAt: 9900, RetryAt: 10_010, MissedReason: forge}, &HeadMissed{At: TimeAt(9000), Code: "forge", Text: forge.Text()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cron.Enabled = true
			assert.Equal(t, tt.want, newHeadMissed(tt.repo, &tt.cron, now))
			tt.cron.Enabled = false
			assert.Nil(t, newHeadMissed(tt.repo, &tt.cron, now), "one that is off owes no run")
		})
	}
}

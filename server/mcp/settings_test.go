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

package mcp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func TestSettings(t *testing.T) {
	h := newHarness(t)
	h.backend.settings = []model.LevelSettings{{Level: model.SettingsRepo, Name: "lagrunge/stratim"}, {Level: model.SettingsOrg}}
	assert.Equal(t, "lagrunge/stratim · settings\nreview_before_merge: required · the default", h.ok("ci_settings", map[string]any{"repo": "lagrunge/stratim"}))

	h.backend.settings[1].ReviewBeforeMerge = new(model.ReviewNotRequired)
	h.defaults = Defaults{Repo: "lagrunge/stratim"}
	assert.Equal(t, "lagrunge/stratim · settings\nreview_before_merge: not_required · set by the org", h.ok("ci_settings", nil))

	text, isError := h.call("ci_settings", map[string]any{"repo": "a/b"})
	assert.True(t, isError)
	assert.Contains(t, text, "not_found")
	h.defaults = Defaults{}
	_, isError = h.call("ci_settings", nil)
	assert.True(t, isError, "of no repo")
	_, isError = h.call("ci_settings", map[string]any{"repo": "lagrunge/stratim", "review_before_merge": "required"})
	assert.True(t, isError, "it changes nothing")
}

func TestPullsUnreviewed(t *testing.T) {
	h := newHarness(t)
	h.backend.pulls = &view.PullList{Items: []view.PullView{{
		Repo: "lagrunge/stratim", Number: 7, Title: "Sort", Author: "anna",
		Group: "approved_merge", MoverRole: "author", Movers: []string{"anna"}, Unreviewed: true,
		WaitingSince: now.Add(-time.Hour).Format(time.RFC3339),
	}}}
	assert.Contains(t, h.ok("ci_pulls", nil), "nobody reviewed it, none is required here")

	h.backend.pulls.Items[0].Tickets = []view.TicketView{{Key: "ABC-1", URL: "https://a.b/ABC-1"}, {Key: "ABC-2", URL: "https://a.b/ABC-2"}}
	assert.Contains(t, h.ok("ci_pulls", nil), " · tickets ABC-1 https://a.b/ABC-1, ABC-2 https://a.b/ABC-2 | Sort")
}

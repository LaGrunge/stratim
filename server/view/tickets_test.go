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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// settingsStore tells of which repos the settings are read, or fails.
type settingsStore struct {
	store.Store
	asked [][]int64
	err   error
}

func (s *settingsStore) RepoSettings(ids ...int64) (map[int64]model.SettingsInForce, error) {
	s.asked = append(s.asked, ids)
	is := model.ResolveSettings([]model.LevelSettings{{Settings: model.Settings{
		Trackers: map[string]model.Tracker{"ABC": {URL: "https://jira.example.com/{key}"}},
	}}})
	return map[int64]model.SettingsInForce{1: is, 2: is}, s.err
}

func TestTicketsOf(t *testing.T) {
	st := new(settingsStore)
	assert.Equal(t, [][]TicketView{nil, nil}, ticketsOf(st, named{1, "Sort", "main"}, named{2, "Sort", "main"}))
	assert.Empty(t, st.asked, "none can name a ticket: no read")

	abc := func(n string) []TicketView {
		return []TicketView{{Key: "ABC-" + n, URL: "https://jira.example.com/ABC-" + n}}
	}
	assert.Equal(t, [][]TicketView{abc("1"), nil, abc("2"), abc("3"), nil},
		ticketsOf(st, named{1, "ABC-1", "main"}, named{3, "Sort", "main"}, named{1, "Sort", "abc-2"}, named{2, "ABC-3", ""}, named{4, "ABC-5", ""}))
	assert.Equal(t, [][]int64{{1, 2, 4}}, st.asked, "one read, of those that may")

	st.err = errors.New("no database")
	assert.Equal(t, [][]TicketView{nil}, ticketsOf(st, named{1, "ABC-1", ""}))
}

// TestNamedBy: the branch of the work, not the one it goes into.
func TestNamedBy(t *testing.T) {
	push := &model.Pipeline{RepoID: 1, Event: model.EventPush, Branch: "abc-1", Message: "ABC-2 Sort\n\nABC-3"}
	assert.Equal(t, named{1, "ABC-2 Sort", "abc-1"}, namedBy(push))
	pull := &model.Pipeline{RepoID: 1, Event: model.EventPull, PullRequest: "7", Branch: "rel-10", Refspec: "abc-1:rel-10", Title: "Sort"}
	assert.Equal(t, named{1, "Sort", "abc-1"}, namedBy(pull))
}

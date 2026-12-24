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

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func inForce(trackers map[string]Tracker) SettingsInForce {
	return ResolveSettings([]LevelSettings{{Level: SettingsRepo, Trackers: trackers}})
}

func TestTickets(t *testing.T) {
	is := inForce(map[string]Tracker{
		"ABC": {URL: "https://jira.example.com/browse/{key}"},
		"DOC": {URL: "http://docs.example.com:8080/issue?id={number}#{key}"},
		"FIX": {URL: "https://fix.example.com/{key}"},
		"M2":  {URL: "https://m2.example.com/{key}"},
		"OFF": {Off: true},
	})
	for _, tt := range []struct{ title, branch, want string }{
		{"ABC-12 Sort", "", "ABC-12"},
		{"[ABC-12] Sort", "", "ABC-12"},
		{"ABC-12: Sort (DOC-3)", "", "ABC-12 DOC-3"},
		{"Revert \"ABC-12\", ABC-13.", "", "ABC-12 ABC-13"},
		{"Sort", "feat/abc-12-sort", "ABC-12"},
		{"Sort", "anna_ABC-12_sort", "ABC-12"},
		{"Sort", "abc-12", "ABC-12"},
		{"DOC-3 and ABC-12", "abc-12/doc-4", "DOC-3 ABC-12 DOC-4"},
		{"M2-7", "m2-8", "M2-7 M2-8"},
		// a title is prose: only a key in capitals is one
		{"A fix-2 for abc-12 and Abc-12", "", ""},
		{"Sort", "fix-2", "FIX-2"},
		// of no tracker here
		{"UTF-8, SHA-256 and CVE-2026-1", "utf-8", ""},
		{"OFF-1", "off-1", ""},
		// longer words and numbers
		{"XABC-12 ABCD-12 ABC-12x ABC-12é éABC-12", "", ""},
		{"ABC-12345678 ABC-0 ABC-012 ABC- ABC-x -12", "", ""},
		{"ABC-1234567", "", "ABC-1234567"},
		{"X-ABC-13", "", "ABC-13"},
		// a date, a version, the key of another list
		{"ABC-12-34 ABC-2026-12-23 ABC-5.1.2 ABC-5.1", "", ""},
		{"Sort", "fix-2026-12-23", ""},
		{"Sort", "npm/fix-5.1.2", ""},
		{"ABC-12.", "fix-2-sort", "ABC-12 FIX-2"},
		{"ABC-12-", "fix-3.x", "ABC-12 FIX-3"},
		{"", "", ""},
	} {
		var keys []string
		for _, ticket := range is.Tickets(tt.title, tt.branch) {
			keys = append(keys, ticket.Key)
		}
		assert.Equal(t, tt.want, strings.Join(keys, " "), "%q of %q", tt.title, tt.branch)
		if tt.want != "" {
			assert.True(t, MayNameTicket(tt.title) || MayNameTicket(tt.branch), "%q of %q", tt.title, tt.branch)
		}
	}
	assert.Equal(t, []Ticket{
		{Key: "ABC-12", URL: "https://jira.example.com/browse/ABC-12"},
		{Key: "DOC-3", URL: "http://docs.example.com:8080/issue?id=3#DOC-3"},
	}, is.Tickets("ABC-12", "doc-3"))

	var many strings.Builder
	for i := range 20 {
		fmt.Fprintf(&many, "ABC-%d ", i+1)
	}
	assert.Len(t, is.Tickets(many.String(), "doc-1"), MaxTickets)
	none := inForce(nil)
	assert.Nil(t, none.Tickets("ABC-12", "abc-12"))
	assert.False(t, MayNameTicket("Sort the rows, x-ray and no-1a"))
}

func TestTrackersValidate(t *testing.T) {
	ok := func(address string) string { return `{"ABC":{"url":"` + address + `"}}` }
	for value, want := range map[string]string{
		ok("https://jira.example.com/browse/{key}"): "",
		ok("HTTP://10.0.0.1:8080/?id={number}"):     "",
		`{"ABC":null}`:                              "",
		`{"ABC":{"off":true}}`:                      "",
		`{}`:                                        "",
		ok("https://x.example.com/" + strings.Repeat("a", maxTrackerURL)): "at most",
		ok("https://jira.example.com/browse/"):                            "want {key}",
		ok("https://jira.example.com/{id}/{key}"):                         "no braces",
		ok("https://{key}.example.com/"):                                  "ABC: url:",
		ok("https://example.com{number}/{key}"):                           "ABC: url:",
		ok("https://anna:secret@example.com/{key}"):                       "no user",
		ok("https://good.example.com@example.com/{key}"):                  "no user",
		ok("javascript:alert('{key}')"):                                   "http or https",
		ok("ftp://example.com/{key}"):                                     "http or https",
		ok("//example.com/{key}"):                                         "http or https",
		ok("/browse/{key}"):                                               "http or https",
		ok("https:///{key}"):                                              "a host",
		ok("https:example.com/{key}"):                                     "a host",
		ok(`https://example.com\\@other.example.com/{key}`):               "backslashes",
		ok("https://example.com/a b/{key}"):                               "no spaces",
		ok(`https://example.com/\n{key}`):                                 "no spaces",
		ok(`https://example.com/\u202e{key}`):                             "control characters",
		`{"abc":{"url":"https://example.com/{key}"}}`:                     "capitals",
		`{"A":{"off":true}}`:                                              "capitals",
		`{"ABCDEFGHIJK":null}`:                                            "capitals",
		`{"2AB":{"off":true}}`:                                            "capitals",
		`{"ABC":{}}`:                                                      "want {",
		`{"ABC":{"off":false}}`:                                           "want {",
		`{"ABC":{"off":true,"url":"https://a.b/{key}"}}`:                  "want {",
		`{"ABC":{"url":"https://a.b/{key}","name":"x"}}`:                  "want {",
		`{"ABC":"https://a.b/{key}"}`:                                     "want {",
		`[]`:                                                              "want an object",
		`"https://a.b/{key}"`:                                             "want an object",
	} {
		err := SettingsPatch{SettingTrackers: json.RawMessage(value)}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings))
		if want == "" {
			assert.NoError(t, err, value)
		} else {
			assert.ErrorContains(t, err, want, value)
		}
	}
	assert.NoError(t, SettingsPatch{SettingTrackers: []byte("null")}.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)))
	assert.True(t, SettingsPatch{SettingTrackers: nil}.Judges())
}

// TestTrackersMerge: a change is of the entries it names.
func TestTrackersMerge(t *testing.T) {
	apply := func(stored, change string) string {
		t.Helper()
		next, err := SettingsPatch{SettingTrackers: json.RawMessage(change)}.Apply(stored)
		require.NoError(t, err)
		return next
	}
	stored := apply("", `{"ABC":{"url":"https://a.b/{key}"},"DOC":{"off":true}}`)
	assert.JSONEq(t, `{"trackers":{"ABC":{"url":"https://a.b/{key}"},"DOC":{"off":true}}}`, stored)
	assert.JSONEq(t, stored, apply(stored, `{}`))
	stored = apply(stored, `{"DOC":null,"FIX":{"off":true}}`)
	assert.JSONEq(t, `{"trackers":{"ABC":{"url":"https://a.b/{key}"},"FIX":{"off":true}}}`, stored)
	assert.Empty(t, apply(stored, `{"ABC":null,"FIX":null}`))
	assert.Empty(t, apply(stored, `null`))
	assert.JSONEq(t, `{"trackers":{"ABC":{"new":1},"FIX":{"off":true}}}`, apply(`{"trackers":{"ABC":{"new":1}}}`, `{"FIX":{"off":true}}`), "of a newer server")
	assert.JSONEq(t, `{"trackers":{"FIX":{"off":true}}}`, apply(`{"trackers":[1]}`, `{"FIX":{"off":true}}`))

	many := make(map[string]Tracker)
	for i := range MaxTrackers {
		many[fmt.Sprintf("P%d", i)] = Tracker{Off: true}
	}
	change, err := json.Marshal(many)
	require.NoError(t, err)
	full := apply("", string(change))
	_, err = SettingsPatch{SettingTrackers: []byte(`{"ABC":{"off":true}}`)}.Apply(full)
	refused := new(SettingError)
	require.ErrorAs(t, err, &refused)
	assert.EqualError(t, refused, "trackers: want 50 at most")
	apply(full, `{"P1":null,"ABC":{"off":true}}`)

	// each within its limit, and all of them more than is stored of a level
	for prefix := range many {
		many[prefix] = Tracker{URL: "https://a.b/{key}" + strings.Repeat("&", maxTrackerURL-len("https://a.b/{key}"))}
	}
	change, err = json.Marshal(many)
	require.NoError(t, err)
	long := SettingsPatch{SettingTrackers: change}
	require.NoError(t, long.Validate(SettingsRepo, SettingForAdmins, new(ServerSettings)))
	_, err = long.Apply("")
	require.ErrorAs(t, err, &refused)
	assert.ErrorContains(t, refused, "trackers: too long: want 32767 bytes at most")
}

// TestSettingsSizeToldApart: whether what a bot token changes fits does not depend on
// the settings it does not see.
func TestSettingsSizeToldApart(t *testing.T) {
	logins := func(n int) []string {
		all := make([]string, n)
		for i := range all {
			all[i] = fmt.Sprintf("%d%s", i, strings.Repeat("a", 480))
		}
		return all
	}
	hidden := func(n int) string {
		stored, err := ApprovalNeverFor.Patch(logins(n)).Apply("")
		require.NoError(t, err)
		return stored
	}
	refused, fits := 0, 0
	for n := range 80 {
		trackers := make(map[string]Tracker)
		for i := range 50 {
			trackers[fmt.Sprintf("P%d", i)] = Tracker{URL: "https://a.b/{key}" + strings.Repeat("&", 90+n/4) + strings.Repeat("a", n%4)}
		}
		change, err := json.Marshal(trackers)
		require.NoError(t, err)
		patch := SettingsPatch{SettingTrackers: change}
		_, short := patch.Apply(hidden(1))
		next, long := patch.Apply(hidden(60))
		assert.Equal(t, short, long)
		if long == nil {
			fits++
			assert.LessOrEqual(t, len(next), maxStoredSettings, "both fit")
		} else {
			refused++
		}
	}
	assert.Positive(t, fits)
	assert.Positive(t, refused, "the limit is among them")

	_, err := ApprovalNeverFor.Patch(logins(80)).Apply("")
	assert.ErrorContains(t, err, "approval.never_for: too long")
}

// TestTrackersRead: one that cannot be read does not take the others with it.
func TestTrackersRead(t *testing.T) {
	s, err := ReadSettings(SettingsRepo, `{"trackers":{"ABC":{"url":"https://a.b/{key}","new":1},"DOC":{"url":"javascript:{key}"},"low":{"off":true}},"review_before_merge":"required"}`)
	assert.Equal(t, map[string]Tracker{"ABC": {URL: "https://a.b/{key}"}}, s.Trackers)
	assert.Equal(t, new(ReviewRequired), ReviewBeforeMerge.Own(&s))
	assert.ErrorContains(t, err, "DOC: url")
	assert.ErrorContains(t, err, `"low"`)
	s, err = ReadSettings(SettingsRepo, `{"trackers":[1],"review_before_merge":"required"}`)
	assert.Empty(t, s.Trackers)
	assert.Equal(t, new(ReviewRequired), ReviewBeforeMerge.Own(&s))
	assert.Error(t, err)
}

// TestTrackersResolve: each prefix is of the nearest level that has it.
func TestTrackersResolve(t *testing.T) {
	repo, org := SettingsSource{Level: SettingsRepo, ID: 7, Name: "o/a"}, SettingsSource{Level: SettingsOrg, ID: 3, Name: "o"}
	ours, theirs, off := Tracker{URL: "https://repo/{key}"}, Tracker{URL: "https://org/{key}"}, Tracker{Off: true}
	got := ResolveSettings([]LevelSettings{
		{SettingsSource: repo, Trackers: map[string]Tracker{"ABC": ours, "DOC": off, "OWN": ours}},
		{SettingsSource: org, Trackers: map[string]Tracker{"ABC": theirs, "DOC": theirs, "ORG": theirs}},
	})
	assert.Equal(t, map[string]SettingInForce[Tracker]{
		"ABC": {Value: ours, From: repo, Own: &ours, Inherited: theirs},
		"DOC": {Value: off, From: repo, Own: &off, Inherited: theirs},
		"OWN": {Value: ours, From: repo, Own: &ours, Inherited: off},
		"ORG": {Value: theirs, From: org, Inherited: theirs},
	}, got.Trackers)
	assert.Equal(t, []Ticket{{"ABC-1", "https://repo/ABC-1"}, {"ORG-1", "https://org/ORG-1"}}, got.Tickets("ABC-1 DOC-1 ORG-1", ""))
	assert.Nil(t, ResolveSettings(nil).Trackers)
}

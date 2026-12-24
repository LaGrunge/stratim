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

package woodpecker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPulls(t *testing.T) {
	var path, query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.EscapedPath(), r.URL.RawQuery
		switch r.URL.Path {
		case "/api/v2/pulls":
			_, _ = w.Write([]byte(`{"items":[{"repo":"o/r","repo_id":1,"number":7,"title":"T","draft":false,"bucket":"fix_ci",` +
				`"attempt":2,"head":{"id":9,"number":4,"status":"failure"},"workflows":[{"name":"lint","status":"failure"}]}],` +
				`"counts":{"fix_ci":1,"rerun_ci":0,"approve":0,"running":0,"green":0,"total":1},"event_id":5}`))
		case "/api/v2/pulls/o/r x/7", "/api/v2/pulls/grp/sub/proj/7":
			_, _ = w.Write([]byte(`{"pull":{"repo":"o/r x","number":7,"bucket":"green","state":"open"},"commits":[{"sha":"c1","is_head":true,` +
				`"attempts":[{"pipeline":{"id":9},"attempt":1,"superseded":false,"workflows":[{"name":"b","pid":1,"status":"success",` +
				`"failed_step":null,"flaky":true}]}]}],"rows":["b"],"event_id":6}`))
		case "/api/v2/people":
			_, _ = w.Write([]byte(`{"items":[{"login":"anna","avatar":"a"}],"since":"2026-01-01T00:00:00Z","errors":[{"repo":"o/r","code":"history_reading"}]}`))
		case "/api/v2/repos/state":
			_, _ = w.Write([]byte(`{"items":[{"repo":"o/r","state":"red","main":"green","crons_missed":1,"pulls_open":2,"pulls_red":0},{"repo":"o/s"}],"event_id":7}`))
		case "/api/v2/heads":
			_, _ = w.Write([]byte(`{"items":[{"repo":"o/r","kind":"cron","name":"nightly","branch":"main","state":"red",` +
				`"red_since":{"id":3,"number":2},"last_green":null,"runs":[{"id":3,"number":2,"status":"failure","cause_title":"x"}],` +
				`"failed_steps":[]}],"event_id":7}`))
		}
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client())

	list, err := c.Pulls(PullsOptions{Repos: []string{"o/r", "o/s"}, Author: "me", Numbers: []int64{7, 8}})
	require.NoError(t, err)
	assert.Equal(t, "author=me&number=7&number=8&repo=o%2Fr&repo=o%2Fs", query)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "fix_ci", list.Items[0].Bucket)
	assert.Equal(t, int64(9), list.Items[0].Head.ID)
	assert.Equal(t, PullCounts{FixCI: 1, Total: 1}, list.Counts)

	_, err = c.Pulls(PullsOptions{})
	require.NoError(t, err)
	assert.Empty(t, query, "the user's repos")

	d, err := c.Pull("o", "r x", 7)
	require.NoError(t, err)
	assert.Equal(t, "/api/v2/pulls/o/r%20x/7", path)
	assert.Equal(t, "open", d.Pull.State)
	assert.True(t, d.Commits[0].Attempts[0].Workflows[0].Flaky)

	_, err = c.Pull("grp/sub", "proj", 7)
	require.NoError(t, err)
	assert.Equal(t, "/api/v2/pulls/grp/sub/proj/7", path, "an owner with slashes, as GitLab's groups")

	people, err := c.People(PeopleOptions{Repos: []string{"o/r"}})
	require.NoError(t, err)
	assert.Equal(t, "/api/v2/people", path)
	assert.Equal(t, "repo=o%2Fr", query)
	assert.Equal(t, []PersonView{{Login: "anna", Avatar: "a"}}, people.Items)
	assert.Equal(t, []RepoError{{Repo: "o/r", Code: "history_reading"}}, people.Errors)

	heads, err := c.Heads(HeadsOptions{Repos: []string{"o/r"}})
	require.NoError(t, err)
	assert.Equal(t, "repo=o%2Fr", query)
	require.Len(t, heads.Items, 1)
	assert.Equal(t, "x", heads.Items[0].Runs[0].CauseTitle)
	assert.Equal(t, int64(3), heads.Items[0].RedSince.ID)

	states, err := c.RepoStates(RepoStatesOptions{Repos: []string{"o/r", "o/s"}})
	require.NoError(t, err)
	assert.Equal(t, "repo=o%2Fr&repo=o%2Fs", query)
	open, red := 2, 0
	assert.Equal(t, []RepoState{{Repo: "o/r", State: "red", Main: "green", CronsMissed: 1, PullsOpen: &open, PullsRed: &red}, {Repo: "o/s"}}, states.Items)
}

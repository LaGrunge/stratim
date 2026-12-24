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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettings(t *testing.T) {
	var asked []string
	const told = `"level":"repo","id":7,"name":"o/a","settings":{"timeout_minutes":{"value":5,"from":"org","can_change":true},"trackers":{"can_change":false,"entries":{"ABC":{"value":{"off":true},"from":"repo","can_change":false}}}}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.Path+" "+string(body))
		_, _ = w.Write([]byte(`{` + told + `}`))
	}))
	defer ts.Close()
	client := NewClient(ts.URL, http.DefaultClient)
	want := SettingsView{
		Level: "repo", ID: 7, Name: "o/a",
		Settings: map[string]SettingValue{
			"timeout_minutes": {Value: json.RawMessage("5"), From: "org", CanChange: true},
			SettingTrackers:   {Entries: map[string]SettingValue{"ABC": {Value: json.RawMessage(`{"off":true}`), From: "repo"}}},
		},
	}

	got, err := client.RepoSettings(7)
	require.NoError(t, err)
	assert.Equal(t, &want, got)
	_, err = client.OrgSettings(3)
	require.NoError(t, err)
	change := SettingsChange{Settings: SettingsPatch{SettingReviewBeforeMerge: nil}}
	for id, patch := range map[int64]func(int64, SettingsChange) (*SettingsView, error){7: client.RepoSettingsPatch, 3: client.OrgSettingsPatch} {
		changed, err := patch(id, change)
		require.NoError(t, err)
		assert.Equal(t, &want, changed)
	}
	const body = `{"settings":{"review_before_merge":null}}`
	assert.ElementsMatch(t, []string{
		"GET /api/v2/repos/7/settings ", "GET /api/v2/orgs/3/settings ",
		"PATCH /api/v2/repos/7/settings " + body, "PATCH /api/v2/orgs/3/settings " + body,
	}, asked)
}

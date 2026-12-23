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
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.Path+" "+string(body))
		_, _ = w.Write([]byte(`{"level":"repo","id":7,"name":"o/a","settings":{"review_before_merge":{"value":"not_required","from":"org"},"new":1}}`))
	}))
	defer ts.Close()
	client := NewClient(ts.URL, http.DefaultClient)

	got, err := client.RepoSettings(7)
	require.NoError(t, err)
	assert.Equal(t, map[string]json.RawMessage{"review_before_merge": json.RawMessage(`{"value":"not_required","from":"org"}`), "new": json.RawMessage("1")}, got.Settings.All)
	got.Settings.All = nil
	assert.Equal(t, &SettingsView{
		Level: "repo", ID: 7, Name: "o/a",
		Settings: SettingsValues{ReviewBeforeMerge: SettingValue{Value: ReviewNotRequired, From: "org"}},
	}, got)
	patch := SettingsPatch{SettingReviewBeforeMerge: nil}
	for _, call := range []func() (*SettingsView, error){
		func() (*SettingsView, error) { return client.RepoSettingsPatch(7, patch) },
		func() (*SettingsView, error) { return client.OrgSettings(3) },
		func() (*SettingsView, error) { return client.OrgSettingsPatch(3, patch) },
	} {
		_, err := call()
		require.NoError(t, err)
	}
	const body = `{"review_before_merge":null}`
	assert.Equal(t, []string{
		"GET /api/v2/repos/7/settings ", "PATCH /api/v2/repos/7/settings " + body,
		"GET /api/v2/orgs/3/settings ", "PATCH /api/v2/orgs/3/settings " + body,
	}, asked)
}

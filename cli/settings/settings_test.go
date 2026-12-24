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

package settings

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/mocks"
)

func is(value, from string) *woodpecker.SettingsView {
	return &woodpecker.SettingsView{Settings: woodpecker.SettingsValues{All: map[string]json.RawMessage{
		woodpecker.SettingReviewBeforeMerge: json.RawMessage(`{"value":"` + value + `","from":"` + from + `"}`),
	}}}
}

func TestShowsWhatItDoesNotKnow(t *testing.T) {
	v := new(woodpecker.SettingsView)
	require.NoError(t, json.Unmarshal([]byte(`{"settings":{"review_before_merge":{"value":"not_required","from":"org","from_name":"acme"},
		"limit":{"value":3,"from":"repo","from_name":"acme/a"},"names":{"a":{"x":1}},
		"trackers":{"ABC":{"value":{"url":"https://a.b/{key}"},"from":"org","from_name":"acme"}}}}`), v))
	var w bytes.Buffer
	require.NoError(t, show(&w, v))
	assert.Equal(t, `SETTING              VALUE                        FROM
limit                3                            repo acme/a
names a              {"x":1}                      
review_before_merge  not_required                 org acme
trackers ABC         {"url":"https://a.b/{key}"}  org acme
`, w.String())
}

func TestParsePatch(t *testing.T) {
	patch, err := parsePatch([]string{"a=1", "b:=1", `c:={"k":null}`, "d:=null", "e=x=y", "f=inherit"})
	require.NoError(t, err)
	body, err := json.Marshal(patch)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":"1","b":1,"c":{"k":null},"d":null,"e":"x=y","f":null}`, string(body))
	_, err = parsePatch([]string{"a:=not_required"})
	require.ErrorContains(t, err, "a: not valid JSON")
	_, err = parsePatch([]string{":=1"})
	require.ErrorIs(t, err, errNoSettings)
}

func TestGetAndSet(t *testing.T) {
	const key = woodpecker.SettingReviewBeforeMerge
	repo := target{name: "<repo>", find: func(_ woodpecker.Client, s string) (int64, error) {
		assert.Equal(t, "o/a", s)
		return 7, nil
	}, get: woodpecker.Client.RepoSettings, patch: woodpecker.Client.RepoSettingsPatch}
	client := mocks.NewMockClient(t)
	client.EXPECT().RepoSettings(int64(7)).Return(is("required", "default"), nil).Once()
	var w bytes.Buffer
	require.NoError(t, repo.runGet(&w, client, []string{"o/a"}))
	assert.Equal(t, "SETTING              VALUE     FROM\nreview_before_merge  required  default\n", w.String())

	w.Reset()
	client.EXPECT().RepoSettingsPatch(int64(7), woodpecker.SettingsPatch{key: "not_required"}).Return(is("not_required", "repo"), nil).Once()
	require.NoError(t, repo.runSet(&w, client, []string{"o/a", key + "=not_required"}))
	assert.Contains(t, w.String(), "not_required  repo")

	client.EXPECT().RepoSettingsPatch(int64(7), woodpecker.SettingsPatch{key: nil}).Return(is("required", "org"), nil).Once()
	require.NoError(t, repo.runSet(&w, client, []string{"o/a", key + "=inherit"}))

	for _, args := range [][]string{{}, {""}, {key + "=required"}} {
		require.ErrorIs(t, repo.runGet(&w, client, args), errNoTarget)
		require.ErrorIs(t, repo.runSet(&w, client, args), errNoTarget)
	}
	require.ErrorIs(t, repo.runGet(&w, client, []string{"o/a", "x"}), errNoArgs)
	for _, args := range [][]string{{"o/a"}, {"o/a", key}, {"o/a", key + "="}, {"o/a", "=required"}} {
		require.ErrorIs(t, repo.runSet(&w, client, args), errNoSettings)
	}
	require.ErrorContains(t, repo.runSet(&w, client, []string{"o/a", key + "=required", key + "=inherit"}), "twice")
}

func TestFindOrg(t *testing.T) {
	client := mocks.NewMockClient(t)
	client.EXPECT().OrgLookup("acme").Return(&woodpecker.Org{ID: 3}, nil).Once()
	for arg, want := range map[string]int64{"acme": 3, "12": 12} {
		got, err := findOrg(client, arg)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

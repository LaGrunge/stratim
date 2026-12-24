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
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/mocks"
)

func is(value, from string) *woodpecker.SettingsView {
	return &woodpecker.SettingsView{Settings: map[string]woodpecker.SettingValue{
		woodpecker.SettingReviewBeforeMerge: {Value: json.RawMessage(`"` + value + `"`), From: from},
	}}
}

func TestShow(t *testing.T) {
	v := new(woodpecker.SettingsView)
	require.NoError(t, json.Unmarshal([]byte(`{"settings":{"review_before_merge":{"value":"not_required","from":"org","from_name":"acme"},
		"limit":{"value":3,"from":"repo","from_name":"acme/a"},"config_file":{"value":"","from":"default"},"names":{"entries":{}},
		"trackers":{"entries":{"ABC":{"value":{"url":"https://a.b/{key}"},"from":"org","from_name":"acme"}}}}}`), v))
	var w bytes.Buffer
	require.NoError(t, show(&w, v))
	assert.Equal(t, `SETTING              VALUE                        FROM
config_file          ""                           default
limit                3                            repo acme/a
review_before_merge  not_required                 org acme
trackers ABC         {"url":"https://a.b/{key}"}  org acme
`, w.String())

	w.Reset()
	require.NoError(t, show(&w, &woodpecker.SettingsView{RightsState: "stale"}))
	assert.Contains(t, w.String(), "There may be more")
}

func TestParsePatch(t *testing.T) {
	patch, err := parsePatch([]string{"a=required", "b:=1", `c:={"k":null}`, "d:=null", "e=x=y", "f=inherit", "g=true", "h=false", "i=90", "j=090", `k:="90"`, "l=1.5", "m="})
	require.NoError(t, err)
	body, err := json.Marshal(patch)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":"required","b":1,"c":{"k":null},"d":null,"e":"x=y","f":null,"g":true,"h":false,"i":90,"j":"090","k":"90","l":"1.5","m":""}`, string(body))
	_, err = parsePatch([]string{"a:=not_required"})
	require.ErrorContains(t, err, "a: not valid JSON")
	_, err = parsePatch([]string{":=1"})
	require.ErrorIs(t, err, errNoSettings)
}

func TestGetAndSet(t *testing.T) {
	const key = woodpecker.SettingReviewBeforeMerge
	repo := target{name: "<repo>", what: "repository", find: func(_ woodpecker.Client, s string) (int64, error) {
		assert.Equal(t, "o/a", s)
		return 7, nil
	}, get: woodpecker.Client.RepoSettings, patch: woodpecker.Client.RepoSettingsPatch}
	client := mocks.NewMockClient(t)
	client.EXPECT().RepoSettings(int64(7)).Return(is("required", "default"), nil).Once()
	var w bytes.Buffer
	require.NoError(t, repo.runGet(&w, client, []string{"o/a"}))
	assert.Equal(t, "SETTING              VALUE     FROM\nreview_before_merge  required  default\n", w.String())

	w.Reset()
	client.EXPECT().RepoSettingsPatch(int64(7), woodpecker.SettingsChange{Settings: woodpecker.SettingsPatch{key: nil}}).Return(is("not_required", "org"), nil).Once()
	require.NoError(t, repo.runSet(&w, client, []string{"o/a", key + "=inherit"}))
	assert.Equal(t, "SETTING              VALUE         FROM\nreview_before_merge  not_required  org\n", w.String())

	for _, args := range [][]string{{}, {""}, {key + "=required"}} {
		require.ErrorIs(t, repo.runGet(&w, client, args), errNoTarget)
		require.ErrorIs(t, repo.runSet(&w, client, args), errNoTarget)
	}
	require.ErrorIs(t, repo.runGet(&w, client, []string{"o/a", "x"}), errNoArgs)
	for _, args := range [][]string{{"o/a"}, {"o/a", key}, {"o/a", "=required"}} {
		require.ErrorIs(t, repo.runSet(&w, client, args), errNoSettings)
	}
	require.ErrorContains(t, repo.runSet(&w, client, []string{"o/a", key + "=required", key + "=inherit"}), "twice")

	client.EXPECT().RepoSettingsPatch(int64(7), mock.Anything).Return(nil, &woodpecker.ClientError{StatusCode: 400, Message: key + ": want one of"}).Once()
	err := repo.runSet(&w, client, []string{"o/a", key + "=null"})
	require.ErrorContains(t, err, "want one of")
	require.ErrorContains(t, err, `a list is given as <setting>:='["a"]', and <setting>=inherit has one inherited again`)
	client.EXPECT().RepoSettings(int64(7)).Return(nil, &woodpecker.ClientError{StatusCode: 404}).Once()
	require.EqualError(t, repo.runGet(&w, client, []string{"o/a"}), `there is no repository "o/a", or you may not see it`)
	repo.find = func(woodpecker.Client, string) (int64, error) { return 0, &woodpecker.ClientError{StatusCode: 404} }
	require.EqualError(t, repo.runGet(&w, client, []string{"o/b"}), `there is no repository "o/b", or you may not see it`)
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

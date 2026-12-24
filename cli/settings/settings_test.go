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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/mocks"
)

func is(value, from string) *woodpecker.SettingsView {
	return &woodpecker.SettingsView{Version: "v1", Settings: map[string]woodpecker.SettingValue{
		woodpecker.SettingReviewBeforeMerge: {Value: json.RawMessage(`"` + value + `"`), From: from},
	}}
}

func TestShow(t *testing.T) {
	v := new(woodpecker.SettingsView)
	require.NoError(t, json.Unmarshal([]byte(`{"version":"v1","settings":{"review_before_merge":{"value":"not_required","from":"org","from_name":"acme"},
		"limit":{"value":3,"from":"repo","from_name":"acme/a"},"config_file":{"value":"","from":"default"},"names":{"entries":{}},
		"trackers":{"entries":{"ABC":{"value":{"url":"https://a.b/{key}"},"from":"org","from_name":"acme"}}}}}`), v))
	var w bytes.Buffer
	require.NoError(t, show(&w, v))
	assert.Equal(t, `SETTING              VALUE                        FROM
config_file          ""                           default
limit                3                            repo acme/a
review_before_merge  not_required                 org acme
trackers ABC         {"url":"https://a.b/{key}"}  org acme
version v1
`, w.String())

	w.Reset()
	require.NoError(t, show(&w, &woodpecker.SettingsView{RightsState: "stale"}))
	assert.Contains(t, w.String(), "There may be more")
	w.Reset()
	require.NoError(t, show(&w, &woodpecker.SettingsView{RightsState: "unknown"}))
	assert.Contains(t, w.String(), "The forge has not told your rights")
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
	var no woodpecker.SettingsChange
	repo := target{name: "<repo>", what: "repository", find: func(_ woodpecker.Client, s string) (int64, error) {
		assert.Equal(t, "o/a", s)
		return 7, nil
	}, get: woodpecker.Client.RepoSettings, patch: woodpecker.Client.RepoSettingsPatch}
	client := mocks.NewMockClient(t)
	client.EXPECT().RepoSettings(int64(7)).Return(is("required", "default"), nil).Once()
	var w bytes.Buffer
	require.NoError(t, repo.runGet(&w, client, []string{"o/a"}))
	assert.Equal(t, "SETTING              VALUE     FROM\nreview_before_merge  required  default\nversion v1\n", w.String())

	w.Reset()
	changed := &woodpecker.SettingsChanged{SettingsView: *is("not_required", "repo"), Changed: []woodpecker.SettingChange{
		{Key: key, Was: json.RawMessage(`"required"`), Is: json.RawMessage(`"not_required"`)}, {Key: "trackers", Entry: "ABC", Is: json.RawMessage(`{"off":true}`)},
	}}
	client.EXPECT().RepoSettingsPatch(int64(7), woodpecker.SettingsChange{Settings: woodpecker.SettingsPatch{key: "not_required"}}).Return(changed, nil).Once()
	require.NoError(t, repo.runSet(&w, client, []string{"o/a", key + "=not_required"}, no))
	assert.Equal(t, `SETTING              WAS       IS
review_before_merge  required  not_required
trackers ABC                   {"off":true}
version v1
`, w.String())

	w.Reset()
	tried := woodpecker.SettingsChange{Version: "v1", DryRun: true}
	asks := tried
	asks.Settings = woodpecker.SettingsPatch{key: nil}
	client.EXPECT().RepoSettingsPatch(int64(7), asks).Return(&woodpecker.SettingsChanged{SettingsView: *is("required", "org"), DryRun: true}, nil).Once()
	require.NoError(t, repo.runSet(&w, client, []string{"o/a", key + "=inherit"}, tried))
	assert.Equal(t, "nothing changes: all of it is set so already\nnothing was written\nversion v1\n", w.String())

	w.Reset()
	client.EXPECT().RepoSettingsPatch(int64(7), asks).Return(nil, &woodpecker.ClientError{StatusCode: 409, Settings: is("required", "org")}).Once()
	err := repo.runSet(&w, client, []string{"o/a", key + "=inherit"}, tried)
	require.ErrorIs(t, err, errStale)
	require.ErrorContains(t, err, "run it again with --if-version v1")
	assert.Equal(t, "SETTING              VALUE     FROM\nreview_before_merge  required  org\n", w.String(), "of those it names")

	for _, args := range [][]string{{}, {""}, {key + "=required"}} {
		require.ErrorIs(t, repo.runGet(&w, client, args), errNoTarget)
		require.ErrorIs(t, repo.runSet(&w, client, args, no), errNoTarget)
	}
	require.ErrorIs(t, repo.runGet(&w, client, []string{"o/a", "x"}), errNoArgs)
	for _, args := range [][]string{{"o/a"}, {"o/a", key}, {"o/a", "=required"}} {
		require.ErrorIs(t, repo.runSet(&w, client, args, no), errNoSettings)
	}
	require.ErrorContains(t, repo.runSet(&w, client, []string{"o/a", key + "=required", key + "=inherit"}, no), "twice")

	client.EXPECT().RepoSettingsPatch(int64(7), mock.Anything).Return(nil, &woodpecker.ClientError{StatusCode: 400, Message: key + ": want one of"}).Once()
	err = repo.runSet(&w, client, []string{"o/a", key + "=null"}, no)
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

// What the flags and the arguments of the command send.
func TestSetCommand(t *testing.T) {
	for want, args := range map[string][]string{
		`{"settings":{"a":1}}`:                               {"a=1"},
		`{"settings":{"a":1},"dry_run":true}`:                {"--dry-run", "a=1"},
		`{"settings":{"a":1},"version":"v1"}`:                {"--if-version", "v1", "a=1"},
		`{"settings":{"a":1},"version":"v1","dry_run":true}`: {"--if-version", "v1", "--dry-run", "a=1"},
		`{"settings":{"a":"","b":null},"version":"v2"}`:      {"--if-version", "v2", "a=", "b=inherit"},
	} {
		for path, command := range map[string]*cli.Command{"/api/v2/repos/7/settings": RepoCommand(), "/api/v2/orgs/7/settings": OrgCommand()} {
			var asked, body string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				asked, body = r.Method+" "+r.URL.Path, string(data)
				_, _ = io.WriteString(w, `{"changed":[]}`)
			}))
			var out bytes.Buffer
			root := &cli.Command{Name: "test", Flags: common.GlobalFlags, Commands: []*cli.Command{command}, Writer: &out}
			line := []string{"test", "--server", srv.URL, "--token", "t", "settings", "set"}
			for i, arg := range args {
				if strings.Contains(arg, "=") { // whose settings, before the first of them
					line = append(line, "7")
					line = append(line, args[i:]...)
					break
				}
				line = append(line, arg)
			}
			require.NoError(t, root.Run(t.Context(), line))
			srv.Close()
			assert.Equal(t, "PATCH "+path, asked)
			assert.JSONEq(t, want, body)
		}
	}
}

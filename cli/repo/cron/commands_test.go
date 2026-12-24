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

package cron

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
)

func TestCommands(t *testing.T) {
	const cron = `{"id":3,"name":"nightly","schedule":"0 3 * * *","timezone":"UTC","branch":"","workflow":"","enabled":true}`
	for _, tt := range []struct {
		name string
		args []string
		// want is the request sent, its body as JSON
		method, path, body string
		answer             string
		out                string
		err                string
	}{
		{
			name: "add", args: []string{"add", "--name", "nightly", "--schedule", "0 3 * * *", "--workflow", "test", "--variable", "A=1,2", "--variable", "B=x=y", "7"},
			method: http.MethodPost, path: "/api/v2/repos/7/crons", answer: cron,
			body: `{"name":"nightly","schedule":"0 3 * * *","workflow":"test","variables":{"A":"1,2","B":"x=y"}}`, out: "Branch: the default one\nWorkflow: all\n",
		},
		{
			name: "update sends only what is given", args: []string{"update", "--id", "3", "--schedule", "@daily", "7"},
			method: http.MethodPatch, path: "/api/v2/repos/7/crons/3", body: `{"schedule":"@daily"}`, answer: cron, out: "ID: 3\n",
		},
		{
			name: "update back to the default branch", args: []string{"update", "--id", "3", "--branch", "", "--variable", "A=", "--remove-variable", "B", "--enabled=false", "7"},
			method: http.MethodPatch, path: "/api/v2/repos/7/crons/3", body: `{"branch":"","variables":{"A":"","B":null},"enabled":false}`, answer: cron, out: "ID: 3\n",
		},
		{
			name: "rm", args: []string{"rm", "--id", "3", "7"},
			method: http.MethodDelete, path: "/api/v2/repos/7/crons/3", answer: "", out: "Success",
		},
		{
			name: "ls", args: []string{"ls", "7"},
			method: http.MethodGet, path: "/api/v2/repos/7/crons", answer: `{"items":[` + cron + `]}`, out: "nightly",
		},
		{
			name: "show", args: []string{"show", "--id", "3", "7"},
			method: http.MethodGet, path: "/api/v2/repos/7/crons", answer: `{"items":[` + cron + `]}`, out: "Schedule: 0 3 * * * UTC\n",
		},
		{
			name: "show none", args: []string{"show", "--id", "4", "7"},
			method: http.MethodGet, path: "/api/v2/repos/7/crons", answer: `{"repo":"o/r","items":[` + cron + `]}`, err: "o/r has no cron with the id 4",
		},
		{
			name: "preview", args: []string{"preview", "--id", "3", "--branch", "next", "7"},
			method: http.MethodPost, path: "/api/v2/repos/7/crons/preview", body: `{"id":3,"branch":"next"}`,
			answer: `{"problems":[{"field":"name","message":"taken","blocks":true}],"next":["2026-12-02T03:00:00Z"],"run":{"branch":"next","commit":"abc",` +
				`"workflows":[{"name":"test","state":"left_out","why":{"kind":"event","want":["push"]}}]}}`,
			out: "Problem: name: taken\nNext: 2026-12-02T03:00:00Z\nBranch: next abc\nWorkflow: test: left_out: event, wants push\nNothing would start\n",
			err: "cannot be saved",
		},
		{
			name: "preview of one that cancels its last run", args: []string{"preview", "--id", "3", "7"},
			method: http.MethodPost, path: "/api/v2/repos/7/crons/preview",
			answer: `{"problems":[],"next":["2027-03-27T01:30:00Z"],"skipped":["2027-03-28 02:30"],"repeated":["2027-10-31 02:30"],"cancels_last":true}`,
			out: "Next: 2027-03-27T01:30:00Z\nSkipped, as the clocks change: 2027-03-28 02:30\n" +
				"Twice, as the clocks change: 2027-10-31 02:30\nCancels its last run, if that still goes on\n",
		},
		{
			name: "preview in a repo that is off", args: []string{"preview", "--id", "3", "7"},
			method: http.MethodPost, path: "/api/v2/repos/7/crons/preview", answer: `{"problems":[{"field":"repo","message":"off"}],"next":[]}`,
			out: "Problem: repo: off\n", err: "can be saved, but would not start",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var method, path, body string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if method != "" { // what a cron saved would start
					assert.Equal(t, "/api/v2/repos/7/crons/preview", r.URL.Path)
					_, _ = io.WriteString(w, `{"problems":[{"field":"workflow","message":"main has no workflow test","blocks":false}],"next":[]}`)
					return
				}
				data, _ := io.ReadAll(r.Body)
				method, path, body = r.Method, r.URL.Path, string(data)
				_, _ = io.WriteString(w, tt.answer)
			}))
			defer srv.Close()

			var out, errOut bytes.Buffer
			root := &cli.Command{Name: "test", Flags: common.GlobalFlags, Commands: newCommand().Commands, Writer: &out, ErrWriter: &errOut}
			err := root.Run(t.Context(), append([]string{"test", "--server", srv.URL, "--token", "t"}, tt.args...))
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.err)
			}
			assert.Equal(t, tt.method+" "+tt.path, method+" "+path)
			if tt.body != "" {
				require.True(t, json.Valid([]byte(body)), body)
				assert.JSONEq(t, tt.body, body)
			}
			assert.Contains(t, out.String(), tt.out)
			if tt.method == http.MethodPatch || strings.HasPrefix(tt.name, "add") {
				assert.Contains(t, errOut.String(), "Problem: workflow: main has no workflow test")
			}
		})
	}
}

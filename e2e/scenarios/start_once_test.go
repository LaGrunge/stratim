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

//go:build test

package scenarios

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/cli/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// TestStartOfABrokenConfigOnce starts a pipeline whose config does not parse with the
// command line, and the first answer is lost: one pipeline is made, and the command fails
// with the reason.
func TestStartOfABrokenConfigOnce(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: simpleSuccessYAML}})
	env.AllowOwner(t, true)
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	repo := env.Fixtures.Repo
	storetest.SetSettings(t, env.Store, repo, model.AcceptDeployments.Patch(true))
	first, err := env.OwnerClient(t).PipelineCreate(repo.ID, &woodpecker.PipelineOptions{Branch: "main"})
	require.NoError(t, err)
	setup.WaitForPipeline(t, env.Store, first.ID)
	env.Files.Set([]*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte("steps: [{name: a, image: b, unknown: {from_secret: [}]")}})

	server, err := url.Parse(env.APIURL(t))
	require.NoError(t, err)
	made := int64(1)
	// the second is what create makes: one that ran is run again with the config it had
	for _, args := range [][]string{
		{"create", "--branch", "main", repo.FullName},
		{"start", repo.FullName, "2"},
		{"deploy", repo.FullName, "2", "production"},
	} {
		t.Run(args[0], func(t *testing.T) {
			if args[0] == "deploy" { // only one that passed can be deployed; its config is read anew, as none was stored
				second, err := env.Store.GetPipelineNumber(repo, 2)
				require.NoError(t, err)
				second.Status = model.StatusSuccess
				require.NoError(t, env.Store.UpdatePipeline(second))
			}
			var starts atomic.Int32
			forward := httputil.NewSingleHostReverseProxy(server)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || starts.Add(1) > 1 {
					forward.ServeHTTP(w, r)
					return
				}
				forward.ServeHTTP(httptest.NewRecorder(), r)
				if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
					conn.Close()
				}
			}))
			defer proxy.Close()
			var out bytes.Buffer
			app := &cli.Command{
				Name: "woodpecker-cli", Flags: common.GlobalFlags, Writer: &out, ErrWriter: &out,
				Commands: []*cli.Command{pipeline.Command},
			}
			err := app.Run(t.Context(), append([]string{
				"woodpecker-cli", "--server", proxy.URL, "--token", env.OwnerToken(t), "pipeline",
			}, args...))
			require.ErrorContains(t, err, "could not start: ")
			assert.NotContains(t, err.Error(), "see its page")
			assert.EqualValues(t, 2, starts.Load())
			made++
			count, err := env.Store.GetPipelineCount()
			require.NoError(t, err)
			assert.Equal(t, made, count)
		})
	}
}

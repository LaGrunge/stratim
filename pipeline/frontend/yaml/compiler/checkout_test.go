// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types/base"
)

const (
	serverSHA = "0123456789abcdef0123456789abcdef01234567"
	toolsSHA  = "89abcdef0123456789abcdef0123456789abcdef"
)

func checkoutCompiler(opts ...Option) *Compiler {
	return New(append([]Option{
		WithMetadata(metadata.Metadata{Repo: metadata.Repo{Owner: "o", Name: "engine", CloneURL: "https://example.com/o/engine.git"}}),
		WithWorkspace("/woodpecker", "src/engine"),
		WithDefaultClonePlugin("git-plugin"),
		WithNetrc("user", "pass", "example.com"),
		WithEnviron(map[string]string{
			"CI_CHECKOUT_SERVER_SHA":    serverSHA,
			"CI_CHECKOUT_SERVER_REMOTE": "https://example.com/m/server.git",
			"CI_CHECKOUT_TOOLS_SHA":     toolsSHA,
			"CI_CHECKOUT_TOOLS_REMOTE":  "https://example.com/o/tools.git",
		}),
	}, opts...)...)
}

func checkoutWorkflow() *yaml_types.Workflow {
	depth := 0
	return &yaml_types.Workflow{
		Workspace: yaml_types.Workspace{Base: "/mdb", Path: "server/storage/columnstore/columnstore"},
		Checkout: []yaml_types.Checkout{
			{Repo: "m/server", Path: "server", Submodules: yaml_types.CheckoutSubmodules{Init: true, Skip: []string{"wsrep-lib"}}},
			{Repo: "o/tools", Path: "tools", Depth: &depth},
			{Repo: "o/docs", Name: "docs"},
		},
		Steps: yaml_types.ContainerList{ContainerList: []*yaml_types.Container{
			{Name: "build", Image: "gcc", Commands: base.StringOrSlice{"make"}},
		}},
	}
}

func stepNames(stage *backend_types.Stage) []string {
	var names []string
	for _, s := range stage.Steps {
		names = append(names, s.Name)
	}
	return names
}

func TestCheckoutStage(t *testing.T) {
	conf, err := checkoutCompiler().Compile(checkoutWorkflow())
	require.NoError(t, err)

	// the checkouts with a path, side by side, then the own clone, then the steps
	require.Len(t, conf.Stages, 3)
	assert.Equal(t, []string{"checkout-server", "checkout-tools"}, stepNames(conf.Stages[0]))
	assert.True(t, conf.Stages[0].Steps[1].Checkout)
	assert.Equal(t, []string{"clone"}, stepNames(conf.Stages[1]))
	assert.Equal(t, []string{"build"}, stepNames(conf.Stages[2]))

	server, tools := conf.Stages[0].Steps[0], conf.Stages[0].Steps[1]
	assert.Equal(t, backend_types.StepTypeCommands, server.Type)
	assert.True(t, server.Checkout)
	assert.Equal(t, "git-plugin", server.Image)
	assert.Equal(t, "server", server.Environment["CHECKOUT_PATH"])
	assert.Equal(t, "server/storage/columnstore/columnstore", server.Environment["CHECKOUT_WORKSPACE_PATH"])
	assert.Equal(t, "/mdb/server/storage/columnstore/columnstore", server.Environment["CI_WORKSPACE"])
	assert.Equal(t, "https://example.com/m/server.git", server.Environment["CHECKOUT_REMOTE"])
	assert.Equal(t, serverSHA, server.Environment["CHECKOUT_SHA"])
	assert.Equal(t, "1", server.Environment["CHECKOUT_DEPTH"])
	assert.Equal(t, "true", server.Environment["CHECKOUT_SUBMODULES"])
	assert.Equal(t, "wsrep-lib", server.Environment["CHECKOUT_SUBMODULES_SKIP"])
	// the workflow's own repository lies in the server: the script leaves its place out
	assert.Equal(t, "storage/columnstore/columnstore", server.Environment["CHECKOUT_OWN"])
	// a public repository: the pipeline's credentials stay with its own clone
	assert.NotContains(t, server.Environment, "CI_NETRC_PASSWORD")
	assert.Contains(t, conf.Stages[1].Steps[0].Environment, "CI_NETRC_PASSWORD")

	assert.Equal(t, "tools", tools.Environment["CHECKOUT_PATH"])
	assert.Empty(t, tools.Environment["CHECKOUT_OWN"])
	assert.Equal(t, "0", tools.Environment["CHECKOUT_DEPTH"])
	assert.Equal(t, "false", tools.Environment["CHECKOUT_SUBMODULES"])
	assert.Empty(t, tools.Environment["CHECKOUT_SUBMODULES_SKIP"])
}

func TestCheckoutStageClones(t *testing.T) {
	t.Run("skip_clone keeps the checkouts", func(t *testing.T) {
		w := checkoutWorkflow()
		w.SkipClone = true
		conf, err := checkoutCompiler().Compile(w)
		require.NoError(t, err)
		require.Len(t, conf.Stages, 2)
		assert.Equal(t, []string{"checkout-server", "checkout-tools"}, stepNames(conf.Stages[0]))
		assert.Equal(t, []string{"build"}, stepNames(conf.Stages[1]))
	})
	t.Run("a clone of its own comes after them", func(t *testing.T) {
		w := checkoutWorkflow()
		w.Clone = yaml_types.ContainerList{ContainerList: []*yaml_types.Container{
			{Name: "git", Image: "woodpeckerci/plugin-git", Settings: map[string]any{"depth": 10}},
		}}
		conf, err := checkoutCompiler().Compile(w)
		require.NoError(t, err)
		require.Len(t, conf.Stages, 3)
		assert.Equal(t, []string{"checkout-server", "checkout-tools"}, stepNames(conf.Stages[0]))
		assert.Equal(t, []string{"git"}, stepNames(conf.Stages[1]))
	})
	t.Run("none here", func(t *testing.T) {
		conf, err := checkoutCompiler(WithLocal(true)).Compile(checkoutWorkflow())
		require.NoError(t, err)
		for _, stage := range conf.Stages {
			for _, s := range stage.Steps {
				assert.False(t, strings.HasPrefix(s.Name, checkoutStepPrefix), s.Name)
			}
		}
	})
	t.Run("none not resolved, as with no server", func(t *testing.T) {
		w := checkoutWorkflow()
		w.Checkout = append(w.Checkout[:0], yaml_types.Checkout{Repo: "o/other", Path: "other"})
		conf, err := checkoutCompiler().Compile(w)
		require.NoError(t, err)
		assert.Equal(t, []string{"clone"}, stepNames(conf.Stages[0]))
	})
	t.Run("a variable of a run does not name another revision", func(t *testing.T) {
		conf, err := checkoutCompiler(WithNonPluginEnviron(map[string]string{"CI_CHECKOUT_SERVER_SHA": "other"})).Compile(checkoutWorkflow())
		require.NoError(t, err)
		assert.Equal(t, serverSHA, conf.Stages[2].Steps[0].Environment["CI_CHECKOUT_SERVER_SHA"])
	})
	t.Run("none without a path", func(t *testing.T) {
		w := checkoutWorkflow()
		w.Checkout = w.Checkout[2:]
		conf, err := checkoutCompiler().Compile(w)
		require.NoError(t, err)
		require.Len(t, conf.Stages, 2)
		assert.Equal(t, []string{"clone"}, stepNames(conf.Stages[0]))
	})
}

func TestCheckoutStageFails(t *testing.T) {
	t.Run("no clone image", func(t *testing.T) {
		_, err := checkoutCompiler(WithDefaultClonePlugin("")).Compile(checkoutWorkflow())
		assert.EqualError(t, err, "checkout m/server: no clone image to clone it with")
	})
	t.Run("inside the own workspace", func(t *testing.T) {
		w := checkoutWorkflow()
		w.Workspace = yaml_types.Workspace{Path: "src"}
		w.Checkout[1].Path = "src/tools"
		_, err := checkoutCompiler().Compile(w)
		assert.EqualError(t, err, "checkout o/tools: path src/tools is the workflow's own workspace or inside it (/woodpecker/src)")
	})
}

// TestCheckoutScript runs the clone script on two local repositories: the
// commit it is given, not the branch's newer one, and the submodules but
// those left out.
func TestCheckoutScript(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git := func(cwd string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	repo := func(name, file string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(p, 0o755))
		git(p, "init", "-q", "-b", "main")
		require.NoError(t, os.WriteFile(filepath.Join(p, file), []byte(name), 0o644))
		git(p, "add", ".")
		git(p, "commit", "-q", "-m", name)
		return p
	}
	lib, skipped := repo("lib", "lib.c"), repo("skipped", "big.c")
	server := repo("server", "README")
	git(dir, "config", "--global", "protocol.file.allow", "always")
	git(server, "submodule", "add", "-q", lib, "libs/lib")
	git(server, "submodule", "add", "-q", skipped, "storage/skipped")
	git(server, "submodule", "add", "-q", skipped, "storage/engine")
	git(server, "commit", "-q", "-m", "submodules")
	sha := git(server, "rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(server, "LATER"), nil, 0o644))
	git(server, "add", ".")
	git(server, "commit", "-q", "-m", "later")

	type run struct {
		env  []string
		into string
		out  string
		err  error
	}
	runScript := func(t *testing.T, name string, env ...string) run {
		t.Helper()
		base := filepath.Join(dir, name)
		cmd := exec.Command("sh", "-e", "-c", checkoutScript)
		cmd.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_NOSYSTEM=1",
			"CHECKOUT_PATH=server", "CHECKOUT_REMOTE=file://"+server, "CHECKOUT_SHA="+sha)
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		return run{env: env, into: filepath.Join(base, "server"), out: string(out), err: err}
	}
	ws := func(name, own string) []string {
		return []string{"CI_WORKSPACE=" + filepath.Join(dir, name, own), "CHECKOUT_WORKSPACE_PATH=" + own}
	}

	t.Run("the commit, submodules but those left out", func(t *testing.T) {
		r := runScript(t, "a", append(ws("a", "server/storage/engine"),
			"CHECKOUT_DEPTH=1", "CHECKOUT_SUBMODULES=true", "CHECKOUT_OWN=storage/engine",
			"CHECKOUT_SUBMODULES_SKIP=storage/skipped nope")...)
		require.NoError(t, r.err, r.out)
		assert.Equal(t, sha, git(r.into, "rev-parse", "HEAD"))
		assert.Equal(t, "1", git(r.into, "rev-list", "--count", "HEAD"))
		assert.NoFileExists(t, filepath.Join(r.into, "LATER"))
		assert.FileExists(t, filepath.Join(r.into, "libs/lib/lib.c"))
		assert.NoFileExists(t, filepath.Join(r.into, "storage/skipped/big.c"))
		assert.NoFileExists(t, filepath.Join(r.into, "storage/engine/big.c"))
		assert.Contains(t, r.out, "submodule storage/engine left out")
		assert.Contains(t, r.out, "warning: nope is no submodule of the repository")
	})
	t.Run("all the history, no submodules", func(t *testing.T) {
		r := runScript(t, "b", append(ws("b", "src/own"), "CHECKOUT_DEPTH=0", "CHECKOUT_SUBMODULES=false")...)
		require.NoError(t, r.err, r.out)
		assert.Equal(t, "2", git(r.into, "rev-list", "--count", "HEAD"))
		assert.NoFileExists(t, filepath.Join(r.into, "libs/lib/lib.c"))
	})
	t.Run("own deeper than a submodule", func(t *testing.T) {
		r := runScript(t, "c", append(ws("c", "server/storage/engine/sub"),
			"CHECKOUT_DEPTH=1", "CHECKOUT_SUBMODULES=true", "CHECKOUT_OWN=storage/engine/sub")...)
		require.NoError(t, r.err, r.out)
		assert.Contains(t, r.out, "submodule storage/engine left out")
		assert.FileExists(t, filepath.Join(r.into, "libs/lib/lib.c"))
	})
	t.Run("own above submodules", func(t *testing.T) {
		r := runScript(t, "d", append(ws("d", "server/storage"),
			"CHECKOUT_DEPTH=1", "CHECKOUT_SUBMODULES=true", "CHECKOUT_OWN=storage")...)
		require.Error(t, r.err)
		assert.Contains(t, r.out, "submodule storage/engine left out")
		assert.Contains(t, r.out, "submodule storage/skipped left out")
		// storage holds no file of the server but its empty submodule places
		assert.Contains(t, r.out, "checkout: storage, where the workflow's own repository goes, holds files of this one")
	})
	t.Run("own on files of the checkout", func(t *testing.T) {
		r := runScript(t, "e", append(ws("e", "server/libs"),
			"CHECKOUT_DEPTH=1", "CHECKOUT_SUBMODULES=false", "CHECKOUT_OWN=libs")...)
		require.Error(t, r.err)
		assert.Contains(t, r.out, "checkout: libs, where the workflow's own repository goes, holds files of this one")
	})
	t.Run("a backend with no workspace base", func(t *testing.T) {
		r := runScript(t, "f", "CI_WORKSPACE="+filepath.Join(dir, "elsewhere"), "CHECKOUT_WORKSPACE_PATH=src/own", "CHECKOUT_DEPTH=1")
		require.Error(t, r.err)
		assert.Contains(t, r.out, "this backend runs the workflow out of a workspace base")
		assert.NoDirExists(t, filepath.Join(dir, "server", "server"))
	})
}

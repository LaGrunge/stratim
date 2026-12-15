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
	assert.Equal(t, []string{"clone"}, stepNames(conf.Stages[1]))
	assert.Equal(t, []string{"build"}, stepNames(conf.Stages[2]))

	server, tools := conf.Stages[0].Steps[0], conf.Stages[0].Steps[1]
	assert.Equal(t, backend_types.StepTypeCommands, server.Type)
	assert.Equal(t, "git-plugin", server.Image)
	assert.Equal(t, "/mdb/server", server.Environment["CHECKOUT_DIR"])
	assert.Equal(t, "https://example.com/m/server.git", server.Environment["CHECKOUT_REMOTE"])
	assert.Equal(t, serverSHA, server.Environment["CHECKOUT_SHA"])
	assert.Equal(t, "1", server.Environment["CHECKOUT_DEPTH"])
	assert.Equal(t, "true", server.Environment["CHECKOUT_SUBMODULES"])
	// the workflow's own repository lies in the server: its submodule is left out
	assert.Equal(t, "wsrep-lib storage/columnstore/columnstore", server.Environment["CHECKOUT_SUBMODULES_SKIP"])
	// a public repository: the pipeline's credentials stay with its own clone
	assert.NotContains(t, server.Environment, "CI_NETRC_PASSWORD")
	assert.Contains(t, conf.Stages[1].Steps[0].Environment, "CI_NETRC_PASSWORD")

	assert.Equal(t, "/mdb/tools", tools.Environment["CHECKOUT_DIR"])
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
	t.Run("a revision not resolved", func(t *testing.T) {
		w := checkoutWorkflow()
		w.Checkout = append(w.Checkout, yaml_types.Checkout{Repo: "o/other", Path: "other"})
		_, err := checkoutCompiler().Compile(w)
		assert.EqualError(t, err, "checkout o/other: its revision is not resolved")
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

	into := filepath.Join(dir, "ws", "server")
	cmd := exec.Command("sh", "-e", "-c", checkoutScript)
	cmd.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_NOSYSTEM=1",
		"CHECKOUT_DIR="+into, "CHECKOUT_REMOTE=file://"+server, "CHECKOUT_SHA="+sha,
		"CHECKOUT_DEPTH=1", "CHECKOUT_SUBMODULES=true",
		"CHECKOUT_SUBMODULES_SKIP=storage/skipped storage/engine")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	assert.Equal(t, sha, git(into, "rev-parse", "HEAD"))
	assert.NoFileExists(t, filepath.Join(into, "LATER"))
	assert.FileExists(t, filepath.Join(into, "libs/lib/lib.c"))
	assert.NoFileExists(t, filepath.Join(into, "storage/skipped/big.c"))
	assert.DirExists(t, filepath.Join(into, "storage/engine"))
	assert.NoFileExists(t, filepath.Join(into, "storage/engine/big.c"))
	assert.Contains(t, string(out), "submodule storage/engine left out")
}

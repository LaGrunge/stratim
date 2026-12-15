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

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// runMainEnv makes the test binary perfreport itself: the scripts run it
// as PERFREPORT.
const runMainEnv = "PERFREPORT_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// scriptRepo is a repository with the perf scripts of this tree and an
// origin: commits anchor, weekly and main on main, and off on a branch.
type scriptRepo struct {
	src, origin                 string
	anchor, weekly, head, other string
}

func newScriptRepo(t *testing.T) *scriptRepo {
	t.Helper()
	for _, tool := range []string{"git", "bash", "tac"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	root := t.TempDir()
	r := &scriptRepo{src: filepath.Join(root, "src")}
	origin := filepath.Join(root, "origin.git")
	r.origin = origin
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		out, err := cmd.CombinedOutput()
		require.NoErrorf(t, err, "git %v: %s", args, out)
		return strings.TrimSpace(string(out))
	}
	commit := func(msg string) string {
		git(r.src, "commit", "--quiet", "--allow-empty", "-m", msg)
		return git(r.src, "rev-parse", "HEAD")
	}
	git(root, "init", "--quiet", "--bare", "--initial-branch=main", origin)
	require.NoError(t, os.MkdirAll(filepath.Join(r.src, "scripts"), 0o755))
	git(r.src, "init", "--quiet", "--initial-branch=main")
	for _, name := range []string{"perf-bases.sh", "perf-git.sh", "perf-anchor-check.sh"} {
		data, err := os.ReadFile(filepath.Join("../../scripts", name))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(r.src, "scripts", name), data, 0o755))
	}
	git(r.src, "add", ".")
	r.anchor = commit("anchor")
	r.weekly = commit("weekly")
	r.head = commit("main")
	git(r.src, "checkout", "--quiet", "-b", "off")
	r.other = commit("off main")
	git(r.src, "checkout", "--quiet", "main")
	git(r.src, "remote", "add", "origin", "file://"+origin)
	git(r.src, "push", "--quiet", "origin", "main", "off")
	return r
}

// setAnchor writes the anchor file, as a pull request moves it.
func (r *scriptRepo) setAnchor(t *testing.T, commit string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(r.src, "scripts", "perf-anchor"), []byte("# the anchor\n"+commit+"\n"), 0o644))
}

// run runs a script of the repository with the environment env, perfreport
// being this test binary; its output and error.
func (r *scriptRepo) run(t *testing.T, env map[string]string, script string, args ...string) (string, error) {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command("bash", append([]string{filepath.Join(r.src, "scripts", script)}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", runMainEnv+"=1", "PERFREPORT="+self,
		"STRATIM_API_URL=", "PERF_NIGHT=")
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// head is the commit checked out in dir.
func head(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

// TestPerfBasesScript runs scripts/perf-bases.sh on a repository with an
// origin: the list it leaves and the trees it checks out, of a pull
// request, of a night with a weekly base, of one without, and a night
// without the API, which fails.
func TestPerfBasesScript(t *testing.T) {
	r := newScriptRepo(t)
	r.setAnchor(t, r.anchor)
	read := func(dir string) string {
		data, err := os.ReadFile(filepath.Join(dir, "bases"))
		require.NoError(t, err)
		return string(data)
	}

	names := func(dir string) string {
		data, err := os.ReadFile(filepath.Join(dir, "names"))
		require.NoError(t, err)
		return string(data)
	}

	dir := filepath.Join(t.TempDir(), "pr")
	out, err := r.run(t, nil, "perf-bases.sh", dir)
	require.NoError(t, err, out)
	assert.Equal(t, "main "+r.head+"\n", read(dir))
	assert.Equal(t, "main\n", names(dir))
	assert.Equal(t, r.head, head(t, filepath.Join(dir, "main")))

	// a directory with something in it is refused, not checked out over
	out, err = r.run(t, nil, "perf-bases.sh", dir)
	require.Error(t, err)
	assert.Contains(t, out, "is not empty")

	now := time.Now()
	// the nights the fake API tells; its handler runs on the server's
	// goroutines, so they are set under a lock
	var mu sync.Mutex
	var nights []woodpecker.PipelineView
	setNights := func(n []woodpecker.PipelineView) {
		mu.Lock()
		defer mu.Unlock()
		nights = n
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		page := woodpecker.PipelinePage{Items: nights}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()
	env := map[string]string{
		"PERF_NIGHT": "1", "PERF_CRON": "perf-bench/nightly", "STRATIM_API_URL": srv.URL, "STRATIM_API_TOKEN": "tok", "CI_REPO_ID": "42",
	}

	setNights([]woodpecker.PipelineView{{
		Number: 7, Trigger: "cron", Status: "success", Branch: "main", Cron: "perf-bench/nightly", Commit: r.weekly,
		CreatedAt: now.Add(-7 * 24 * time.Hour),
	}})
	dir = filepath.Join(t.TempDir(), "night")
	out, err = r.run(t, env, "perf-bases.sh", dir)
	require.NoError(t, err, out)
	assert.Equal(t, "cron perf-bench/nightly\nweekly "+r.weekly+"\nanchor "+r.anchor+"\n", read(dir))
	assert.Equal(t, "weekly\nanchor\n", names(dir))
	assert.Equal(t, r.weekly, head(t, filepath.Join(dir, "weekly")))
	assert.Equal(t, r.anchor, head(t, filepath.Join(dir, "anchor")))

	setNights(nil)
	dir = filepath.Join(t.TempDir(), "anchor-only")
	out, err = r.run(t, env, "perf-bases.sh", dir)
	require.NoError(t, err, out)
	assert.Contains(t, out, "warning: no weekly base: no green night of perf-bench/nightly on main a week old or older")
	assert.Equal(t, "cron perf-bench/nightly\nnone weekly no green night of perf-bench/nightly on main a week old or older\nanchor "+r.anchor+"\n", read(dir))
	assert.Equal(t, "anchor\n", names(dir))
	assert.NoDirExists(t, filepath.Join(dir, "weekly"))

	env["STRATIM_API_URL"] = ""
	out, err = r.run(t, env, "perf-bases.sh", filepath.Join(t.TempDir(), "no-api"))
	require.Error(t, err, "a night without the API")
	assert.Contains(t, out, "STRATIM_API_URL")
}

// TestPerfAnchorCheckScript: an anchor of main passes, one off main or not
// whole fails.
func TestPerfAnchorCheckScript(t *testing.T) {
	r := newScriptRepo(t)
	r.setAnchor(t, r.anchor)
	out, err := r.run(t, nil, "perf-anchor-check.sh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "is a commit of main")

	r.setAnchor(t, r.other)
	out, err = r.run(t, nil, "perf-anchor-check.sh")
	require.Error(t, err)
	assert.Contains(t, out, "error: the anchor "+r.other+" is not a commit of main")

	r.setAnchor(t, r.anchor[:12])
	out, err = r.run(t, nil, "perf-anchor-check.sh")
	require.Error(t, err)
	assert.Contains(t, out, "is not a whole commit")

	require.NoError(t, os.WriteFile(filepath.Join(r.src, "scripts", "perf-anchor"), []byte("# only a comment\n\n"), 0o644))
	out, err = r.run(t, nil, "perf-anchor-check.sh")
	require.Error(t, err)
	assert.Contains(t, out, `error: scripts/perf-anchor: "" is not a whole commit`)
}

// TestPerfScriptsShallow: in a shallow clone, as CI's, the bases and the
// anchor are fetched, and no history the clone had is cut.
func TestPerfScriptsShallow(t *testing.T) {
	r := newScriptRepo(t)
	r.setAnchor(t, r.anchor)
	clone := filepath.Join(t.TempDir(), "clone")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		require.NoErrorf(t, err, "git %v: %s", args, out)
		return strings.TrimSpace(string(out))
	}
	git("clone", "--quiet", "--depth=1", "--branch=off", "file://"+r.origin, clone)
	require.NoError(t, os.MkdirAll(filepath.Join(clone, "scripts"), 0o755))
	for _, name := range []string{"perf-bases.sh", "perf-git.sh", "perf-anchor-check.sh", "perf-anchor"} {
		data, err := os.ReadFile(filepath.Join(r.src, "scripts", name))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(clone, "scripts", name), data, 0o755))
	}
	before := git("-C", clone, "rev-list", "--count", "HEAD")
	shallow := &scriptRepo{src: clone}

	dir := filepath.Join(t.TempDir(), "bases")
	out, err := shallow.run(t, nil, "perf-bases.sh", dir)
	require.NoError(t, err, out)
	assert.Equal(t, r.head, head(t, filepath.Join(dir, "main")))
	assert.Equal(t, before, git("-C", clone, "rev-list", "--count", "HEAD"), "the clone's history is whole")
	assert.Equal(t, "true", git("-C", clone, "rev-parse", "--is-shallow-repository"))

	out, err = shallow.run(t, nil, "perf-anchor-check.sh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "is a commit of main")
}

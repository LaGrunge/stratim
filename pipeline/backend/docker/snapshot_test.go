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

package docker

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// archiveDaemon is a docker daemon of one container: it has the paths, and what
// it answers when one is copied.
type archiveDaemon struct {
	modes    map[string]fs.FileMode
	archives map[string][]byte
	asked    []string
}

func (d *archiveDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Api-Version", "1.51")
	path := r.URL.Query().Get("path")
	mode, there := d.modes[path]
	if !there {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	stat, _ := json.Marshal(struct { //nolint:errchkjson
		Name string      `json:"name"`
		Mode fs.FileMode `json:"mode"`
	}{path[strings.LastIndex(path, "/")+1:], mode})
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(stat))
	if r.Method == http.MethodGet {
		d.asked = append(d.asked, path)
		w.Header().Set("Content-Type", "application/x-tar")
		_, _ = w.Write(d.archives[path])
	}
}

type tarEntry struct {
	name, content, link string
	kind                byte
}

func tarOf(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		if e.kind == 0 {
			e.kind = tar.TypeReg
		}
		require.NoError(t, w.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.kind, Linkname: e.link, Mode: 0o644, Size: int64(len(e.content))}))
		_, err := w.Write([]byte(e.content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return b.Bytes()
}

func snapshotOf(t *testing.T, cl client.APIClient, step *backend_types.Step) map[string]*snapshot.Result {
	t.Helper()
	engine := &docker{client: cl}
	s, err := engine.Snapshot(t.Context(), step, "task", snapshot.Request{
		Outputs: step.Outputs, Disk: snapshot.NewDisk(t.TempDir(), 1<<30),
		Limits: snapshot.Limits{StepBytes: 1 << 24, FileBytes: 1 << 24, Files: 5000, PathBytes: 1000, PathsBytes: 1 << 20, Time: time.Minute},
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	results, err := s.Read(t.Context())
	require.NoError(t, err)
	got := make(map[string]*snapshot.Result)
	for _, r := range results {
		got[r.Output.Name] = r
	}
	return got
}

func (d *archiveDaemon) take(t *testing.T, outputs ...*backend_types.Output) map[string]*snapshot.Result {
	t.Helper()
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
	require.NoError(t, err)
	return snapshotOf(t, cl, &backend_types.Step{UUID: "step", WorkspaceBase: "/woodpecker", Outputs: outputs})
}

func pathsOf(r *snapshot.Result) []string {
	var paths []string
	for _, f := range r.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

func contentOf(t *testing.T, f *snapshot.File) string {
	t.Helper()
	content, err := io.ReadAll(f.Open())
	require.NoError(t, err)
	return string(content)
}

func TestSnapshot(t *testing.T) {
	dir := fs.ModeDir | 0o755
	daemon := &archiveDaemon{
		modes: map[string]fs.FileMode{
			"/woodpecker/src": dir, "/woodpecker/src/build": dir, "/woodpecker/src/link": fs.ModeSymlink | 0o777,
			"/woodpecker/src/cut": dir, "/woodpecker/src/short": dir, "/woodpecker/src/build/one": 0o644,
			"/woodpecker/pkg": dir,
		},
	}
	daemon.archives = map[string][]byte{
		"/woodpecker/src/build": tarOf(t,
			tarEntry{name: "build/", kind: tar.TypeDir}, tarEntry{name: "build/a.deb", content: "aaa"},
			tarEntry{name: "build/z.txt", content: "z"}, tarEntry{name: "build/again.deb", link: "build/a.deb", kind: tar.TypeLink},
			tarEntry{name: "build/one", link: "build/z.txt", kind: tar.TypeLink}, tarEntry{name: "build/soft", link: "/etc", kind: tar.TypeSymlink},
		),
		"/woodpecker/src/build/one": tarOf(t, tarEntry{name: "one", content: "z"}),
		"/woodpecker/src/cut":       tarOf(t, tarEntry{name: "cut/", kind: tar.TypeDir}, tarEntry{name: "cut/a", content: "1"})[:512+512+512],
		"/woodpecker/src/short":     tarOf(t, tarEntry{name: "short/a", content: "123"})[:512+100],
		"/woodpecker/pkg":           tarOf(t, tarEntry{name: "pkg/p", content: "p"}),
	}
	got := daemon.take(t,
		&backend_types.Output{Name: "debs", Dir: "src", Paths: []string{"build/*.deb", "build/one"}},
		&backend_types.Output{Name: "all", Dir: "src", Paths: []string{"build"}},
		&backend_types.Output{Name: "link", Dir: "src", Paths: []string{"link/x/*"}},
		&backend_types.Output{Name: "cut", Dir: "src", Paths: []string{"cut"}},
		&backend_types.Output{Name: "short", Dir: "src", Paths: []string{"short"}},
		&backend_types.Output{Name: "none", Dir: "src", Paths: []string{"none/*"}},
		&backend_types.Output{Name: "base", Dir: "src", FromBase: true, Paths: []string{"pkg/*"}},
	)
	assert.Equal(t, []string{"build/a.deb", "build/again.deb", "build/one"}, pathsOf(got["debs"]))
	assert.Equal(t, "aaa", contentOf(t, got["debs"].Files[1]))
	assert.Equal(t, "z", contentOf(t, got["debs"].Files[2]))
	assert.Len(t, got["all"].Files, 4)
	assert.Equal(t, 1, got["all"].Links)
	assert.Equal(t, 1, got["link"].Links)
	assert.Equal(t, "link", got["link"].FirstLink)
	assert.Contains(t, got["cut"].Failed, "changed while it was read")
	assert.Contains(t, got["short"].Failed, "changed while it was read")
	assert.Empty(t, got["none"].Failed)
	assert.Empty(t, got["none"].Files)
	assert.Equal(t, []string{"pkg/p"}, pathsOf(got["base"]))
}

// TestSnapshotStaysInWorkspace: only paths of the workspace are asked for and
// taken, whatever the config and the archive have.
func TestSnapshotStaysInWorkspace(t *testing.T) {
	dir := fs.ModeDir | 0o755
	daemon := &archiveDaemon{
		modes: map[string]fs.FileMode{
			"/woodpecker/src": dir, "/woodpecker/src/a": dir, "/woodpecker/src/b": dir, "/woodpecker/soft": fs.ModeSymlink,
			"/etc": dir, "/etc/passwd": 0o644, "/": dir,
		},
		archives: map[string][]byte{
			"/woodpecker/src/a": tarOf(t, tarEntry{name: "a/../../../etc/passwd", content: "x"}),
			"/woodpecker/src/b": tarOf(t, tarEntry{name: "b/x", link: "../../etc/passwd", kind: tar.TypeLink}),
		},
	}
	outputs := []*backend_types.Output{
		{Name: "up", Dir: "src", Paths: []string{"../../etc/*"}},
		{Name: "up after", Dir: "src", Paths: []string{"a/../../../etc/*"}},
		{Name: "absolute", Dir: "src", Paths: []string{"/etc/passwd"}},
		{Name: "dir", Dir: "..", Paths: []string{"etc/passwd"}},
		{Name: "absolute dir", Dir: "/etc", Paths: []string{"passwd"}},
		{Name: "base", Dir: "src", FromBase: true, Paths: []string{"../etc/passwd"}},
		{Name: "soft dir", Dir: "soft", Paths: []string{"x"}},
		{Name: "archive", Dir: "src", Paths: []string{"a"}},
		{Name: "hard link", Dir: "src", Paths: []string{"b"}},
	}
	got := daemon.take(t, outputs...)
	for _, o := range outputs {
		assert.NotEmpty(t, got[o.Name].Failed, o.Name)
		assert.Empty(t, got[o.Name].Files, o.Name)
	}
	assert.ElementsMatch(t, []string{"/woodpecker/src/a", "/woodpecker/src/b"}, daemon.asked)
}

// TestSnapshotOfDocker takes files of a container of a real daemon, where
// STRATIM_TEST_DOCKER names an image that has a shell.
func TestSnapshotOfDocker(t *testing.T) {
	image := os.Getenv("STRATIM_TEST_DOCKER")
	if image == "" {
		t.Skip("STRATIM_TEST_DOCKER is not set")
	}
	step := &backend_types.Step{UUID: "outputs-test-" + strings.ToLower(t.Name()), WorkspaceBase: "/woodpecker", Outputs: []*backend_types.Output{
		{Name: "debs", Dir: "src/x", Paths: []string{"build/**/*.deb", "!build/not/*"}},
		{Name: "linked", Dir: "src/x", Paths: []string{"build/not/*"}},
		{Name: "many", Dir: "src/x", Paths: []string{"many"}},
		{Name: "soft", Dir: "src/x", Paths: []string{"soft/*"}},
		{Name: "odd", Dir: "src/x", Paths: []string{"odd"}},
		{Name: "base", Dir: "src/x", FromBase: true, Paths: []string{"pkg/*.rpm"}},
		{Name: "up", Dir: "src/x", Paths: []string{"../../../etc/passwd"}},
	}}
	script := `mkdir -p src/x/build/sub src/x/build/not src/x/many src/x/odd pkg; cd src/x
echo a >build/a.deb; echo b >build/sub/b.deb; ln build/a.deb build/not/c.deb; echo r >/woodpecker/pkg/p.rpm; ln -s /etc soft
i=0; while [ $i -lt 2000 ]; do echo $i >many/$i; i=$((i+1)); done
echo 1 >"odd/a b"; echo 2 >odd/ünï; mkfifo odd/pipe; ln -s /etc/passwd odd/soft; chmod 0 odd/ünï`
	name := toContainerName(step)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) //nolint:noctx
	out, err := exec.CommandContext(t.Context(), "docker", "run", "--name", name, "-v", "/woodpecker", "-w", "/woodpecker", image, "sh", "-ec", script).CombinedOutput()
	require.NoError(t, err, string(out))
	cl, err := client.New(client.FromEnv)
	require.NoError(t, err)

	began := time.Now()
	got := snapshotOf(t, cl, step)
	t.Logf("taken in %s", time.Since(began))
	assert.Equal(t, []string{"build/a.deb", "build/sub/b.deb"}, pathsOf(got["debs"]))
	assert.Equal(t, []string{"build/not/c.deb"}, pathsOf(got["linked"]))
	assert.Equal(t, "a\n", contentOf(t, got["linked"].Files[0]))
	assert.Len(t, got["many"].Files, 2000)
	assert.Equal(t, 1, got["soft"].Links)
	assert.Empty(t, got["soft"].Files)
	assert.Equal(t, []string{"odd/a b", "odd/ünï"}, pathsOf(got["odd"]))
	assert.Equal(t, 1, got["odd"].Links)
	assert.Equal(t, 1, got["odd"].Others)
	assert.Equal(t, []string{"pkg/p.rpm"}, pathsOf(got["base"]))
	assert.NotEmpty(t, got["up"].Failed)
}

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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
)

// placing is the part of the daemon files are put in a workspace with.
type placing struct {
	busy    int               // how many archives it refuses first
	lost    string            // a file the step does not find
	other   string            // a file the step finds another of
	leadOut string            // where in the container itself an archive ends, if at all
	mounts  int               // how many volumes the image has
	changes []map[string]any  // what changed in the container itself
	created []map[string]any  // the containers asked for
	at      []string          // where the archives were unpacked
	got     map[string]string // what was in them, with their modes
	stats   map[string]container.PathStat
	asked   []string // what the step was asked for
}

func (d *stepDaemon) create(r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	body["name"] = r.URL.Query().Get("name")
	d.mu.Lock()
	defer d.mu.Unlock()
	d.created = append(d.created, body)
}

func (d *stepDaemon) unpack(w http.ResponseWriter, r *http.Request) {
	d.record("unpack")
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy > 0 {
		d.busy--
		http.Error(w, `{"message":"try later"}`, http.StatusInternalServerError)
		return
	}
	parts := strings.Split(r.URL.Path, "/")
	d.at = append(d.at, parts[len(parts)-2]+":"+r.URL.Query().Get("path"))
	d.got, d.stats = make(map[string]string), make(map[string]container.PathStat)
	archive := tar.NewReader(r.Body)
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			http.Error(w, `{"message":"a bad archive"}`, http.StatusInternalServerError)
			return
		}
		content, _ := io.ReadAll(archive)
		d.got[h.Name] = h.FileInfo().Mode().String() + " " + string(content)
		d.stats["/woodpecker/"+h.Name] = container.PathStat{Name: h.Name, Size: h.Size, Mtime: h.ModTime}
	}
	d.changes = append(d.changes, map[string]any{"Path": "/woodpecker", "Kind": container.ChangeAdd})
	if d.leadOut != "" {
		d.changes = append(d.changes, map[string]any{"Path": d.leadOut, "Kind": container.ChangeAdd})
	}
	w.WriteHeader(http.StatusOK)
}

// tell tells of the container files are put in with.
func (d *stepDaemon) tell(w http.ResponseWriter, path string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.HasSuffix(path, "/changes") {
		_ = json.NewEncoder(w).Encode(d.changes) //nolint:errchkjson
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"Mounts": make([]map[string]any, 1+d.mounts)}) //nolint:errchkjson
}

// stat tells of a file as the step finds it.
func (d *stepDaemon) stat(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	name := r.URL.Query().Get("path")
	d.asked = append(d.asked, name)
	stat, there := d.stats[name]
	if !there || name == d.lost || !strings.HasSuffix(r.URL.Path, "/wp_1/archive") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if name == d.other {
		stat.Mtime = stat.Mtime.Add(-time.Hour)
	}
	text, _ := json.Marshal(stat) //nolint:errchkjson
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(text))
}

func inputStep() *backend_types.Step {
	return &backend_types.Step{
		UUID: "1", Name: "plugin", Image: "plugins/publish", WorkspaceBase: "/woodpecker", WorkingDir: "/woodpecker/src",
		Volumes:    []string{"cache:/cache", "wp_default:/woodpecker", "/etc/ssl:/etc/ssl:ro"},
		Privileged: true,
	}
}

func inputFiles() []delivery.File {
	open := func() io.Reader { return strings.NewReader("hello") }
	return []delivery.File{{Path: "src/pkg/a.deb", Mode: 0o644, Size: 5, Open: open}, {Path: "src/run", Mode: 0o755, Size: 5, Open: open}}
}

// The files of a step, also of a plugin, are in its workspace before it starts, put
// there with a container that has nothing else.
func TestStartStepWith(t *testing.T) {
	d, e := newStepDaemon(t)
	d.busy = 1
	require.NoError(t, e.StartStepWith(t.Context(), inputStep(), "task", inputFiles()))

	assert.Equal(t, map[string]string{"src/pkg/a.deb": "-rw-r--r-- hello", "src/run": "-rwxr-xr-x hello"}, d.got)
	assert.Equal(t, []string{"wp_1_files:/woodpecker"}, d.at)
	assert.Equal(t, []string{"create", "create", "unpack", "unpack", "DELETE wp_1_files", "attach", "start"}, d.Calls())
	assert.ElementsMatch(t, []string{"/woodpecker/src/pkg/a.deb", "/woodpecker/src/run"}, d.asked)
	require.Len(t, d.created, 2)
	assert.Equal(t, "wp_1_files", d.created[1]["name"])
	assert.Equal(t, "plugins/publish", d.created[1]["Image"])
	host, _ := d.created[1]["HostConfig"].(map[string]any)
	assert.Equal(t, []any{"wp_default:/woodpecker"}, host["Binds"])
	assert.NotEqual(t, true, host["Privileged"])
}

// A file that went where the step does not find it, by a link or as a volume is in
// the way, is told of, and the step does not start.
func TestStartStepWithALostFile(t *testing.T) {
	const file = "/woodpecker/src/pkg/a.deb"
	for name, set := range map[string]func(*stepDaemon){
		"none there":    func(d *stepDaemon) { d.lost = file },
		"another there": func(d *stepDaemon) { d.other = file },
	} {
		t.Run(name, func(t *testing.T) {
			d, e := newStepDaemon(t)
			set(d)
			err := e.StartStepWith(t.Context(), inputStep(), "task", inputFiles())
			require.ErrorAs(t, err, new(*delivery.PlaceError))
			assert.ErrorContains(t, err, "src/pkg/a.deb is not there for the step")
			assert.NotContains(t, d.Calls(), "start")
			assert.Contains(t, d.Calls(), "DELETE wp_1_files")
		})
	}
}

// One file of a directory tells for all, but one that has a volume of its own.
func TestStartStepWithAsksOnce(t *testing.T) {
	d, e := newStepDaemon(t)
	files := inputFiles()
	for _, name := range []string{"src/pkg/b.deb", "src/pkg/c.deb"} {
		f := files[0]
		f.Path = name
		files = append(files, f)
	}
	step := inputStep()
	step.Volumes = append(step.Volumes, "/srv/c.deb:/woodpecker/src/pkg/c.deb")
	require.NoError(t, e.StartStepWith(t.Context(), step, "task", files))
	assert.ElementsMatch(t, []string{"/woodpecker/src/pkg/a.deb", "/woodpecker/src/pkg/c.deb", "/woodpecker/src/run"}, d.asked)
}

// Of many directories it is asked once whether all files got in the workspace, unless
// a volume may have them.
func TestStartStepWithManyDirectories(t *testing.T) {
	files := inputFiles()
	for i := range 2 * seesMost {
		f := files[0]
		f.Path = fmt.Sprintf("src/many/%d/f", i)
		files = append(files, f)
	}
	for name, c := range map[string]struct {
		set   func(*stepDaemon, *backend_types.Step)
		asked int
		want  string
	}{
		"in the workspace": {set: func(d *stepDaemon, _ *backend_types.Step) {
			d.changes = []map[string]any{{"Path": "/etc/mtab", "Kind": container.ChangeAdd}}
		}},
		"led out":                {set: func(d *stepDaemon, _ *backend_types.Step) { d.leadOut = "/etc/f" }, want: "a link out of the workspace, to /etc/f"},
		"the image has a volume": {set: func(d *stepDaemon, _ *backend_types.Step) { d.mounts = 1 }, asked: 2*seesMost + 2},
		"a volume over it":       {set: func(_ *stepDaemon, s *backend_types.Step) { s.Volumes = append(s.Volumes, "x:/woodpecker/src/many") }, asked: 2*seesMost + 2},
	} {
		t.Run(name, func(t *testing.T) {
			d, e := newStepDaemon(t)
			step := inputStep()
			c.set(d, step)
			err := e.StartStepWith(t.Context(), step, "task", files)
			assert.Len(t, d.asked, c.asked)
			if c.want == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, c.want)
			assert.NotContains(t, d.Calls(), "start")
		})
	}
}

func TestStartStepWithGivesUp(t *testing.T) {
	d, e := newStepDaemon(t)
	d.busy = placeTries
	err := e.StartStepWith(t.Context(), inputStep(), "task", inputFiles())
	require.ErrorAs(t, err, new(*delivery.PlaceError))
	assert.ErrorContains(t, err, "try later")
	assert.NotContains(t, d.Calls(), "start")
	assert.Contains(t, d.Calls(), "DELETE wp_1_files")

	step := inputStep()
	step.Tmpfs = []string{"/tmp", "/woodpecker/src/pkg:size=1m"}
	assert.ErrorContains(t, e.StartStepWith(t.Context(), step, "task", inputFiles()), "src/pkg/a.deb would not be there for the step")
	step = inputStep()
	step.Volumes = nil
	assert.ErrorContains(t, e.StartStepWith(t.Context(), step, "task", inputFiles()), "no volume for its workspace")
}

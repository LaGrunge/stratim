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
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
)

// placing is the part of the daemon files are put in a workspace with.
type placing struct {
	busy    int              // how many archives it refuses first
	refuses string           // what it tells of links, if anything
	lost    string           // a file the step does not find
	short   string           // one it finds with less in it
	away    bool             // it does not tell of files
	user    string           // of the container of the step
	created []map[string]any // the containers asked for
	at      []string         // where the archives were unpacked
	staged  map[string]string
	dirs    []string          // made, with their owners
	got     map[string]string // the files in their places, with their owners and modes
	stats   map[string]container.PathStat
	asked   []string          // what the containers were asked for
	given   []string          // the files and directories asked for whole
	links   map[string]string // directories that are links, and where to
	beside  map[string]int64  // other files there, and their sizes
	hard    string            // a file that an archive has as a link to another name
	cut     bool              // archives of directories end in the middle
	full    bool              // there is no room for contents
	file    string            // a file where a directory was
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
	if d.got == nil {
		d.staged, d.got = make(map[string]string), make(map[string]string)
		if d.stats == nil {
			d.stats = make(map[string]container.PathStat)
		}
	}
	const base = "woodpecker/"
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
		if h.Typeflag == tar.TypeDir {
			if !strings.HasSuffix(h.Name, stagedAt) {
				d.dirs = append(d.dirs, fmt.Sprint(h.Uid, " ", strings.TrimPrefix(h.Name, base)))
			}
			continue
		}
		if h.Typeflag != tar.TypeLink && d.full && len(content) > 0 {
			d.refuse(w, "write /"+h.Name+": no space left on device")
			return
		}
		if h.Typeflag != tar.TypeLink {
			d.staged[h.Name] = fmt.Sprintf("%d %s %s", h.Uid, h.FileInfo().Mode(), content)
			continue
		}
		if d.refuses != "" {
			d.refuse(w, d.refuses)
			return
		}
		name := strings.TrimPrefix(h.Name, base)
		d.got[name] = d.staged[h.Linkname]
		_, text, _ := strings.Cut(strings.TrimLeft(d.got[name], "0123456789 "), " ")
		d.stats["/"+h.Name] = container.PathStat{Name: h.Name, Size: int64(len(text)), Mtime: h.ModTime}
	}
	w.WriteHeader(http.StatusOK)
}

func (d *stepDaemon) refuse(w http.ResponseWriter, why string) {
	text, _ := json.Marshal(map[string]string{"message": why}) //nolint:errchkjson
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write(text)
}

// blocked answers for a path that has a file on the way.
func (d *stepDaemon) blocked(w http.ResponseWriter, r *http.Request) bool {
	name := r.URL.Query().Get("path")
	if d.file == "" || !strings.HasPrefix(name, d.file+"/") {
		return false
	}
	d.refuse(w, "lstat "+name+": not a directory")
	return true
}

// tell tells of the container of the step.
func (d *stepDaemon) tell(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"Config": {"User": %q}}`, d.user)
}

// giveAll gives a directory of the workspace, in the order of the names.
func (d *stepDaemon) giveAll(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dir := strings.TrimSuffix(strings.TrimPrefix(r.URL.Query().Get("path"), "/woodpecker/"), ".")
	d.given = append(d.given, dir)
	if d.blocked(w, r) {
		return
	}
	if len(d.got) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	headers := make(map[string]*tar.Header)
	contents := make(map[string]string)
	for name, is := range d.got {
		headers[name], contents[name] = headerOf(is)
		if name == d.hard {
			headers[name], contents[name] = &tar.Header{Typeflag: tar.TypeLink, Linkname: "./other"}, ""
		}
	}
	for name, size := range d.beside {
		headers[name] = &tar.Header{Size: size}
	}
	for link := range d.links {
		for name := range headers {
			if strings.HasPrefix(name, link+"/") && link+"/" != dir {
				delete(headers, name)
			}
		}
		headers[link] = &tar.Header{Typeflag: tar.TypeSymlink, Linkname: d.links[link]}
	}
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString([]byte("{}")))
	archive := tar.NewWriter(w)
	names := slices.Sorted(maps.Keys(headers))
	for i, name := range names {
		in, inside := strings.CutPrefix(name, dir)
		if !inside || in == "" {
			continue
		}
		if d.cut && i > len(names)/2 {
			return
		}
		headers[name].Name = "./" + in
		_ = archive.WriteHeader(headers[name])
		if size, is := d.beside[name]; is {
			_, _ = io.Copy(archive, io.LimitReader(zeros{}, size))
		}
		_, _ = io.WriteString(archive, contents[name])
	}
	_ = archive.Close()
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

// headerOf is that of a file with an owner, a mode and a content as in got.
func headerOf(is string) (*tar.Header, string) {
	owner, rest, _ := strings.Cut(is, " ")
	mode, content, _ := strings.Cut(rest, " ")
	h := &tar.Header{Size: int64(len(content))}
	h.Uid, _ = strconv.Atoi(owner)
	for i, bit := range mode[1:] {
		if bit != '-' {
			h.Mode |= 1 << (8 - i)
		}
	}
	return h, content
}

// give gives a file of the workspace, or the users of the image.
func (d *stepDaemon) give(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.blocked(w, r) {
		return
	}
	h, content := &tar.Header{Mode: 0o644}, "root:x:0:0:root:/root:/bin/sh\napp:x:123:50::/:/bin/false\n"
	if name := r.URL.Query().Get("path"); name != "/etc/passwd" {
		d.given = append(d.given, strings.TrimPrefix(name, "/woodpecker/"))
		is, there := d.got[strings.TrimPrefix(name, "/woodpecker/")]
		if !there {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		h, content = headerOf(is)
	}
	h.Name, h.Size = "file", int64(len(content))
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString([]byte("{}")))
	archive := tar.NewWriter(w)
	_ = archive.WriteHeader(h)
	_, _ = io.WriteString(archive, content)
	_ = archive.Close()
}

// stat tells of a file as a container finds it.
func (d *stepDaemon) stat(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	parts := strings.Split(r.URL.Path, "/")
	of, name := parts[len(parts)-2], r.URL.Query().Get("path")
	d.asked = append(d.asked, of+":"+name)
	if d.away {
		http.Error(w, `{"message":"no answer"}`, http.StatusInternalServerError)
		return
	}
	if d.blocked(w, r) {
		return
	}
	stat, there := d.stats[name]
	if to := d.links[strings.TrimPrefix(name, "/woodpecker/")]; to != "" {
		stat, there = container.PathStat{Name: name, LinkTarget: to}, true
	}
	if name == d.short {
		stat.Size--
	}
	if !there || name == d.lost && of == "wp_1" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	text, _ := json.Marshal(stat) //nolint:errchkjson
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(text))
}

var someInput = []*backend_types.Input{{Step: "build", Output: "packages", Workflow: "pkg"}}

func inputStep() *backend_types.Step {
	return &backend_types.Step{
		UUID: "1", Name: "plugin", Inputs: someInput, Image: "plugins/publish", WorkspaceBase: "/woodpecker", WorkingDir: "/woodpecker/src",
		Volumes:    []string{"cache:/cache", "wp_default:/woodpecker", "/etc/ssl:/etc/ssl:ro"},
		Privileged: true,
	}
}

func inputFile(name, content string, mode fs.FileMode) delivery.File {
	sum := sha256.Sum256([]byte(content))
	return delivery.File{
		Path: name, From: "build/packages", Mode: mode, Size: int64(len(content)), Sum: string(sum[:]),
		Open: func() io.Reader { return strings.NewReader(content) },
	}
}

func inputFiles() []delivery.File {
	return []delivery.File{inputFile("src/pkg/a.deb", "hello", 0o644), inputFile("src/run", "hello", 0o755)}
}

// The files of a step, also of a plugin, are in its workspace before it starts, put
// there with a container that has nothing else.
func TestStartStepWith(t *testing.T) {
	d, e := newStepDaemon(t)
	d.busy = 1
	require.NoError(t, e.StartStepWith(t.Context(), inputStep(), "task", inputFiles(), func() { d.record("placed") }))

	assert.Equal(t, map[string]string{"src/pkg/a.deb": "0 -rw-r--r-- hello", "src/run": "0 -rwxr-xr-x hello"}, d.got)
	assert.Equal(t, []string{"wp_1_files:/", "wp_1:/", "wp_1_files:/"}, d.at, "in their places as the step sees them")
	assert.Equal(t, []string{"create", "create", "unpack", "unpack", "unpack", "unpack", "DELETE wp_1_files", "placed", "attach", "start"}, d.Calls())
	assert.ElementsMatch(t, []string{"wp_1:/woodpecker/src/pkg/a.deb", "wp_1:/woodpecker/src/run"}, d.asked, "the step finds them")
	require.Len(t, d.created, 2)
	assert.Equal(t, "wp_1_files", d.created[1]["name"])
	assert.Equal(t, "plugins/publish", d.created[1]["Image"])
	host, _ := d.created[1]["HostConfig"].(map[string]any)
	assert.Equal(t, []any{"wp_default:/woodpecker"}, host["Binds"])
	assert.NotEqual(t, true, host["Privileged"])
}

// A file that is there as it was put there is left alone, as steps may use it.
func TestPlaceTwice(t *testing.T) {
	d, e := newStepDaemon(t)
	place := func(step *backend_types.Step, files ...delivery.File) int {
		before := len(d.at)
		require.NoError(t, e.place(t.Context(), step, files))
		return len(d.at) - before
	}
	assert.Equal(t, 3, place(inputStep(), inputFiles()...))
	assert.Equal(t, 0, place(inputStep(), inputFiles()...))

	another := inputStep()
	another.Volumes = []string{"wp_other:/woodpecker"}
	assert.Equal(t, 3, place(another, inputFiles()...), "of another workflow")

	for _, changed := range []string{"0 -rwxr-xr-x jello", "0 -rw-r--r-- hello", "7 -rwxr-xr-x hello"} {
		d.got["src/run"] = changed // and left its time
		assert.Equal(t, 3, place(inputStep(), inputFiles()...), "a step changed it")
		assert.Equal(t, "0 -rwxr-xr-x hello", d.got["src/run"])
		assert.Equal(t, 0, place(inputStep(), inputFiles()...))
	}

	assert.Equal(t, 3, place(inputStep(), inputFile("src/run", "other", 0o644)))
	assert.Equal(t, 3, place(inputStep(), inputFile("src/run", "other", 0o755)))
	assert.Equal(t, 0, place(inputStep(), inputFile("src/run", "other", 0o644)), "who may run it still may")
	assert.Equal(t, "0 -rwxr-xr-x other", d.got["src/run"])

	e.workspaces.forget("wp_default")
	assert.Len(t, e.workspaces.by, 1)
}

// manyFiles are of 4 directories, 10 of each.
func manyFiles() (files []delivery.File) {
	for i := range 40 {
		files = append(files, inputFile(fmt.Sprintf("src/%d/f%d", i%4, i), fmt.Sprint("content ", i), 0o644))
	}
	return files
}

// Whether files are there still is asked for by the directory.
func TestPlaceManyTwice(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(*stepDaemon)
		placed int      // again
		given  []string // asked for
		each   int      // files asked for alone
	}{
		"as they were": {func(*stepDaemon) {}, 0, []string{"src/"}, 0},
		"one is gone":  {func(d *stepDaemon) { delete(d.got, "src/2/f6") }, 1, []string{"src/"}, 1},
		"some changed": {func(d *stepDaemon) {
			d.got["src/1/f1"], d.got["src/1/f5"], d.got["src/1/f9"] = "0 -rw-r--r-- kontent 1", "0 -rwxr-xr-x content 5", "7 -rw-r--r-- content 9"
		}, 3, []string{"src/"}, 0},
		"a link to another name":  {func(d *stepDaemon) { d.hard = "src/1/f1" }, 0, []string{"src/"}, 1},
		"behind a link":           {func(d *stepDaemon) { d.links = map[string]string{"src/3": "/woodpecker/real"} }, 0, []string{"src/", "src/3/"}, 0},
		"beside something big":    {func(d *stepDaemon) { d.beside = map[string]int64{"src/.git": besideBytes} }, 0, []string{"src/", "src/0/", "src/1/", "src/2/", "src/3/"}, 0},
		"beside something bigger": {func(d *stepDaemon) { d.beside = map[string]int64{"src/.git": 1 << 40} }, 0, []string{"src/", "src/0/", "src/1/", "src/2/", "src/3/"}, 0},
		"all are gone":            {func(d *stepDaemon) { clear(d.got) }, 40, []string{"src/"}, 0},
		"broken off, of each too": {func(d *stepDaemon) { d.cut = true }, 0, nil, -1},
	} {
		t.Run(name, func(t *testing.T) {
			d, e := newStepDaemon(t)
			require.NoError(t, e.place(t.Context(), inputStep(), manyFiles()))
			want := maps.Clone(d.got)
			created := len(d.created)
			assert.Empty(t, d.given)
			c.set(d)
			clear(d.staged)
			require.NoError(t, e.place(t.Context(), inputStep(), manyFiles()))
			assert.Equal(t, want, d.got)
			contents := 0
			for _, content := range d.staged {
				if strings.Contains(content, "content") {
					contents++
				}
			}
			assert.Equal(t, c.placed, contents)
			if c.placed == 0 {
				assert.Len(t, d.created, created, "no container is needed")
			}
			if c.each < 0 {
				return
			}
			assert.Equal(t, c.given, d.given[:len(c.given)])
			assert.Len(t, d.given, len(c.given)+c.each)
		})
	}
}

// A step made a file of the directory the files were in: the next one is told so, however
// they are asked for, and whoever it runs as.
func TestPlaceWhereAFileIsNow(t *testing.T) {
	const at = "/woodpecker/src/pkg"
	for name, count := range map[string]int{"each": 1, "the directory": worthDirectory} {
		for _, user := range []string{"", "1000"} {
			for of, set := range map[string]func(*stepDaemon, *backend_types.Step){
				"src/pkg is a file": func(*stepDaemon, *backend_types.Step) {},
				"src/pkg is a link to a file": func(d *stepDaemon, _ *backend_types.Step) {
					d.links = map[string]string{"src/pkg": "/woodpecker/src/some"}
					d.stats["/woodpecker/src/some"] = container.PathStat{Mode: 0o644}
				},
				"src/pkg is a file, and": func(_ *stepDaemon, s *backend_types.Step) { s.Tmpfs = []string{"/woodpecker/mem"} },
			} {
				t.Run(name+user+of, func(t *testing.T) {
					d, e := newStepDaemon(t)
					d.user = user
					var files []delivery.File
					for i := range count {
						files = append(files, inputFile(fmt.Sprint("src/pkg/deep/", i), "x", 0o644))
					}
					step := inputStep()
					require.NoError(t, e.place(t.Context(), step, files))
					set(d, step)
					d.file, d.refuses = at, "mkdir "+at+": not a directory"
					d.stats[at] = container.PathStat{Mode: 0o644}
					assert.ErrorContains(t, e.place(t.Context(), step, files), "src/pkg/deep/0 of build/packages: "+of)
				})
			}
		}
	}
}

// Contents that did not all fit are taken away, for the steps after this one.
func TestPlaceOnAFullDisk(t *testing.T) {
	d, e := newStepDaemon(t)
	d.full = true
	err := e.place(t.Context(), inputStep(), inputFiles())
	assert.ErrorContains(t, err, "src/pkg/a.deb of build/packages: ")
	assert.ErrorContains(t, err, "no space left on device; look at the disk")
	assert.Equal(t, map[string]string{"woodpecker/" + stagedAt: "0 -rw------- "}, d.staged)
}

// What only its owner may read is of the user of the step.
func TestPlaceForAUser(t *testing.T) {
	for user, want := range map[string]string{
		"": "0 -rw-------", "root": "0 -rw-------", "1000:100": "1000 -rw-------", "app": "123 -rw-------", "none": "0 -rw-r--r--",
	} {
		owner, _, _ := strings.Cut(want, " ")
		t.Run(user, func(t *testing.T) {
			d, e := newStepDaemon(t)
			d.user = user
			require.NoError(t, e.place(t.Context(), inputStep(), []delivery.File{inputFile("new/dir/key", "k", 0o600), inputFile("all", "k", 0o644)}))
			assert.Equal(t, map[string]string{"new/dir/key": want + " k", "all": owner + " -rw-r--r-- k"}, d.got)
			if owner == "0" {
				assert.Empty(t, d.dirs, "the daemon makes them for root")
			} else {
				assert.Equal(t, []string{owner + " new", owner + " new/dir"}, d.dirs)
			}
		})
	}
	t.Run("two", func(t *testing.T) {
		d, e := newStepDaemon(t)
		for _, c := range [][2]string{{"1000", "1000 -rwx------ k"}, {"0", "1000 -rwx------ k"}, {"1001", "1001 -rwxr-xr-x k"}, {"1000", "1001 -rwxr-xr-x k"}} {
			d.user = c[0]
			require.NoError(t, e.place(t.Context(), inputStep(), []delivery.File{inputFile("key", "k", 0o700)}))
			assert.Equal(t, c[1], d.got["key"])
		}
	})
}

// A file that would be where the step does not find it is told of, and the step does
// not start.
func TestStartStepWithALostFile(t *testing.T) {
	const at = "/woodpecker/src/pkg/a.deb"
	for name, c := range map[string]struct {
		set  func(*stepDaemon, *backend_types.Step)
		want string
	}{
		"a link leads out": {func(d *stepDaemon, _ *backend_types.Step) {
			d.refuses, d.lost = "linkat woodpecker/.stratim-inputs/1 etc/run: invalid cross-device link", at
		}, "src/run of build/packages: it is not there for the step, as a directory on the way is a link out of the workspace, or a volume; give the input another `path`"},
		"a directory": {func(d *stepDaemon, _ *backend_types.Step) {
			d.refuses = fmt.Sprintf("cannot overwrite directory %q with non-directory %q", at, "/")
		}, "src/pkg/a.deb of build/packages: a directory is there; give the input another `path`"},
		"it is not seen":  {func(d *stepDaemon, _ *backend_types.Step) { d.lost = at }, "src/pkg/a.deb of build/packages: it is not there for the step"},
		"it is not whole": {func(d *stepDaemon, _ *backend_types.Step) { d.short = at }, "src/pkg/a.deb of build/packages: another step is changing it; have the two run one after the other, or give the input a `path` of its own"},
		"it is not known": {func(d *stepDaemon, _ *backend_types.Step) { d.away = true }, "the Docker daemon does not tell of src/"},
		"a file on the way": {func(d *stepDaemon, _ *backend_types.Step) {
			d.refuses, d.stats = "mkdir /woodpecker/src/pkg: not a directory", map[string]container.PathStat{"/woodpecker/src/pkg": {Mode: 0o644}}
		}, "src/pkg/a.deb of build/packages: src/pkg is a file, and has to be a directory; give the input another `path`"},
		"a tmpfs": {func(_ *stepDaemon, s *backend_types.Step) {
			s.Tmpfs = []string{"/tmp", "/woodpecker/src/pkg:size=1m"}
		}, "src/pkg/a.deb of build/packages: it would not be there for the step, which has a tmpfs at /woodpecker/src/pkg; give the input another `path`"},
		"a tmpfs behind a link": {func(d *stepDaemon, s *backend_types.Step) {
			d.links = map[string]string{"src/pkg": "/woodpecker/src/mem/in"}
			s.Tmpfs = []string{"/woodpecker/src/mem"}
		}, "src/pkg/a.deb of build/packages: it would not be there for the step, which has a tmpfs at /woodpecker/src/mem;"},
		"a tmpfs at a link": {func(d *stepDaemon, s *backend_types.Step) {
			d.links = map[string]string{"mem": "/woodpecker/src/pkg"}
			s.Tmpfs = []string{"/woodpecker/mem"}
		}, "src/pkg/a.deb of build/packages: it would not be there for the step, which has a tmpfs at /woodpecker/mem;"},
		"a tmpfs over all": {func(_ *stepDaemon, s *backend_types.Step) { s.Tmpfs = []string{"/woodpecker"} }, "which has a tmpfs at /woodpecker;"},
		"read only": {func(d *stepDaemon, _ *backend_types.Step) {
			d.refuses = "link /woodpecker/.stratim-inputs/1 /woodpecker/src/run: read-only file system"
		}, "read-only file system; give the input another `path`"},
		"a mount on the way": {func(d *stepDaemon, _ *backend_types.Step) {
			d.refuses = "mkdir /woodpecker/src/run: device or resource busy"
		}, "src/run of build/packages: the Docker daemon"},
		"no volume": {func(_ *stepDaemon, s *backend_types.Step) { s.Volumes = nil }, "no volume for its workspace"},
		"busy":      {func(d *stepDaemon, _ *backend_types.Step) { d.busy = placeTries }, "src/pkg/a.deb of build/packages: the Docker daemon could not put it there: "},
	} {
		t.Run(name, func(t *testing.T) {
			d, e := newStepDaemon(t)
			step := inputStep()
			c.set(d, step)
			err := e.StartStepWith(t.Context(), step, "task", inputFiles(), func() { d.record("placed") })
			require.ErrorAs(t, err, new(*delivery.PlaceError))
			assert.ErrorContains(t, err, c.want)
			assert.NotContains(t, d.Calls(), "start")
			assert.NotContains(t, d.Calls(), "placed")
			if len(d.created) > 1 {
				assert.Contains(t, d.Calls(), "DELETE wp_1_files")
			}
			if strings.Contains(d.refuses, crossDevice) || strings.Contains(d.refuses, overDirectory) {
				assert.Len(t, d.at, 3, "no other try, and nothing is left staged")
			}
		})
	}
}

// Of many directories only some are looked at.
func TestStartStepWithManyDirectories(t *testing.T) {
	d, e := newStepDaemon(t)
	var files []delivery.File
	for i := range 40 {
		files = append(files, inputFile(fmt.Sprint(i, "/a"), "a", 0o644), inputFile(fmt.Sprint(i, "/b"), "b", 0o644))
	}
	require.NoError(t, e.place(t.Context(), inputStep(), files))
	assert.Len(t, d.asked, sample)
	assert.Len(t, d.got, 80)
}

// A content that cannot be read to its end is no file.
func TestPlaceABrokenFile(t *testing.T) {
	_, e := newStepDaemon(t)
	for want, content := range map[string]func() io.Reader{
		"a bad disk":             func() io.Reader { return iotest.ErrReader(errors.New("a bad disk")) },
		"missed writing 2 bytes": func() io.Reader { return strings.NewReader("hel") },
	} {
		file := inputFile("src/a", "hello", 0o644)
		file.Open = content
		assert.ErrorContains(t, e.place(t.Context(), inputStep(), []delivery.File{file}), want)
		assert.Empty(t, e.workspaces.of("wp_default").placed)
	}
}

// realDocker is the daemon of the docker command, where STRATIM_TEST_DOCKER names an
// image that has a shell. It gives a workspace too.
func realDocker(t *testing.T) (e *docker, image, volume string, run func(args ...string) string) {
	t.Helper()
	image = os.Getenv("STRATIM_TEST_DOCKER")
	if image == "" {
		t.Skip("STRATIM_TEST_DOCKER is not set")
	}
	run = func(args ...string) string {
		out, err := exec.CommandContext(context.WithoutCancel(t.Context()), "docker", args...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	cl, err := client.New(client.FromEnv)
	require.NoError(t, err)
	e = &docker{client: cl}
	e.info.OSType = "linux"
	volume = "stratim-test-" + strings.ToLower(strings.NewReplacer("/", "-", "_", "-").Replace(t.Name())) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	run("volume", "create", volume)
	t.Cleanup(func() { run("volume", "rm", volume) })
	return e, image, volume, run
}

func realStep(t *testing.T, e *docker, image, volume, name, script string) *backend_types.Step {
	step := &backend_types.Step{
		UUID: volume + "-" + name, Name: name, Inputs: someInput, Image: image, WorkspaceBase: "/w", WorkingDir: "/w", NetworkMode: "none",
		Volumes: []string{volume + ":/w"}, Entrypoint: []string{"sh", "-c", script},
	}
	t.Cleanup(func() { assert.NoError(t, e.DestroyStep(context.WithoutCancel(t.Context()), step, "")) })
	return step
}

// Steps with the same files start beside each other, and one that runs never finds
// half of a file, also if it is replaced.
func TestPlaceBesideStepsOfDocker(t *testing.T) {
	e, image, volume, run := realDocker(t)
	big := inputFile("pkg/big", string(bytes.Repeat([]byte("0123456789abcdef"), 60<<16)), 0o644)
	look := fmt.Sprintf(`while [ ! -e stop ]; do s=$(cat pkg/big 2>/dev/null | wc -c); case $s in 0|%d) ;; *) echo half: $s;; esac; done`, big.Size)
	first := realStep(t, e, image, volume, "first", look)
	require.NoError(t, e.StartStepWith(t.Context(), first, "", []delivery.File{big}, func() {}))
	var steps sync.WaitGroup
	for i := range 6 {
		step := realStep(t, e, image, volume, fmt.Sprint("other", i), "test $(wc -c <pkg/big) = "+fmt.Sprint(big.Size))
		file := big
		if i%2 == 1 {
			file.Sum = fmt.Sprint("another ", i) // it is to be replaced
		}
		steps.Go(func() {
			time.Sleep(time.Duration(i/2) * 150 * time.Millisecond)
			assert.NoError(t, e.StartStepWith(t.Context(), step, "", []delivery.File{file}, func() {}))
			assert.Equal(t, "0", run("wait", toContainerName(step)))
		})
	}
	steps.Wait()
	run("exec", toContainerName(first), "touch", "stop")
	assert.Equal(t, "0", run("wait", toContainerName(first)))
	assert.Empty(t, run("logs", toContainerName(first)))
}

// Whenever it is canceled, no container is left that keeps the volume; nor is that of
// an agent that was killed, once its step is removed.
func TestPlaceCanceledOfDocker(t *testing.T) {
	e, image, volume, run := realDocker(t)
	left := func() string { return run("ps", "-aq", "--filter", "volume="+volume) }
	for i := range 40 {
		step := &backend_types.Step{UUID: fmt.Sprint(volume, "-", i), Inputs: someInput, Image: image, WorkspaceBase: "/w", Volumes: []string{volume + ":/w"}, NetworkMode: "none"}
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(2*i)*time.Millisecond)
		_ = e.StartStepWith(ctx, step, "", inputFiles(), func() {})
		cancel()
		require.NoError(t, e.DestroyStep(t.Context(), step, ""))
	}
	time.Sleep(time.Second)
	assert.Empty(t, left())

	step := realStep(t, e, image, volume, "killed", "true")
	run("create", "--name", helperName(step), "-v", volume+":/w", image)
	require.NotEmpty(t, left())
	require.NoError(t, e.DestroyStep(t.Context(), step, ""))
	assert.Empty(t, left())
}

// A disk that was too full for the files of one step has its room for the next.
func TestPlaceOnAFullDiskOfDocker(t *testing.T) {
	e, image, volume, run := realDocker(t)
	small := volume + "-small"
	run("volume", "create", "--opt", "type=tmpfs", "--opt", "device=tmpfs", "--opt", "o=size=20m", small)
	t.Cleanup(func() { run("volume", "rm", small) })
	holds := realStep(t, e, image, small, "holds", "sleep 600") // it is there only while used
	require.NoError(t, e.StartStep(t.Context(), holds, ""))
	step := realStep(t, e, image, small, "big", "true")
	big := inputFile("big", string(make([]byte, 30<<20)), 0o644)
	assert.ErrorContains(t, e.StartStepWith(t.Context(), step, "", []delivery.File{big}, func() {}), "no space left on device")
	next := realStep(t, e, image, small, "next", "wc -c <half")
	require.NoError(t, e.StartStepWith(t.Context(), next, "", []delivery.File{inputFile("half", string(make([]byte, 15<<20)), 0o644)}, func() {}))
	run("wait", toContainerName(next))
	assert.Equal(t, fmt.Sprint(15<<20), run("logs", toContainerName(next)))
}

// The step, whoever runs it, reads its files; what would be lost is told of.
func TestPlaceOfDocker(t *testing.T) {
	e, image, volume, run := realDocker(t)
	build := exec.CommandContext(t.Context(), "docker", "build", "-q", "-t", volume, "-")
	build.Stdin = strings.NewReader("FROM " + image + "\nRUN echo app:x:1234:1234::/:/bin/sh >>/etc/passwd && mkdir /data\nVOLUME /data\nUSER app\n")
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() { run("rmi", volume) })

	files := func(dir string, more fs.FileMode) []delivery.File {
		return []delivery.File{inputFile(path.Join(dir, "deep/a b"), "hello", 0o600|more), inputFile(path.Join(dir, "run.sh"), "echo ran", 0o700|more)}
	}
	for name, c := range map[string]struct {
		image string
		user  any
	}{"root": {image: image}, "number": {image: image, user: "1000:1000"}, "of the image": {image: volume}} {
		t.Run(name, func(t *testing.T) {
			step := realStep(t, e, c.image, volume, "user"+strconv.Itoa(len(name)), fmt.Sprintf("cd user%d; cat 'deep/a b' && ./run.sh && echo mine >deep/mine && rm -r deep", len(name)))
			if c.user != nil {
				step.BackendOptions = map[string]any{"docker": map[string]any{"user": c.user}}
			}
			require.NoError(t, e.StartStepWith(t.Context(), step, "", files(fmt.Sprint("user", len(name)), 0), func() {}))
			assert.Equal(t, "0", run("wait", toContainerName(step)), run("logs", toContainerName(step)))
			assert.Contains(t, run("logs", toContainerName(step)), "helloran")
		})
	}

	run("run", "--rm", "-v", volume+":/w", image, "sh", "-c",
		"ln -s /etc /w/out; ln -s /data /w/data; mkdir -p /w/real /w/dir/run.sh; ln -s real /w/in; ln -s /w/real /w/whole; ln -s .. /w/real/up")
	// of many directories too
	for _, more := range []int{0, 40} {
		step := realStep(t, e, volume, volume, fmt.Sprint("links", more), "cat in/deep/f whole/deep/f")
		in := func(dir string) (files []delivery.File) {
			for i := range more {
				files = append(files, inputFile(path.Join(dir, "many", strconv.Itoa(i), "f"), "x", 0o644))
			}
			return append(files, inputFile(path.Join(dir, "deep/f"), "hello", 0o644), inputFile(path.Join(dir, "run.sh"), "echo ran", 0o755))
		}
		require.NoError(t, e.StartStepWith(t.Context(), step, "", append(in("in"), in("whole")...), func() {}))
		assert.Equal(t, "0", run("wait", toContainerName(step)), run("logs", toContainerName(step)))
		assert.Equal(t, "hellohello", run("logs", toContainerName(step)))
		for dir, want := range map[string]string{
			"out": " it is not there for the step", "data": " it is not there for the step", "real/up/data": " it is not there for the step", "dir": "dir/run.sh of build/packages: a directory is there",
		} {
			assert.ErrorContains(t, e.place(t.Context(), step, in(dir)), want, dir)
		}
	}

	// what a step changed, whatever time it left, is put there again for the next
	kept := inputFile("kept", "hello", 0o644)
	changes := realStep(t, e, image, volume, "changes", "touch -r kept t && printf jello >kept && touch -r t kept && ls --full-time kept")
	require.NoError(t, e.StartStepWith(t.Context(), changes, "", []delivery.File{kept}, func() {}))
	assert.Equal(t, "0", run("wait", toContainerName(changes)), run("logs", toContainerName(changes)))
	reads := realStep(t, e, image, volume, "reads", "cat kept")
	require.NoError(t, e.StartStepWith(t.Context(), reads, "", []delivery.File{kept}, func() {}))
	run("wait", toContainerName(reads))
	assert.Equal(t, "hello", run("logs", toContainerName(reads)))

	// volumes of all steps of the agent, and links to places that are not there
	e.config.volumes = []string{"/srv:/w/agent"}
	step := realStep(t, e, volume, volume, "ways", "true")
	require.NoError(t, e.StartStepWith(t.Context(), step, "", files("plain", 0), func() {}))
	run("run", "--rm", "-v", volume+":/w", image, "sh", "-c", "ln -s /nowhere /w/gone; ln -s agent /w/toagent; echo x >/w/file")
	for dir, want := range map[string]string{"gone": "gone/deep/a b of build/packages: ", "agent": lostWhy, "toagent": lostWhy, "file": "file is a file, and has to be a directory"} {
		err := e.place(t.Context(), step, files(dir, 0))
		assert.ErrorContains(t, err, want, dir)
		t.Log(dir, err)
	}
	e.config.volumes = nil

	// a file, or a link to one, where a step before had the directory of its files
	for _, count := range []int{1, worthDirectory} {
		for made, want := range map[string]string{"echo x >/w/turned": "turned is a file, and has to be a directory", "ln -s file /w/turned": "turned is a link to a file, and has to be a directory"} {
			var turned []delivery.File
			for i := range count {
				turned = append(turned, inputFile(fmt.Sprint("turned/deep/", i), "x", 0o644))
			}
			require.NoError(t, e.place(t.Context(), step, turned))
			run("run", "--rm", "-v", volume+":/w", image, "sh", "-c", "rm -r /w/turned; "+made)
			assert.ErrorContains(t, e.place(t.Context(), step, turned), "turned/deep/0 of build/packages: "+want)
			run("run", "--rm", "-v", volume+":/w", image, "rm", "/w/turned")
		}
	}

	// a tmpfs of the step behind a link
	step = realStep(t, e, image, volume, "memory", "true")
	step.Tmpfs = []string{"/w/mem"}
	run("run", "--rm", "-v", volume+":/w", image, "sh", "-c", "mkdir -p /w/mem /w/some; ln -s ../mem /w/some/in; ln -s some/in /w/more")
	for _, dir := range []string{"mem", "some/in", "more"} {
		assert.ErrorContains(t, e.StartStepWith(t.Context(), step, "", files(dir, 0), func() {}), "which has a tmpfs at /w/mem", dir)
		require.NoError(t, e.DestroyStep(t.Context(), step, ""))
	}
	require.NoError(t, e.StartStepWith(t.Context(), step, "", files("some", 0), func() {}))

	// files that are there for one step, and for another behind a volume, or in one that is read only
	spread := func(content string) (files []delivery.File) {
		for i := range 40 {
			files = append(files, inputFile(fmt.Sprintf("spread/%d/f", i), content, 0o644))
		}
		return files
	}
	step = realStep(t, e, image, volume, "bare", "true")
	require.NoError(t, e.StartStepWith(t.Context(), step, "", spread("x"), func() {}))
	step = realStep(t, e, image, volume, "covered", "true")
	step.Volumes = append(step.Volumes, "/srv:/w/spread/19")
	assert.ErrorContains(t, e.StartStepWith(t.Context(), step, "", spread("x"), func() {}), "spread/19/f of build/packages: it is not there for the step")
	t.Cleanup(func() { run("volume", "rm", volume+"-ro") })
	step = realStep(t, e, image, volume, "readonly", "true")
	step.Volumes = append(step.Volumes, volume+"-ro:/w/spread/23:ro")
	err = e.StartStepWith(t.Context(), step, "", spread("y"), func() {})
	assert.ErrorContains(t, err, "spread/23/f of build/packages: ")
	assert.ErrorContains(t, err, delivery.OtherPath)

	step = realStep(t, e, image, volume, "many", "true")
	step.Volumes = append(step.Volumes, "/srv:/w/over/19")
	var many []delivery.File
	for i := range 1000 {
		many = append(many, inputFile(fmt.Sprintf("many/%d/f", i), "x", 0o644))
	}
	require.NoError(t, e.StartStepWith(t.Context(), step, "", many, func() {}))
	for range 2 {
		began := time.Now()
		require.NoError(t, e.place(t.Context(), step, many))
		t.Logf("1000 directories in %s", time.Since(began))
	}
	var over []delivery.File
	for i := range 40 {
		over = append(over, inputFile(fmt.Sprintf("over/%d/f", i), "x", 0o644))
	}
	assert.ErrorContains(t, e.place(t.Context(), step, over), "over/19/f of build/packages: it is not there for the step")
}

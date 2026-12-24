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
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

// volumeDaemon is a fake Docker daemon that knows of volumes and containers.
type volumeDaemon struct {
	mu      sync.Mutex
	calls   []string
	volumes map[string]map[string]any // as asked for
	created map[string]map[string]any
	upper   *tar.Header   // the layer as it was made
	image   bool          // whether it has the empty one
	stuck   chan struct{} // volumes are created once it is closed
	noMount string        // why it cannot mount an overlay
	away    bool          // whether that is all it answers
	used    string        // the volume another container has
}

func newVolumeDaemon(t *testing.T) (*volumeDaemon, *docker) {
	t.Helper()
	d := &volumeDaemon{volumes: make(map[string]map[string]any), created: make(map[string]map[string]any)}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
	require.NoError(t, err)
	return d, &docker{client: cl, info: system.Info{OSType: "linux"}}
}

func (d *volumeDaemon) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = nil
	return calls
}

func (d *volumeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Content-Type", "application/json")
	what := strings.TrimPrefix(r.URL.Path, "/v1.51/")
	name := what[strings.LastIndex(what, "/")+1:]
	var body map[string]any
	fail := func(status int, text string) {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"message": %q}`, text)
	}
	d.mu.Lock()
	stuck := d.stuck
	d.mu.Unlock()
	if what == "volumes/create" && stuck != nil {
		<-stuck
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.away:
		fail(http.StatusInternalServerError, "busy")
	case what == "containers/json":
		_, _ = io.WriteString(w, `[{"Id":"c2","Names":["/left-running"]}]`)
	case r.Method == http.MethodDelete && name == d.used:
		fail(http.StatusConflict, "remove "+name+": volume is in use - [c2]")
	case what == "volumes/create":
		_ = json.NewDecoder(r.Body).Decode(&body)
		name, _ = body["Name"].(string)
		d.calls = append(d.calls, "volume "+name)
		d.volumes[name] = body
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"Name": %q, "Mountpoint": "/var/%[1]s"}`, name)
	case what == "containers/create":
		_ = json.NewDecoder(r.Body).Decode(&body)
		name = r.URL.Query().Get("name")
		if body["Image"] == emptyImage && !d.image {
			fail(http.StatusNotFound, "No such image")
			return
		}
		if d.created[name] != nil {
			fail(http.StatusConflict, "the name is in use")
			return
		}
		d.calls = append(d.calls, "container "+name)
		d.created[name] = body
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"Id":"c1"}`)
	case what == "images/create":
		d.calls, d.image = append(d.calls, "image"), true
		_, _ = io.Copy(io.Discard, r.Body)
	case r.Method == http.MethodDelete:
		d.calls = append(d.calls, "remove "+name)
		delete(d.created, name)
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(what, "volumes/"):
		_, _ = fmt.Fprintf(w, `{"Name": %q, "Mountpoint": "/var/%[1]s"}`, name)
	case name == "archive" && r.Method == http.MethodPut:
		archive := tar.NewReader(r.Body)
		d.upper, _ = archive.Next()
	case name == "archive":
		if d.noMount != "" && strings.HasPrefix(r.URL.Query().Get("path"), heldLayer) {
			fail(http.StatusInternalServerError, d.noMount)
			return
		}
		w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString([]byte("{}")))
		if r.Method == http.MethodGet {
			archive := tar.NewWriter(w)
			_ = archive.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o1777, Uid: 12, Gid: 34})
			_ = archive.Close()
		}
	default:
		d.calls = append(d.calls, r.Method+" "+what)
		_, _ = io.WriteString(w, `{}`)
	}
}

// folderConfig is that of a workflow with a clone, a service, and steps of which those
// named clean name inputs.
func folderConfig(names ...string) *backend_types.Config {
	step := func(name string) *backend_types.Step {
		return &backend_types.Step{
			UUID: name, Name: name, InputsDeclared: strings.HasPrefix(name, "clean"), WorkspaceBase: "/woodpecker",
			Volumes: []string{"cache:/cache", "wp_default:/woodpecker"},
		}
	}
	conf := &backend_types.Config{Volume: "wp_default", Network: "wp_default", Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{step("clone")}}, {Steps: []*backend_types.Step{step("checkout")}}}}
	conf.Stages[0].Steps[0].Type, conf.Stages[1].Steps[0].Checkout = backend_types.StepTypeClone, true
	for _, name := range names {
		conf.Stages = append(conf.Stages, &backend_types.Stage{Steps: []*backend_types.Step{step(name)}})
	}
	return conf
}

func volumesOf(conf *backend_types.Config) (of []string) {
	for _, stage := range conf.Stages {
		for _, step := range stage.Steps {
			of = append(of, step.Name+" "+step.Volumes[1])
		}
	}
	return of
}

// Without a step that names inputs all is as if there were no folders.
func TestFoldersOfNone(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("db", "build")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	assert.Equal(t, []string{"volume wp_default", "POST networks/create"}, d.take())
	assert.Equal(t, []string{"clone wp_default:/woodpecker", "checkout wp_default:/woodpecker", "db wp_default:/woodpecker", "build wp_default:/woodpecker"}, volumesOf(conf))
	for _, stage := range conf.Stages {
		require.NoError(t, e.makeFolder(t.Context(), stage.Steps[0]))
	}
	assert.Empty(t, d.take())
	require.NoError(t, e.DestroyWorkflow(t.Context(), conf, ""))
	for _, call := range d.take() {
		assert.NotContains(t, call, "_folder")
		assert.NotContains(t, call, "_shared")
	}
}

func TestFolders(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("db", "build", "clean", "clean2")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	assert.Equal(t, []string{
		"clone wp_default_checkout:/woodpecker", "checkout wp_default_checkout:/woodpecker", "db wp_default_shared:/woodpecker:nocopy", "build wp_default_shared:/woodpecker:nocopy",
		"clean wp_clean_folder:/woodpecker:nocopy", "clean2 wp_clean2_folder:/woodpecker:nocopy",
	}, volumesOf(conf))
	assert.Equal(t, "cache:/cache", conf.Stages[4].Steps[0].Volumes[0])
	assert.Equal(t, []string{"volume wp_default_checkout", "volume wp_default", "POST networks/create"}, d.take())
	assert.Equal(t, map[string]any{"type": "none", "o": "bind", "device": noTemplate}, d.volumes["wp_default"]["DriverOpts"], "who names it is not to work in the template")

	made := func(stage int) []string {
		require.NoError(t, e.makeFolder(t.Context(), conf.Stages[stage].Steps[0]))
		return d.take()
	}
	assert.Empty(t, made(0), "the clone works in the template")
	assert.Empty(t, made(1))
	assert.Equal(t, []string{"volume wp_default_shared_layer", "image", "container wp_default_shared_holder", "volume wp_default_shared"}, made(2))
	assert.Equal(t, []string{"volume wp_default_shared"}, made(3), "it is the same, and there if it was removed")
	delete(d.created, "wp_default_shared_holder")
	assert.Equal(t, []string{"container wp_default_shared_holder", "volume wp_default_shared"}, made(3), "what holds it was pruned")
	assert.Equal(t, []string{"volume wp_clean_folder_layer", "container wp_clean_folder_holder", "volume wp_clean_folder"}, made(4))

	assert.Equal(t, []any{int64(0o1777), 12, 34, "upper"}, []any{d.upper.Mode, d.upper.Uid, d.upper.Gid, strings.Trim(d.upper.Name, "/")})
	assert.Equal(t, map[string]any{
		"type": "overlay", "device": "overlay",
		"o": "lowerdir=/var/wp_default_checkout,upperdir=/var/wp_clean_folder_layer/upper,workdir=/var/wp_clean_folder_layer/work,redirect_dir=on,metacopy=on",
	}, d.volumes["wp_clean_folder"]["DriverOpts"])
	host, _ := d.created["wp_clean_folder_holder"]["HostConfig"].(map[string]any)
	assert.Equal(t, []any{"wp_default_checkout:/template:ro,nocopy", "wp_clean_folder_layer:/layer:nocopy"}, host["Binds"])
	for _, name := range []string{"wp_default", "wp_default_checkout", "wp_clean_folder", "wp_clean_folder_layer", "wp_default_shared"} {
		assert.Equal(t, map[string]any{labelWorkspace: "wp_default"}, d.volumes[name]["Labels"], name)
	}
	assert.Equal(t, map[string]any{labelWorkspace: "wp_default"}, d.created["wp_clean_folder_holder"]["Labels"])

	require.NoError(t, e.DestroyStep(t.Context(), conf.Stages[4].Steps[0], ""))
	calls := d.take()
	assert.Equal(t, []string{"remove wp_clean_folder", "remove wp_clean_folder_holder", "remove wp_clean_folder_layer"}, calls[len(calls)-3:])

	// an agent started anew knows of no folder it made
	require.NoError(t, (&docker{client: e.client}).DestroyWorkflow(t.Context(), conf, ""))
	calls = d.take()
	assert.Equal(t, []string{"remove wp_default_shared", "remove wp_default_shared_holder", "remove wp_default_shared_layer", "remove wp_default_checkout", "remove wp_default"}, calls[len(calls)-6:len(calls)-1])
	assert.Contains(t, calls, "remove wp_clean2_folder")
	assert.Less(t, slices.Index(calls, "remove wp_clean"), slices.Index(calls, "remove wp_clean_folder"))
}

// The folder of a step is there before its container is, and one that cannot be made
// keeps the step from starting.
func TestFolderBeforeItsContainer(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("clean")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	d.take()
	step := conf.Stages[2].Steps[0]
	step.Image = "busybox"
	require.ErrorContains(t, e.StartStep(t.Context(), step, ""), "could not attach", "which this daemon cannot")
	calls := d.take()
	made := slices.Index(calls, "volume wp_clean_folder")
	require.GreaterOrEqual(t, made, 0, calls)
	assert.Less(t, made, slices.Index(calls, "container wp_clean"))

	conf = folderConfig("cleaner")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	d.take()
	d.away = true
	step = conf.Stages[2].Steps[0]
	step.Image = "busybox"
	assert.ErrorContains(t, e.StartStep(t.Context(), step, ""), "the folder of the step could not be made")
	assert.NotContains(t, d.take(), "container wp_cleaner")
}

// What a container still has is not taken from below it: the step is told which one.
func TestFolderInUse(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("clean")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	d.used = "wp_clean_folder"
	d.take()
	var told []string
	ctx := delivery.WithTell(t.Context(), func(text string) { told = append(told, text) })
	require.NoError(t, e.DestroyStep(ctx, conf.Stages[2].Steps[0], ""))
	require.Len(t, told, 1)
	assert.Contains(t, told[0], "the container left-running uses it")
	calls := d.take()
	assert.NotContains(t, calls, "remove wp_clean_folder_holder")
	assert.NotContains(t, calls, "remove wp_clean_folder_layer")

	d.used = ""
	require.NoError(t, e.DestroyWorkflow(t.Context(), conf, ""))
	calls = d.take()
	assert.Contains(t, calls, "remove wp_clean_folder_layer", "it is tried again at the end")
	assert.Less(t, slices.Index(calls, "remove wp_clean_folder"), slices.Index(calls, "remove wp_default_checkout"))
}

// Steps that start at once make the empty image once.
func TestFoldersAtOnce(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("clean1", "clean2", "clean3", "clean4", "clean5", "clean6")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	var starts sync.WaitGroup
	for _, stage := range conf.Stages[2:] {
		starts.Go(func() { assert.NoError(t, e.makeFolder(t.Context(), stage.Steps[0])) })
	}
	starts.Wait()
	images := slices.DeleteFunc(d.take(), func(call string) bool { return call != "image" })
	assert.Len(t, images, 1)
}

// A step that waits for the daemon tells it.
func TestFolderSlow(t *testing.T) {
	d, e := newVolumeDaemon(t)
	conf := folderConfig("clean")
	require.NoError(t, e.SetupWorkflow(t.Context(), conf, ""))
	d.stuck, e.folders.slow = make(chan struct{}), 10*time.Millisecond
	told := make(chan string, 1)
	ctx := delivery.WithTell(t.Context(), func(text string) { told <- text; close(d.stuck) })
	require.NoError(t, e.makeFolder(ctx, conf.Stages[2].Steps[0]))
	assert.Contains(t, <-told, "the Docker daemon takes long")
}

// A daemon that hangs ends the step, not the agent; canceled it is waited for.
func TestFolderOfADaemonThatHangs(t *testing.T) {
	d, e := newVolumeDaemon(t)
	d.stuck = make(chan struct{})
	time.AfterFunc(300*time.Millisecond, func() { close(d.stuck) })
	f := &folder{name: "wp_x_folder", template: "wp_default"}
	assert.ErrorContains(t, e.makeFolderIn(t.Context(), f, 50*time.Millisecond), "the Docker daemon took longer than 50ms")
	assert.Equal(t, []string{"volume wp_x_folder_layer"}, d.take(), "it is there to be removed")
	require.NoError(t, e.makeFolderIn(t.Context(), f, time.Minute))
	f.options = "" // as if it had come later
	require.NoError(t, e.makeFolderIn(t.Context(), f, time.Minute), "what is there already is used")
}

func TestFoldersAble(t *testing.T) {
	d, e := newVolumeDaemon(t)
	require.NoError(t, e.Folders(t.Context()))
	left := make(map[string]bool)
	for _, call := range d.take() {
		if name, is := strings.CutPrefix(call, "remove "); is {
			delete(left, name)
		} else if _, name, is := strings.Cut(call, " "); is {
			left[name] = true
		}
	}
	assert.Empty(t, left)

	forGood := func(want string) {
		t.Helper()
		err := e.Folders(t.Context())
		assert.ErrorContains(t, err, want)
		_, is := errors.AsType[*delivery.UnableError](err)
		assert.True(t, is, err)
	}
	mayPass := func() {
		t.Helper()
		err := e.Folders(t.Context())
		require.Error(t, err)
		_, is := errors.AsType[*delivery.UnableError](err)
		assert.False(t, is, err)
	}
	d.noMount = "failed to mount local volume: invalid argument"
	forGood("invalid argument")
	d.noMount = "the daemon is busy"
	mayPass()
	d.away = true
	mayPass()
	e.info.SecurityOptions = []string{"name=seccomp,profile=builtin", "name=selinux"}
	forGood("SELinux")
	e.info.OSType = "windows"
	forGood("windows")
}

// realFolders is a workflow on the daemon of the docker command, whose clone ran the
// script.
type realFolders struct {
	*testing.T
	e    *docker
	conf *backend_types.Config
	run  func(args ...string) string
}

func newRealFolders(t *testing.T, clone string, steps ...*backend_types.Step) *realFolders {
	t.Helper()
	image := os.Getenv("STRATIM_TEST_DOCKER")
	if image == "" {
		t.Skip("STRATIM_TEST_DOCKER is not set")
	}
	cl, err := client.New(client.FromEnv)
	require.NoError(t, err)
	r := &realFolders{T: t, e: &docker{client: cl, info: system.Info{OSType: "linux"}}}
	r.run = func(args ...string) string {
		out, err := exec.Command("docker", args...).CombinedOutput() //nolint:noctx // of the cleaning too
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	name := fmt.Sprintf("sf-%d", time.Now().UnixNano())
	r.conf = &backend_types.Config{Volume: name, Network: name}
	for i, step := range append([]*backend_types.Step{{Name: "clone", Entrypoint: []string{"sh", "-c", clone}}}, steps...) {
		step.UUID, step.Checkout = name+"-"+step.Name, i == 0
		step.WorkspaceBase, step.WorkingDir = "/w", "/w"
		step.Volumes = append([]string{name + ":/w"}, step.Volumes...)
		if step.Image == "" {
			step.Image = image
		}
		r.conf.Stages = append(r.conf.Stages, &backend_types.Stage{Steps: []*backend_types.Step{step}})
	}
	require.NoError(t, r.e.SetupWorkflow(t.Context(), r.conf, ""))
	t.Cleanup(func() {
		// as an agent that was started anew, and knows of nothing
		require.NoError(t, (&docker{client: cl}).DestroyWorkflow(context.WithoutCancel(t.Context()), r.conf, ""))
		assert.Empty(t, r.left())
	})
	r.wants("clone", "")
	return r
}

// left are the volumes and containers of the workflow.
func (r *realFolders) left() string {
	return strings.TrimSpace(r.run("volume", "ls", "-q", "--filter", "name="+r.conf.Volume) + "\n" + r.run("ps", "-aq", "--filter", "name="+r.conf.Volume))
}

func (r *realFolders) step(name string) *backend_types.Step {
	for _, stage := range r.conf.Stages {
		if stage.Steps[0].Name == name {
			return stage.Steps[0]
		}
	}
	r.Fatal(name)
	return nil
}

func (r *realFolders) start(name string, files ...delivery.File) {
	r.Helper()
	step := r.step(name)
	if len(files) > 0 {
		step.Inputs = someInput
		require.NoError(r, r.e.StartStepWith(r.Context(), step, "", files, func() {}))
		return
	}
	require.NoError(r, r.e.StartStep(r.Context(), step, ""))
}

// wants runs a step, which is to be a success and to tell this.
func (r *realFolders) wants(name, want string, files ...delivery.File) {
	r.Helper()
	r.start(name, files...)
	container := toContainerName(r.step(name))
	code := r.run("wait", container)
	log := r.run("logs", container)
	assert.Equal(r, "0", code, name+": "+log)
	assert.Equal(r, want, log, name)
}

func shared(name, script string) *backend_types.Step {
	return &backend_types.Step{Name: name, Entrypoint: []string{"sh", "-c", script}}
}

func clean(name, script string) *backend_types.Step {
	step := shared(name, script)
	step.InputsDeclared = true
	return step
}

// A step that names inputs sees what was cloned and its files, and nothing of what the
// others do, nor they of what it does.
func TestFoldersOfDocker(t *testing.T) {
	r := newRealFolders(t, "mkdir -p src/deep; echo cloned >src/a; ln -s src/a link; chown -R 1000:1000 /w; chmod 1770 /w",
		shared("service", "touch up; while [ ! -e stop ]; do sleep 0.1; done; ls"),
		shared("build", "while [ ! -e up ]; do sleep 0.1; done; echo built >out; echo changed >src/a; rm link"),
		clean("none", "stat -c '%a %u' .; ls; cat link; mv src moved; rm link; echo mine >mine"),
		clean("files", "ls; cat pkg/x; echo more >>pkg/x; echo more >>src/a"),
		clean("again", "ls; cat pkg/x src/a"),
		shared("after", "ls; cat src/a; touch stop"),
	)
	r.start("service")
	r.wants("build", "")
	r.wants("none", "1770 1000\nlink\nsrc\ncloned")
	r.wants("files", "link\npkg\nsrc\nx", inputFile("pkg/x", "x", 0o644))
	r.wants("again", "link\npkg\nsrc\nxcloned", inputFile("pkg/x", "x", 0o644))
	r.wants("after", "out\nsrc\nup\nchanged")
	r.run("wait", toContainerName(r.step("service")))
	assert.Equal(t, "out\nsrc\nstop\nup", r.run("logs", toContainerName(r.step("service"))))

	// the folder goes with its step
	require.NoError(t, r.e.DestroyStep(t.Context(), r.step("files"), ""))
	assert.NotContains(t, r.left(), "-files")
	assert.Contains(t, r.left(), "-again")
}

// Steps that run at the same time write files of the same names, and each has its own.
func TestFoldersAtOnceOfDocker(t *testing.T) {
	const script = "while [ ! -e go ]; do echo $0 >mine; echo $0 >pkg/x; sleep 0.1; done; cat mine pkg/x src; ls"
	steps := []*backend_types.Step{shared("shared", "mkdir pkg; while [ ! -e go ]; do echo shared >mine; echo shared >src; sleep 0.1; done; cat mine src; ls")}
	for i := range 6 {
		step := clean(fmt.Sprint("at", i), script)
		step.Entrypoint = append(step.Entrypoint, step.Name)
		steps = append(steps, step)
	}
	r := newRealFolders(t, "echo cloned >src", steps...)
	var starts sync.WaitGroup
	for _, step := range steps {
		starts.Go(func() {
			if step.InputsDeclared {
				step.Inputs = someInput
				assert.NoError(t, r.e.StartStepWith(t.Context(), step, "", []delivery.File{inputFile("pkg/x", "x", 0o644)}, func() {}))
			} else {
				assert.NoError(t, r.e.StartStep(t.Context(), step, ""))
			}
		})
	}
	starts.Wait()
	time.Sleep(500 * time.Millisecond)
	for _, step := range steps {
		assert.Equal(t, "true", r.run("inspect", "-f", "{{.State.Running}}", toContainerName(step)), "all run at once")
	}
	for _, step := range steps {
		r.run("exec", toContainerName(step), "touch", "/w/go")
		assert.Equal(t, "0", r.run("wait", toContainerName(step)))
		want := "shared\nshared\ngo\nmine\npkg\nsrc"
		if step.InputsDeclared {
			want = fmt.Sprintf("%s\n%[1]s\ncloned\ngo\nmine\npkg\nsrc", step.Name)
		}
		assert.Equal(t, want, r.run("logs", toContainerName(step)))
	}
}

// A step that fills the disk its folder is on is told so, as are files there is no room
// for, and all is removed.
func TestFolderOnAFullDiskOfDocker(t *testing.T) {
	r := newRealFolders(t, "echo cloned >a", clean("writes", "head -c 30000000 /dev/zero >big; echo ended $?; ls -s big a; echo more >>a"), clean("files", "true"))
	for _, step := range []string{"writes", "files"} {
		// the layer is on a disk of its own, which is there while a container has it
		layer := ownFolder(r.step(step)) + "_layer"
		r.run("volume", "create", "--opt", "type=tmpfs", "--opt", "device=tmpfs", "--opt", "o=size=10m", layer)
		r.run("run", "-d", "--name", layer+"-disk", "-v", layer+":/disk", r.step(step).Image, "sleep", "600")
	}
	r.start("writes")
	container := toContainerName(r.step("writes"))
	code := r.run("wait", container)
	t.Logf("ended with %s: %s", code, r.run("logs", container))
	assert.NotEqual(t, "0", code)
	assert.Contains(t, r.run("logs", container), "No space left on device")

	files := r.step("files")
	files.Inputs = someInput
	err := r.e.StartStepWith(t.Context(), files, "", []delivery.File{inputFile("big", string(make([]byte, 30<<20)), 0o644)}, func() {})
	assert.ErrorContains(t, err, "no space left on device")
	t.Log(err)
	for _, step := range []string{"writes", "files"} {
		r.run("rm", "-f", ownFolder(r.step(step))+"_layer-disk")
	}
}

// git says of a folder what it says of the workspace of all, to the user of the clone and
// to another.
func TestFolderGitOfDocker(t *testing.T) {
	const script = `exec 2>&1; id -u; stat -c "%a %u" . .git; git status --porcelain 2>&1 | head -1
g="git -c safe.directory=/w"; $g status --porcelain && echo x >new && $g add new && $g status --porcelain && $g rm -qf new; echo $?`
	var steps []*backend_types.Step
	for _, user := range []string{"1000", ""} { // root leaves folders the other cannot write to
		for _, step := range []*backend_types.Step{shared("shared"+user, script), clean("clean"+user, script)} {
			step.Image = constant.DefaultClonePlugin
			if user != "" {
				step.BackendOptions = map[string]any{"docker": map[string]any{"user": user}}
			}
			steps = append(steps, step)
		}
	}
	for _, mode := range []string{"755", "777"} {
		r := newRealFolders(t, "true", append([]*backend_types.Step{{Name: "git", Type: backend_types.StepTypeClone, Image: constant.DefaultClonePlugin, Entrypoint: []string{
			"sh", "-c", "git init -q -b main . && git -c user.name=a -c user.email=a@example.com commit -q --allow-empty -m a && chmod -R " + mode + " /w",
		}}}, copyOf(steps)...)...)
		r.wants("git", "")
		told := make(map[string]string)
		for _, step := range steps {
			r.start(step.Name)
			r.run("wait", toContainerName(r.step(step.Name)))
			told[step.Name] = r.run("logs", toContainerName(r.step(step.Name)))
			t.Logf("mode %s, %s: %s", mode, step.Name, told[step.Name])
		}
		assert.Equal(t, told["shared"], told["clean"])
		assert.Equal(t, told["shared1000"], told["clean1000"])
	}
}

func copyOf(steps []*backend_types.Step) (copies []*backend_types.Step) {
	for _, step := range steps {
		again := *step
		copies = append(copies, &again)
	}
	return copies
}

// While a step works its folder is not to be had, whatever is removed that is not used.
func TestFolderInUseOfDocker(t *testing.T) {
	r := newRealFolders(t, "echo cloned >a", clean("clean", "while [ ! -e stop ]; do sleep 0.1; done; cat a"))
	r.start("clean")
	for _, volume := range []string{templateOf(r.conf), ownFolder(r.step("clean")), ownFolder(r.step("clean")) + "_layer"} {
		_, err := r.e.client.VolumeRemove(t.Context(), volume, client.VolumeRemoveOptions{Force: true})
		assert.ErrorContains(t, err, "in use", volume)
	}
	container := toContainerName(r.step("clean"))
	r.run("exec", container, "touch", "stop")
	r.run("wait", container)
	assert.Equal(t, "cloned", r.run("logs", container))
}

// With the socket of the daemon a step has its folder by the volumes of its own container.
// By the name of the workflow it has nothing, and is told so; what it leaves running keeps
// the folder until the end of the workflow.
func TestFolderSocketOfDocker(t *testing.T) {
	r := newRealFolders(t, "echo cloned >a", clean("clean", "echo mine >b; while [ ! -e stop ]; do sleep 0.1; done"))
	step := r.step("clean")
	r.start("clean")
	own, other := toContainerName(step), r.conf.Volume+"-other"
	out, err := exec.CommandContext(t.Context(), "docker", "run", "--rm", "-v", r.conf.Volume+":/x", step.Image, "ls", "/x").CombinedOutput()
	require.Error(t, err)
	assert.Contains(t, string(out), noTemplate)
	t.Log(string(out))
	r.run("run", "-d", "--name", other, "--volumes-from", own, step.Image, "sleep", "600")
	assert.Equal(t, "a\nb", r.run("exec", other, "ls", "/w"))

	r.run("exec", own, "touch", "/w/stop")
	r.run("wait", own)
	var told []string
	ctx := delivery.WithTell(t.Context(), func(text string) { told = append(told, text) })
	require.NoError(t, r.e.DestroyStep(ctx, step, ""))
	require.Len(t, told, 1)
	assert.Contains(t, told[0], other)
	t.Log(told[0])
	assert.Equal(t, "a\nb\nstop", r.run("exec", other, "ls", "/w"), "it has all of it still")
	assert.Equal(t, "cloned", r.run("exec", other, "cat", "/w/a"))
	r.run("rm", "-f", other)
}

// What it costs to change the owner of a big checkout: a folder of its own copies each
// file it writes to first, and of the others what is told of them.
func TestFolderChownOfDocker(t *testing.T) {
	for _, declared := range []bool{false, true} {
		step := shared("chown", "chown -R 1000:1000 .")
		step.InputsDeclared = declared
		change := shared("change", "for f in $(find . -type f | head -4500); do echo more >>$f; done; cat 1/1 | wc -c; stat -c %u 1/1")
		change.InputsDeclared = declared
		r := newRealFolders(t, "for d in $(seq 450); do mkdir $d; for f in $(seq 100); do head -c 10000 /dev/zero >$d/$f; done; done", step, change)
		for _, step := range []*backend_types.Step{step, change} {
			began := time.Now()
			r.start(step.Name)
			assert.Equal(t, "0", r.run("wait", toContainerName(step)))
			t.Logf("declared %t: %s in %s: %s", declared, step.Name, time.Since(began), r.run("logs", toContainerName(step)))
		}
	}
}

// Whenever the start is canceled, nothing is left once the workflow is removed, though a
// step still writes.
func TestFolderCanceledOfDocker(t *testing.T) {
	var steps []*backend_types.Step
	for i := range 20 {
		steps = append(steps, clean(fmt.Sprint("clean", i), "true"))
	}
	r := newRealFolders(t, "echo cloned >a", append([]*backend_types.Step{clean("writes", "while true; do echo x >>a; done")}, steps...)...)
	r.start("writes")
	for i, step := range steps {
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(15*i)*time.Millisecond)
		step.Inputs = someInput
		_ = r.e.StartStepWith(ctx, step, "", inputFiles(), func() {})
		cancel()
	}
}

// The probe of the agent tries it, and leaves nothing.
func TestFoldersAbleOfDocker(t *testing.T) {
	r := newRealFolders(t, "true")
	began := time.Now()
	require.NoError(t, r.e.Folders(t.Context()))
	t.Logf("in %s", time.Since(began))
	assert.Empty(t, r.run("volume", "ls", "-q", "--filter", "name=stratim_probe"))
	assert.Empty(t, r.run("ps", "-aq", "--filter", "name=stratim_probe"))
}

// What folders cost, of a checkout with many files.
func TestFolderTimesOfDocker(t *testing.T) {
	for _, declared := range []bool{false, true} {
		steps := []*backend_types.Step{shared("first", "true"), shared("second", "true"), shared("third", "find . -type f | wc -l")}
		if declared {
			steps[1].InputsDeclared, steps[2].InputsDeclared = true, true
		}
		r := newRealFolders(t, "for d in $(seq 450); do mkdir $d; for f in $(seq 100); do echo $f >$d/$f; done; done", steps...)
		for _, step := range steps {
			began := time.Now()
			r.start(step.Name)
			t.Logf("declared %t: %s started in %s", declared, step.Name, time.Since(began))
			r.run("wait", toContainerName(step))
		}
		assert.Equal(t, "45000", r.run("logs", toContainerName(steps[2])))
		began := time.Now()
		require.NoError(t, r.e.DestroyWorkflow(t.Context(), r.conf, ""))
		t.Logf("declared %t: removed in %s", declared, time.Since(began))
		assert.Empty(t, r.left())
	}
}

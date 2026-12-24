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

package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// imageDaemon is a docker daemon with one container and its image.
type imageDaemon struct {
	version   system.VersionResponse
	container container.InspectResponse
	image     image.InspectResponse
	failImage bool
}

func (d *imageDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var answer any
	switch _, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/"); path {
	case "version":
		answer = d.version
	case "containers/wp_u1/json":
		answer = d.container
	case "images/" + d.image.ID + "/json":
		if d.failImage {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		answer = d.image
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := json.Marshal(answer)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

func (d *imageDaemon) backend(t *testing.T, info system.Info) *docker {
	t.Helper()
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.53"))
	require.NoError(t, err)
	e := &docker{client: cl, info: info}
	e.images = e.imageStore(t.Context())
	return e
}

var (
	dockerVersion  = system.VersionResponse{Components: []system.ComponentVersion{{Name: "Engine"}, {Name: "containerd"}}}
	podmanVersion  = system.VersionResponse{Components: []system.ComponentVersion{{Name: "Podman Engine"}}}
	graphInfo      = system.Info{OSType: "linux", Architecture: "x86_64", DriverStatus: [][2]string{{"Backing Filesystem", "extfs"}}}
	containerdInfo = system.Info{OSType: "linux", Architecture: "x86_64", DriverStatus: [][2]string{{"driver-type", "io.containerd.snapshotter.v1"}}}
)

func TestImageDigestOfGraphStore(t *testing.T) {
	one, two := digest.FromString("one").String(), digest.FromString("two").String()
	for name, c := range map[string]struct {
		image   string
		digests []string
		arch    string
		want    string
	}{
		"pulled by a tag":            {"alpine:3.20", []string{"alpine@" + one}, "amd64", one},
		"a full name":                {"docker.io/library/alpine", []string{"alpine@" + one}, "amd64", one},
		"a registry with a port":     {"localhost:5000/a/b:1", []string{"a/b@" + two, "localhost:5000/a/b@" + one}, "amd64", one},
		"named by one of its two":    {"alpine@" + one, []string{"alpine@" + one, "alpine@" + two}, "amd64", one},
		"built or loaded":            {"mine/built:1", []string{}, "amd64", ""},
		"tagged for another place":   {"registry.test/alpine:1", []string{"alpine@" + one}, "amd64", ""},
		"another platform":           {"alpine:3.20", []string{"alpine@" + one}, "arm64", ""},
		"named by its id":            {strings.Repeat("a1", 32), []string{"alpine@" + one}, "amd64", ""},
		"a digest that is no digest": {"alpine:3.20", []string{"<none>@<none>"}, "amd64", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := &imageDaemon{
				version:   dockerVersion,
				container: container.InspectResponse{Image: "sha256:id"},
				image:     image.InspectResponse{ID: "sha256:id", RepoDigests: c.digests, Os: "linux", Architecture: c.arch},
			}
			got := d.backend(t, graphInfo).ImageDigest(t.Context(), &backend_types.Step{UUID: "u1", Image: c.image}, "task")
			assert.Equal(t, c.want, got)
		})
	}
}

// The containerd store gives an image built or tagged on the machine a digest
// in each repository it is tagged for, and none in the one it was pulled from
// once the tag moved.
func TestImageDigestOfContainerdStore(t *testing.T) {
	index, manifest := digest.FromString("index"), digest.FromString("manifest")
	pulled := func(repos ...string) *image.Identity {
		identity := &image.Identity{}
		for _, r := range repos {
			identity.Pull = append(identity.Pull, image.PullIdentity{Repository: r})
		}
		return identity
	}
	for name, c := range map[string]struct {
		image    string
		digests  []string
		identity *image.Identity
		manifest bool
		want     string
	}{
		"pulled":                     {"alpine:3.20", []string{"alpine@" + index.String()}, pulled("docker.io/library/alpine"), true, manifest.String()},
		"pulled, the tag moved":      {"alpine:3.20", nil, pulled("docker.io/library/alpine"), true, manifest.String()},
		"a registry with a port":     {"localhost:5000/a/b:1", nil, pulled("localhost/a/b"), true, manifest.String()},
		"a port and no domain":       {"registry:5000/a:1", nil, pulled("docker.io/registry/a"), true, manifest.String()},
		"two ports of a host":        {"localhost:5001/a:1", []string{"localhost:5000/a@" + index.String(), "localhost:5001/a@" + index.String()}, pulled("localhost/a"), true, ""},
		"one port, told":             {"localhost:5000/a:1", []string{"localhost:5000/a@" + index.String(), "mine/a@" + index.String()}, pulled("localhost/a"), true, manifest.String()},
		"built":                      {"mine/built:1", []string{"mine/built@" + index.String()}, &image.Identity{Build: []image.BuildIdentity{{Ref: "x"}}}, true, ""},
		"loaded":                     {"mine/built:1", []string{"mine/built@" + index.String()}, nil, true, ""},
		"tagged for another place":   {"registry.test/alpine:1", []string{"registry.test/alpine@" + index.String()}, pulled("docker.io/library/alpine"), true, ""},
		"a daemon without manifests": {"alpine:3.20", []string{"alpine@" + index.String()}, pulled("docker.io/library/alpine"), false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			inspect := container.InspectResponse{Image: index.String()}
			if c.manifest {
				require.NoError(t, json.Unmarshal([]byte(`{"ImageManifestDescriptor":{"digest":"`+manifest.String()+`"}}`), &inspect))
			}
			d := &imageDaemon{
				version:   dockerVersion,
				container: inspect,
				image:     image.InspectResponse{ID: index.String(), RepoDigests: c.digests, Identity: c.identity, Os: "linux", Architecture: "amd64"},
			}
			step := &backend_types.Step{UUID: "u1", Image: c.image}
			assert.Equal(t, c.want, d.backend(t, containerdInfo).ImageDigest(t.Context(), step, "task"))
			if c.manifest {
				assert.Equal(t, c.want, d.backend(t, graphInfo).ImageDigest(t.Context(), step, "task"), "moved to that store since the agent started")
			}
		})
	}
}

func TestImageDigestNotRead(t *testing.T) {
	one := digest.FromString("one").String()
	step := &backend_types.Step{UUID: "u1", Image: "alpine"}
	daemon := func() *imageDaemon {
		return &imageDaemon{
			version:   dockerVersion,
			container: container.InspectResponse{Image: "sha256:id"},
			image:     image.InspectResponse{ID: "sha256:id", RepoDigests: []string{"alpine@" + one}, Os: "linux", Architecture: "amd64"},
		}
	}
	require.Equal(t, one, daemon().backend(t, graphInfo).ImageDigest(t.Context(), step, "task"))

	podman := daemon()
	podman.version = podmanVersion
	assert.Empty(t, podman.backend(t, graphInfo).ImageDigest(t.Context(), step, "task"), "another daemon than Docker's")

	failing := daemon()
	failing.failImage = true
	assert.Empty(t, failing.backend(t, graphInfo).ImageDigest(t.Context(), step, "task"))

	assert.Empty(t, daemon().backend(t, graphInfo).ImageDigest(t.Context(), &backend_types.Step{UUID: "gone", Image: "alpine"}, "task"))

	canceled, cancel := context.WithCancelCause(t.Context())
	cancel(nil)
	assert.Empty(t, daemon().backend(t, graphInfo).ImageDigest(canceled, step, "task"))
}

// Load finds out how the daemon keeps its images.
func TestLoadImageStore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.53")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			_, _ = w.Write([]byte(`{"OSType":"linux","Architecture":"x86_64","DriverStatus":[["driver-type","io.containerd.snapshotter.v1"]]}`))
		case strings.HasSuffix(r.URL.Path, "/version"):
			_, _ = w.Write([]byte(`{"Components":[{"Name":"Engine"}]}`))
		}
	}))
	defer srv.Close()
	e := &docker{}
	cmd := &cli.Command{Flags: Flags, Action: func(ctx context.Context, c *cli.Command) error {
		_, err := e.Load(context.WithValue(ctx, backend_types.CliCommand, c))
		return err
	}}
	require.NoError(t, cmd.Run(t.Context(), []string{"agent", "--backend-docker-host=tcp://" + srv.Listener.Addr().String()}))
	assert.Equal(t, imageStoreContainerd, e.images)
}

func TestImageArch(t *testing.T) {
	for arch, want := range map[string]string{"x86_64": "amd64", "aarch64": "arm64", "armv7l": "arm", "i686": "386", "s390x": "s390x"} {
		assert.Equal(t, want, imageArch(arch), arch)
	}
}

// TestImageDigestOfDocker reads the digests of images of a real daemon, where
// STRATIM_TEST_DOCKER names an image of a registry that has a shell.
func TestImageDigestOfDocker(t *testing.T) {
	name := os.Getenv("STRATIM_TEST_DOCKER")
	if name == "" {
		t.Skip("STRATIM_TEST_DOCKER is not set")
	}
	run := func(args ...string) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput()
		require.NoError(t, err, "%v: %s", args, out)
	}
	cl, err := client.New(client.FromEnv)
	require.NoError(t, err)
	info, err := cl.Info(t.Context(), client.InfoOptions{})
	require.NoError(t, err)
	e := &docker{client: cl, info: info.Info}
	e.images = e.imageStore(t.Context())

	of := func(uuid, name string) string {
		t.Helper()
		step := &backend_types.Step{UUID: "digest-test-" + uuid, Image: name}
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", toContainerName(step)).Run() }) //nolint:noctx
		run("create", "--name", toContainerName(step), name, "true")
		return e.ImageDigest(t.Context(), step, "task")
	}

	run("pull", "-q", name)
	got := of("pulled", name)
	require.NoError(t, digest.Digest(got).Validate())
	repo, _, _ := strings.Cut(name, ":")
	run("pull", "-q", repo+"@"+got)
	assert.Equal(t, got, of("again", repo+"@"+got), "the registry has it by the digest told")

	const local = "stratim-digest-test/local:1"
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", local).Run() }) //nolint:noctx
	run("tag", name, local)
	assert.Empty(t, of("tagged", local))
	run("rmi", local)
	run("commit", "wp_digest-test-pulled", local)
	assert.Empty(t, of("made", local))
}

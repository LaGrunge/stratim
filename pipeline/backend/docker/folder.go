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
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/oklog/ulid/v2"
	"github.com/rs/zerolog/log"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

const (
	// How long the daemon may take to make a folder. It does nothing else while it
	// removes a big volume, and what a step waits for may have taken hours. While other
	// steps keep the disk busy it takes minutes too: six were seen, beside three builds.
	folderEnd = 15 * time.Minute
	// How long it may take until that is told.
	folderSlow = 10 * time.Second
	// How long it may take to try whether it can.
	probeEnd = time.Minute
	// An image with nothing in it, for containers that never start.
	emptyImage = "stratim/empty"
	// Where the container that holds the volumes of a folder has them.
	heldTemplate = "/template"
	heldLayer    = "/layer"

	labelWorkspace = "wp_workspace"
)

// A workflow with a step that names inputs has its workspace in layers. What the clone
// and the checkouts leave in its volume is the template, which nothing writes to after
// them. Each step that names inputs works in a folder of its own: an overlay with the
// template below, so that it is made at once and holds only what the step changes. All
// others share one.

// noTemplate is where the volume with the name of the workflow leads to if it has
// folders. Who names it in a step with the socket of the daemon would find only what was
// cloned, or change it for all: that fails, and the error of the daemon has this.
const noTemplate = "/steps-of-this-workflow-have-folders-of-their-own-use-docker-run---volumes-from"

// folder is such an overlay, a volume of the local driver.
type folder struct {
	name     string // of the volume
	template string // the volume below

	mu      sync.Mutex
	options string // those of the mount, "" until its layer is made
}

// folders are those of the steps at work, by the UUID of the step.
type folders struct {
	of sync.Map
	// slow replaces folderSlow when set; only tests do.
	slow time.Duration
	// emptying is held while the empty image is made: each time leaves another.
	emptying sync.Mutex
}

func (f *folder) layer() string  { return f.name + "_layer" }
func (f *folder) holder() string { return f.name + "_holder" }

func ownFolder(step *backend_types.Step) string { return toContainerName(step) + "_folder" }

const checkoutSuffix = "_checkout"

func templateOf(conf *backend_types.Config) string   { return conf.Volume + checkoutSuffix }
func sharedFolder(conf *backend_types.Config) string { return conf.Volume + "_shared" }

// inFolders tells whether the workflow has a step with a folder of its own.
func inFolders(conf *backend_types.Config) bool {
	for _, stage := range conf.Stages {
		for _, step := range stage.Steps {
			if step.InputsDeclared {
				return true
			}
		}
	}
	return false
}

// giveFolders has the steps after the checkout work in folders, which are made as the
// first step of each starts, and those of the checkout in the template.
func (e *docker) giveFolders(ctx context.Context, conf *backend_types.Config) error {
	template := templateOf(conf)
	shared := &folder{name: sharedFolder(conf), template: template}
	for _, opts := range []client.VolumeCreateOptions{
		{Name: template},
		{Name: conf.Volume, DriverOpts: map[string]string{"type": "none", "o": "bind", "device": noTemplate}},
	} {
		opts.Driver, opts.Labels = volumeDriver, shared.labels()
		if _, err := e.createVolume(ctx, opts); err != nil {
			return err
		}
	}
	for _, stage := range conf.Stages {
		for _, step := range stage.Steps {
			f, options := shared, ":nocopy" // else the daemon looks through all of it at the first start
			switch {
			case step.Type == backend_types.StepTypeClone, step.Checkout:
				f, options = &folder{name: template}, ""
			case step.InputsDeclared:
				f = &folder{name: ownFolder(step), template: template}
			}
			for i, v := range step.Volumes {
				if at, ok := strings.CutPrefix(v, conf.Volume+":"); ok {
					step.Volumes[i] = f.name + ":" + at + options
				}
			}
			if f.template != "" {
				e.folders.of.Store(step.UUID, f)
			}
		}
	}
	return nil
}

// makeFolder makes the folder of a step, if it has one that is not made.
func (e *docker) makeFolder(ctx context.Context, step *backend_types.Step) error {
	is, ok := e.folders.of.Load(step.UUID)
	if !ok {
		return nil
	}
	f, _ := is.(*folder)
	defer time.AfterFunc(cmp.Or(e.folders.slow, folderSlow), func() {
		log.Warn().Str("step", step.Name).Str("volume", f.name).Msgf("the Docker daemon takes long to make the folder of a step: it may take %s", folderEnd)
		delivery.Tell(ctx, fmt.Sprintf("the Docker daemon takes long to make it: the step waits for it, %s at most", folderEnd))
	}).Stop()
	if err := e.makeFolderIn(ctx, f, folderEnd); err != nil {
		return fmt.Errorf("the folder of the step could not be made: %w", err)
	}
	return nil
}

func (e *docker) makeFolderIn(ctx context.Context, f *folder, limit time.Duration) error {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("the Docker daemon took longer than %s", limit))
	defer cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	err := ctx.Err() // another step may have waited for the daemon
	if err == nil && f.options == "" {
		err = e.makeLayer(ctx, f)
	} else if err == nil {
		err = e.hold(ctx, f) // it is there, unless who tidies up the machine removed it
	}
	if err == nil {
		// Again for each step: if the volume is gone the daemon would make a plain one
		// for the container, with nothing in it.
		_, err = e.createVolume(ctx, client.VolumeCreateOptions{
			Name: f.name, Driver: volumeDriver, Labels: f.labels(),
			DriverOpts: map[string]string{"type": "overlay", "device": "overlay", "o": f.options},
		})
	}
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// labels name the workflow, as they do on a volume without folders.
func (f *folder) labels() map[string]string {
	return map[string]string{labelWorkspace: strings.TrimSuffix(f.template, checkoutSuffix)}
}

// hold makes the container that holds the template and the layer of a folder: the daemon
// does not know that the overlay needs them, and would remove them if asked to, also below
// a step at work.
func (e *docker) hold(ctx context.Context, f *folder) error {
	return e.createEmpty(ctx, f.holder(), f.labels(), f.template+":"+heldTemplate+":ro,nocopy", f.layer()+":"+heldLayer+":nocopy")
}

// makeLayer makes the volume that takes what is written in a folder.
func (e *docker) makeLayer(ctx context.Context, f *folder) error {
	template, err := e.client.VolumeInspect(ctx, f.template, client.VolumeInspectOptions{})
	if err != nil {
		return err
	}
	layer, err := e.createVolume(ctx, client.VolumeCreateOptions{Name: f.layer(), Driver: volumeDriver, Labels: f.labels()})
	if err != nil {
		return err
	}
	if err := e.hold(ctx, f); err != nil {
		return err
	}
	root, err := e.rootOf(ctx, f.holder(), heldTemplate)
	if err != nil {
		return err
	}
	// the root of the folder is that of the layer above
	var dirs bytes.Buffer
	archive := tar.NewWriter(&dirs)
	for _, dir := range []*tar.Header{
		{Typeflag: tar.TypeDir, Name: "upper", Mode: root.Mode, Uid: root.Uid, Gid: root.Gid, ModTime: root.ModTime},
		{Typeflag: tar.TypeDir, Name: "work", Mode: 0o700},
	} {
		if err := archive.WriteHeader(dir); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if _, err := e.client.CopyToContainer(ctx, f.holder(), client.CopyToContainerOptions{DestinationPath: heldLayer, Content: &dirs}); err != nil {
		return err
	}
	// With redirect_dir a directory of the template can be renamed. With metacopy a chown
	// or chmod does not copy the content: else it is copied and synced file by file, and a
	// chown -R of a big checkout takes minutes.
	f.options = fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s,redirect_dir=on,metacopy=on",
		template.Volume.Mountpoint, path.Join(layer, "upper"), path.Join(layer, "work"))
	return nil
}

// rootOf gives the owner and mode of a directory of a container.
func (e *docker) rootOf(ctx context.Context, name, dir string) (*tar.Header, error) {
	res, err := e.client.CopyFromContainer(ctx, name, client.CopyFromContainerOptions{SourcePath: dir + "/."})
	if err != nil {
		return nil, err
	}
	defer res.Content.Close() // of the files in it nothing is read
	return tar.NewReader(res.Content).Next()
}

// createEmpty creates a container that has nothing but volumes, and never starts.
func (e *docker) createEmpty(ctx context.Context, name string, labels map[string]string, volumes ...string) error {
	opts := client.ContainerCreateOptions{
		Name:       name,
		Config:     &container.Config{Image: emptyImage, Entrypoint: []string{"none"}, Labels: labels},
		HostConfig: &container.HostConfig{Binds: volumes, NetworkMode: network.NetworkNone},
	}
	create := func() error {
		_, err := e.createContainer(ctx, opts)
		if errdefs.IsConflict(err) {
			return nil // it is there
		}
		return err
	}
	if err := create(); !errdefs.IsNotFound(err) {
		return err
	}
	// no such image: it is made once, and again if it was pruned
	e.folders.emptying.Lock()
	defer e.folders.emptying.Unlock()
	if err := create(); !errdefs.IsNotFound(err) {
		return err // another made it meanwhile
	}
	res, err := e.client.ImageImport(ctx, client.ImageImportSource{Source: bytes.NewReader(make([]byte, tarEnd)), SourceName: "-"}, emptyImage, client.ImageImportOptions{})
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, res)
	_ = res.Close()
	if err != nil {
		return err
	}
	return create()
}

// createVolume creates a volume, and gives where the daemon has it.
func (e *docker) createVolume(ctx context.Context, opts client.VolumeCreateOptions) (at string, err error) {
	err = unbroken(ctx, func(ctx context.Context) error {
		res, err := e.client.VolumeCreate(ctx, opts)
		at = res.Volume.Mountpoint
		return err
	})
	return at, err
}

// unbroken has the daemon create something. Canceled meanwhile it waits for the daemon,
// which goes on and would leave behind what nobody removes.
func unbroken(ctx context.Context, create func(context.Context) error) error {
	creating, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	defer context.AfterFunc(ctx, func() {
		select {
		case <-time.After(placeEnd):
			cancel(context.Cause(ctx))
		case <-creating.Done():
		}
	})()
	if err := create(creating); err != nil {
		return err
	}
	return ctx.Err()
}

// removeFolder removes a folder and all that was made for it, once the containers of its
// steps are gone. While another container has it still, all of it stays.
func (e *docker) removeFolder(ctx context.Context, name string) error {
	f := folder{name: name}
	if err := e.removeVolume(ctx, f.name); err != nil {
		if users := e.usersOf(ctx, f.name); len(users) > 0 {
			return fmt.Errorf("the container %s uses it", strings.Join(users, ", "))
		}
		return err
	}
	if _, err := e.client.ContainerRemove(ctx, f.holder(), removeOpts); err != nil && !isErrContainerNotFoundOrNotRunning(err) {
		return fmt.Errorf("could not remove container '%s': %w", f.holder(), err)
	}
	return e.removeVolume(ctx, f.layer())
}

// usersOf are the names of the containers that have the volume, none if the daemon does
// not tell.
func (e *docker) usersOf(ctx context.Context, volume string) (names []string) {
	res, err := e.client.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("volume", volume)})
	if err != nil {
		return nil
	}
	for _, c := range res.Items {
		if len(c.Names) > 0 {
			names = append(names, strings.TrimPrefix(c.Names[0], "/"))
		}
	}
	return names
}

// removeOwnFolder removes the folder of a step. What it left running keeps it until the
// end of the workflow.
func (e *docker) removeOwnFolder(ctx context.Context, step *backend_types.Step) {
	err := e.removeFolder(ctx, ownFolder(step))
	if err == nil {
		return
	}
	log.Warn().Err(err).Str("step", step.Name).Str("volume", ownFolder(step)).Msg("the folder of a step is not removed")
	delivery.Tell(ctx, fmt.Sprintf("it could not be removed after the step: %s. Have the step remove the containers it starts", snapshot.Text(err.Error())))
}

// Folders implements delivery.Backend: it makes a folder as that of a step, and looks
// whether a container has it.
func (e *docker) Folders(ctx context.Context) error {
	if e.info.OSType != "linux" {
		return &delivery.UnableError{Why: "its containers are of " + e.info.OSType + ", and only those of Linux have overlays"}
	}
	if slices.ContainsFunc(e.info.SecurityOptions, func(option string) bool { return strings.HasPrefix(option, "name=selinux") }) {
		return &delivery.UnableError{Why: "its Docker daemon has SELinux on, which such folders were not tried with"}
	}
	ctx, cancel := context.WithTimeoutCause(ctx, probeEnd, fmt.Errorf("the Docker daemon took longer than %s", probeEnd))
	defer cancel()
	template := "stratim_probe_" + strings.ToLower(ulid.Make().String())
	f := &folder{name: template + "_folder", template: template}
	looker := template + "_looker"
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeEnd)
		defer cancel()
		if _, err := e.client.ContainerRemove(ctx, looker, removeOpts); err != nil && !isErrContainerNotFoundOrNotRunning(err) {
			log.Error().Err(err).Msgf("could not remove container '%s'", looker)
		}
		if err := errors.Join(e.removeFolder(ctx, f.name), e.removeVolume(ctx, template)); err != nil {
			log.Error().Err(err).Msg("could not remove the folder that was tried")
		}
	}()

	if _, err := e.createVolume(ctx, client.VolumeCreateOptions{Name: template, Driver: volumeDriver, Labels: f.labels()}); err != nil {
		return err
	}
	if err := e.makeFolderIn(ctx, f, probeEnd); err != nil {
		return err
	}
	if err := e.createEmpty(ctx, looker, f.labels(), f.name+":"+heldLayer+":nocopy"); err != nil {
		return err
	}
	// it mounts the overlay; to a mere look the daemon answers without a text
	res, err := e.client.CopyFromContainer(ctx, looker, client.CopyFromContainerOptions{SourcePath: heldLayer + "/."})
	switch {
	case err == nil:
		return res.Content.Close()
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case strings.Contains(err.Error(), "failed to mount"):
		return &delivery.UnableError{Why: "its Docker daemon cannot mount the overlays such folders are, as its log tells", Err: err}
	}
	return err
}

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
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

const (
	// How often files are put in the workspace until that is given up.
	placeTries = 3
	// How long the removal of a container may take that files were put in with.
	placeEnd = 30 * time.Second
	// How many directories the daemon is asked for at a time.
	seesAtOnce = 8
	// Of how many it is asked, about 10 ms each, if there is another way.
	seesMost = 16
)

// StartStepWith implements delivery.Backend.
func (e *docker) StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []delivery.File) error {
	return e.startStep(ctx, step, taskUUID, func() error {
		if err := e.place(ctx, step, files); err != nil {
			return &delivery.PlaceError{Err: err}
		}
		return nil
	})
}

// place unpacks the files in the workspace, with a container of its own that has
// nothing but the volume of it and never starts. It is of the step's image, which
// is there already.
func (e *docker) place(ctx context.Context, step *backend_types.Step, files []delivery.File) (err error) {
	workspace := slices.DeleteFunc(slices.Clone(step.Volumes), func(volume string) bool {
		parts, err := splitVolumeParts(volume)
		return err != nil || len(parts) < minVolumeComponents || parts[1] != step.WorkspaceBase
	})
	if len(workspace) == 0 {
		return errors.New("the step has no volume for its workspace")
	}
	base := strings.ReplaceAll(step.WorkspaceBase, `\`, "/")
	// this is there only once the step runs
	for _, memory := range step.Tmpfs {
		memory, _, _ = strings.Cut(memory, ":")
		for _, f := range files {
			if strings.HasPrefix(path.Join(base, f.Path), strings.TrimSuffix(path.Clean(memory), "/")+"/") {
				return fmt.Errorf("%s would not be there for the step, which has a tmpfs at %s", snapshot.Text(f.Path), memory)
			}
		}
	}
	name := toContainerName(step) + "_files"
	if _, err := e.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: step.Image, Entrypoint: []string{"true"}, Labels: map[string]string{"wp_uuid": step.UUID, "wp_step": step.Name},
		},
		HostConfig: &container.HostConfig{Binds: workspace[:1], NetworkMode: network.NetworkNone},
	}); err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), placeEnd)
		defer cancel()
		// left behind it would keep the volume of the workflow
		if _, rmErr := e.client.ContainerRemove(ctx, name, removeOpts); rmErr != nil && !isErrContainerNotFoundOrNotRunning(rmErr) {
			log.Error().Err(rmErr).Msgf("could not remove container '%s'", name)
		}
	}()

	// what does not get in the workspace is in this container, or a volume of it
	toAsk := onePerDirectory(step, base, files)
	var before map[string]bool
	if len(toAsk) > seesMost {
		if before, err = e.onlyWorkspace(ctx, step, name, base); err != nil {
			return err
		}
	}
	now := time.Now().Truncate(time.Second)
	if err := e.unpack(ctx, name, base, files, now); err != nil {
		return err
	}
	if before == nil {
		return e.sees(ctx, step, base, toAsk, now)
	}
	after, err := e.besides(ctx, name, base)
	if err != nil {
		return err
	}
	for path := range after {
		if !before[path] {
			return fmt.Errorf("a directory on the way to a file is a link out of the workspace, to %s", snapshot.Text(path))
		}
	}
	return nil
}

// onePerDirectory leaves out files that are where another is: those of a directory
// are all in the same place, but one that has a volume of its own in the step.
func onePerDirectory(step *backend_types.Step, base string, files []delivery.File) (some []delivery.File) {
	mounted, seen := toVol(step.Volumes), make(map[string]bool)
	for _, f := range files {
		dir := path.Dir(f.Path)
		if _, alone := mounted[path.Join(base, f.Path)]; !seen[dir] || alone {
			some = append(some, f)
		}
		seen[dir] = true
	}
	return some
}

// sees checks that the step finds the files. It does not if a directory on the way
// is a link to where only the container they were put in with had them, or has a
// volume of its own in the step.
func (e *docker) sees(ctx context.Context, step *backend_types.Step, base string, files []delivery.File, made time.Time) error {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(seesAtOnce)
	for _, f := range files {
		group.Go(func() error {
			stat, err := e.client.ContainerStatPath(ctx, toContainerName(step), client.ContainerStatPathOptions{Path: path.Join(base, f.Path)})
			if err != nil && !errdefs.IsNotFound(err) {
				return err
			}
			if err != nil || stat.Stat.Size != f.Size || !stat.Stat.Mtime.Equal(made) {
				return fmt.Errorf("%s is not there for the step: a directory on the way is a link out of the workspace, or a volume", snapshot.Text(f.Path))
			}
			return nil
		})
	}
	return group.Wait()
}

// onlyWorkspace gives what changed in the container itself so far, if all else that
// is put in it is in the workspace, and the step has nothing over that. It gives nil
// if a file may be lost in a volume.
func (e *docker) onlyWorkspace(ctx context.Context, step *backend_types.Step, name, base string) (map[string]bool, error) {
	for at := range toVol(step.Volumes) {
		if at = path.Clean(at); at != path.Clean(base) && strings.HasPrefix(at, strings.TrimSuffix(base, "/")+"/") {
			return nil, nil
		}
	}
	info, err := e.client.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil {
		return nil, err
	}
	if len(info.Container.Mounts) != 1 {
		return nil, nil
	}
	return e.besides(ctx, name, base)
}

// besides are the paths that changed in the container itself, which are in none of
// its volumes. The way to the base is left out.
func (e *docker) besides(ctx context.Context, name, base string) (map[string]bool, error) {
	diff, err := e.client.ContainerDiff(ctx, name, client.ContainerDiffOptions{})
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool)
	for _, change := range diff.Changes {
		if !strings.HasPrefix(strings.TrimSuffix(base, "/")+"/", strings.TrimSuffix(change.Path, "/")+"/") {
			paths[change.Path] = true
		}
	}
	return paths, nil
}

// unpack has the daemon unpack the files in the base. Each try unpacks them all,
// over what one before left.
func (e *docker) unpack(ctx context.Context, name, base string, files []delivery.File, made time.Time) error {
	wait := backoff.NewExponentialBackOff()
	wait.InitialInterval = 500 * time.Millisecond //nolint:mnd
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		r, w := io.Pipe()
		written := make(chan struct{})
		go func() {
			defer close(written)
			_ = w.CloseWithError(delivery.WriteTar(w, files, made))
		}()
		_, err := e.client.CopyToContainer(ctx, name, client.CopyToContainerOptions{DestinationPath: base, Content: r})
		_ = r.Close()
		<-written // the files are not read any more
		return struct{}{}, err
	}, backoff.WithMaxTries(placeTries), backoff.WithBackOff(wait))
	if last := backoff.AsRetryError(err); last != nil && last.LastErr != nil && ctx.Err() == nil {
		return last.LastErr
	}
	return err
}

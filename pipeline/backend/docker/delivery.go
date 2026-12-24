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
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	// How long the container files are put in with may take to be created, and to
	// be removed.
	placeEnd = 30 * time.Second
	// How many files the daemon is asked for at a time.
	seesAtOnce = 8
	// Where files are, in the base of the workspace, until all of them are there.
	// The daemon has no way to remove it: an empty file of that name is left.
	stagedAt = ".stratim-inputs"
)

// StartStepWith implements delivery.Backend.
func (e *docker) StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []delivery.File, placed func()) error {
	return e.startStep(ctx, step, taskUUID, func() error {
		if err := e.place(ctx, step, files); err != nil {
			return &delivery.PlaceError{Err: err}
		}
		placed()
		return nil
	})
}

// workspaces are the volumes files were put in, by their names.
type workspaces struct {
	mu sync.Mutex
	by map[string]*workspace
}

// workspace is one of them. Files are put in it for one step at a time.
type workspace struct {
	turn   chan struct{}
	placed map[string]placement // by the path
	last   time.Time
}

// placement is a file as it was put in a workspace.
type placement struct {
	delivery.File
	uid  int
	made time.Time
}

func (w *workspaces) of(volume string) *workspace {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.by == nil {
		w.by = make(map[string]*workspace)
	}
	if w.by[volume] == nil {
		w.by[volume] = &workspace{turn: make(chan struct{}, 1), placed: make(map[string]placement)}
	}
	return w.by[volume]
}

func (w *workspaces) forget(volume string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.by, volume)
}

// now is a time no file in the workspace was put there at.
func (w *workspace) now() time.Time {
	now := time.Now().Truncate(time.Second)
	if !now.After(w.last) {
		now = w.last.Add(time.Second)
	}
	w.last = now
	return now
}

// placer puts files in a workspace.
type placer struct {
	*docker
	*workspace
	step *backend_types.Step
	// with is the container they are put in with: it has nothing but the volume of
	// the workspace, at the base, and never starts.
	with, base string
}

func helperName(step *backend_types.Step) string { return toContainerName(step) + "_files" }

// removeHelper removes the container files are put in with. Left behind it would
// keep the volume of the workflow.
func (e *docker) removeHelper(ctx context.Context, step *backend_types.Step) error {
	if len(step.Inputs) == 0 {
		return nil // it never had one
	}
	_, err := e.client.ContainerRemove(ctx, helperName(step), removeOpts)
	if err != nil && !isErrContainerNotFoundOrNotRunning(err) {
		return fmt.Errorf("could not remove container '%s': %w", helperName(step), err)
	}
	return nil
}

// place puts the files in the workspace, each at once and whole: other steps may be
// at work there.
func (e *docker) place(ctx context.Context, step *backend_types.Step, files []delivery.File) error {
	volume := ""
	for _, v := range step.Volumes {
		if parts, err := splitVolumeParts(v); err == nil && len(parts) >= minVolumeComponents && parts[1] == step.WorkspaceBase {
			volume = v
			break
		}
	}
	if volume == "" {
		return errors.New("the step has no volume for its workspace")
	}
	p := placer{
		docker: e, workspace: e.workspaces.of(strings.TrimSuffix(volume, ":"+step.WorkspaceBase)), step: step,
		with: helperName(step), base: strings.ReplaceAll(step.WorkspaceBase, `\`, "/"),
	}
	select {
	case p.turn <- struct{}{}:
		defer func() { <-p.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}

	return p.put(ctx, volume, files)
}

// createContainer creates a container. Canceled meanwhile it waits for the daemon, which
// goes on and would leave one behind that nobody removes.
func (e *docker) createContainer(ctx context.Context, opts client.ContainerCreateOptions) error {
	creating, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	defer context.AfterFunc(ctx, func() {
		select {
		case <-time.After(placeEnd):
			cancel(context.Cause(ctx))
		case <-creating.Done():
		}
	})()
	if _, err := e.client.ContainerCreate(creating, opts); err != nil {
		return err
	}
	return ctx.Err()
}

// within tells that a path is in a directory.
func within(name, dir string) bool {
	return strings.HasPrefix(name, strings.TrimSuffix(path.Clean(strings.ReplaceAll(dir, `\`, "/")), "/")+"/")
}

// hidden tells of a file that a tmpfs of the step in the workspace would hide. It is
// there only once the step runs, so neither the daemon nor the look at the files knows of
// it.
func (p *placer) hidden(ctx context.Context, files []delivery.File) error {
	real := make(map[string]string)
	for _, memory := range p.step.Tmpfs {
		at, _, _ := strings.Cut(memory, ":")
		at = path.Clean(strings.ReplaceAll(at, `\`, "/"))
		in := at
		if !within(p.base+"/", at) {
			if !within(at, p.base) {
				continue // a link that leads there leads out of the workspace
			}
			var err error
			if in, err = p.follow(ctx, at, real); err != nil {
				return err
			}
		}
		for _, f := range files {
			dir, err := p.follow(ctx, path.Join(p.base, path.Dir(f.Path)), real)
			if err != nil {
				return err
			}
			if name := path.Join(dir, path.Base(f.Path)); name == in || within(name, in) {
				return f.Refused("it would not be there for the step, which has a tmpfs at "+at, delivery.OtherPath)
			}
		}
	}
	return nil
}

// follow gives a path of the container of the step without the links on the way, and
// keeps those it found.
func (p *placer) follow(ctx context.Context, name string, real map[string]string) (string, error) {
	if at, known := real[name]; known {
		return at, nil
	}
	parent := path.Dir(name)
	if parent == name || parent == "." {
		return name, nil
	}
	at, err := p.follow(ctx, parent, real)
	if err != nil {
		return "", err
	}
	at = path.Join(at, path.Base(name))
	stat, _, err := p.look(ctx, at) // if it is not there, nor is what is in it
	if err != nil {
		return "", fmt.Errorf("the Docker daemon does not tell of %s: %w", snapshot.Text(at), err)
	}
	if stat.LinkTarget != "" {
		at = path.Clean(strings.ReplaceAll(stat.LinkTarget, `\`, "/")) // where it leads in the end
	}
	real[name] = at
	return at, nil
}

func (p *placer) put(ctx context.Context, volume string, files []delivery.File) error {
	if err := p.hidden(ctx, files); err != nil {
		return err
	}
	uid, known, err := p.user(ctx)
	if err != nil {
		return fmt.Errorf("the Docker daemon does not tell of the user of the step: %w", err)
	}
	all, err := p.placements(ctx, files, uid, known)
	if err != nil {
		return err
	}
	var missing []placement
	now := p.now()
	for i := range all {
		if all[i].made.IsZero() {
			all[i].made = now
			missing = append(missing, all[i])
		}
	}
	if len(missing) == 0 {
		return nil
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), placeEnd)
		defer cancel()
		if err := p.removeHelper(ctx, p.step); err != nil {
			log.Error().Err(err).Msg("files of inputs")
		}
	}()
	if err := p.createContainer(ctx, client.ContainerCreateOptions{
		Name: p.with,
		Config: &container.Config{
			// the image is there already
			Image: p.step.Image, Entrypoint: []string{"true"}, Labels: map[string]string{"wp_uuid": p.step.UUID, "wp_step": p.step.Name},
		},
		HostConfig: &container.HostConfig{Binds: []string{volume}, NetworkMode: network.NetworkNone},
	}); err != nil {
		return fmt.Errorf("the Docker daemon could not make the container to put them there with: %w", err)
	}
	if err := p.unpack(ctx, missing, uid); err != nil {
		return p.explain(ctx, missing, err)
	}
	if err := p.sees(ctx, missing); err != nil {
		return err
	}
	for _, f := range missing {
		f.Open = nil // it holds the file the content is in
		p.placed[f.Path] = f
	}
	return nil
}

// explain gives why the daemon could not unpack the files, with the one it is about if
// that is known, and what to do.
func (p *placer) explain(ctx context.Context, files []placement, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	text := err.Error()
	of := files
	if i := p.told(files, text); i >= 0 {
		of = files[i : i+1]
	}
	switch {
	case strings.Contains(text, crossDevice):
		return of[0].Refused(lostWhy, delivery.OtherPath)
	case strings.Contains(text, readOnly), strings.Contains(text, busy):
		return of[0].Refused("the Docker daemon could not put it there: "+text, delivery.OtherPath)
	case strings.Contains(text, overDirectory):
		for _, f := range files {
			if strings.Contains(text, p.inRoot(f.Path)+`" with`) {
				return f.Refused("a directory is there", delivery.OtherPath)
			}
		}
	}
	for _, f := range of {
		for dir := path.Dir(f.Path); dir != "."; dir = path.Dir(dir) {
			at := path.Join(p.base, dir)
			stat, there, err := p.look(ctx, at)
			if err != nil || !there {
				continue // which is no harm
			}
			is := " is a file"
			if stat.LinkTarget != "" {
				is = " is a link to a file"
				if stat, there, err = p.look(ctx, stat.LinkTarget); err != nil {
					continue
				}
				if !there {
					return f.Refused(snapshot.Text(dir)+" is a link to a place that is not there", delivery.OtherPath)
				}
			}
			if !stat.Mode.IsDir() {
				return f.Refused(snapshot.Text(dir)+is+", and has to be a directory", delivery.OtherPath)
			}
		}
	}
	return of[0].Refused("the Docker daemon could not put it there: "+text, "look at the disk and the daemon of the agent")
}

// told is the file the daemon tells of, by where it was staged, its place, or a directory
// on the way; -1 if it tells of none.
func (p *placer) told(files []placement, text string) int {
	if at := stagedFile.FindStringSubmatch(text); at != nil {
		if i, err := strconv.Atoi(at[1]); err == nil && i < len(files) {
			return i
		}
	}
	at, longest := -1, 0
	for i, f := range files {
		for name := f.Path; name != "." && len(name) > longest; name = path.Dir(name) {
			_, after, tells := strings.Cut(text, p.inRoot(name))
			if tells && (after == "" || strings.ContainsAny(after[:1], `: "`)) {
				at, longest = i, len(name)
			}
		}
	}
	return at
}

// placements are the files as they are to be, those with a time that are there, as
// put there before.
func (p *placer) placements(ctx context.Context, files []delivery.File, uid int, known bool) ([]placement, error) {
	all := make([]placement, len(files))
	var were []placement // they may be there still
	for i, f := range files {
		before, again := p.placed[f.Path]
		if again = again && before.Sum == f.Sum && f.Sum != ""; again {
			f.Mode |= before.Mode // who may run it still may
		}
		all[i] = placement{File: f, uid: uid}
		switch {
		case again && uid == 0:
			all[i].uid = before.uid // root reads it anyway
		case !known, again && before.uid != uid && before.uid != 0:
			// steps of two users need it, or the one is not known
			all[i].Mode |= f.Mode>>3&0o050 | f.Mode>>6&0o005 //nolint:mnd // what the owner may
		}
		if again && before.Mode == all[i].Mode && (before.uid == all[i].uid || forAll(before.Mode)) {
			were = append(were, before)
		}
	}
	there, err := p.kept(ctx, were)
	if err != nil {
		return nil, err
	}
	for i, f := range all {
		if there[f.Path] {
			before := p.placed[f.Path]
			all[i].uid, all[i].made = before.uid, before.made
		}
	}
	return all, nil
}

// forAll tells that all users may do with a file what its owner may, but write.
func forAll(mode fs.FileMode) bool { return mode>>6&0o5&^mode == 0 }

// user is the number of the user the step runs as, 0 if it is not known.
func (p *placer) user(ctx context.Context) (uid int, known bool, err error) {
	info, err := p.client.ContainerInspect(ctx, toContainerName(p.step), client.ContainerInspectOptions{})
	if err != nil {
		return 0, false, err
	}
	var name string
	if info.Container.Config != nil {
		name, _, _ = strings.Cut(info.Container.Config.User, ":") // that of the image, if the step has none
	}
	if name == "" || name == "root" {
		return 0, true, nil
	}
	if uid, err := strconv.Atoi(name); err == nil {
		return uid, true, nil
	}
	users, err := p.client.CopyFromContainer(ctx, toContainerName(p.step), client.CopyFromContainerOptions{SourcePath: "/etc/passwd"})
	if errdefs.IsNotFound(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer users.Content.Close()
	archive := tar.NewReader(users.Content)
	if _, err := archive.Next(); err != nil {
		return 0, false, err
	}
	for lines := bufio.NewScanner(archive); lines.Scan(); {
		if fields := strings.Split(lines.Text(), ":"); len(fields) > 2 && fields[0] == name { // name:password:number
			uid, err := strconv.Atoi(fields[2])
			return uid, err == nil, nil
		}
	}
	return 0, false, nil
}

// look tells of a path of the container of the step, and whether it is there. That a file is
// where a directory on the way would be the daemon gives as an error without a reason.
func (p *placer) look(ctx context.Context, name string) (stat container.PathStat, there bool, err error) {
	is, err := p.client.ContainerStatPath(ctx, toContainerName(p.step), client.ContainerStatPathOptions{Path: name})
	if err == nil {
		return is.Stat, true, nil
	}
	if errdefs.IsNotFound(err) {
		return stat, false, nil
	}
	parent := path.Dir(name)
	if parent == name || parent == "." || ctx.Err() != nil {
		return stat, false, err
	}
	in, there, inErr := p.look(ctx, parent)
	if inErr == nil && there && in.LinkTarget != "" {
		is, inErr = p.client.ContainerStatPath(ctx, toContainerName(p.step), client.ContainerStatPathOptions{Path: in.LinkTarget})
		in = is.Stat
	}
	if inErr == nil && (!there || !in.Mode.IsDir()) {
		return stat, false, nil
	}
	return stat, false, err
}

// notThere tells that the daemon found nothing at a path: also if a file is where a
// directory on the way would be. Of a look it gives no reason, see there.
func notThere(err error) bool {
	return errdefs.IsNotFound(err) || err != nil && strings.Contains(err.Error(), notDirectory)
}

// found tells whether the step finds a file at the place, and whether it is as it was put
// there.
func (p *placer) found(ctx context.Context, f placement) (there, same bool, err error) {
	stat, there, err := p.look(ctx, path.Join(p.base, f.Path))
	if err != nil {
		return false, false, fmt.Errorf("the Docker daemon does not tell of %s: %w", snapshot.Text(f.Path), err)
	}
	return there, stat.Size == f.Size && stat.Mtime.Equal(f.made), nil
}

// lostWhy is why a step would not find a file.
const lostWhy = "it is not there for the step, as a directory on the way is a link out of the workspace, or a volume"

// changedWhy is why a file is another one right after it was put there.
const changedWhy = "another step is changing it"

// sample is how many directories are looked at after the daemon put the files there:
// it did so as the step sees them.
const sample = 8

// sees checks that the step finds the files, one of each of so many directories.
func (p *placer) sees(ctx context.Context, files []placement) error {
	seen := make(map[string]bool)
	lost := make([]error, len(files))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(seesAtOnce)
	for i, f := range files {
		dir := path.Dir(f.Path)
		if seen[dir] || len(seen) == sample {
			continue
		}
		seen[dir] = true
		group.Go(func() error {
			there, same, err := p.found(ctx, f)
			switch {
			case err != nil:
			case !there:
				lost[i] = f.Refused(lostWhy, delivery.OtherPath)
			case !same:
				lost[i] = f.Refused(changedWhy, "have the two run one after the other, or give the input a `path` of its own")
			}
			return err
		})
	}
	// they were put there in this order, so the first is the one it is about
	return cmp.Or(group.Wait(), cmp.Or(lost...))
}

// unpack has the daemon unpack the files beside their places, and then put each in its
// place, as another link to it. That it does in the container of the step, with all its
// volumes: where the way leads out of that of the workspace, the link fails.
func (p *placer) unpack(ctx context.Context, files []placement, uid int) error {
	dirs, err := p.newDirectories(ctx, files, uid)
	if err != nil {
		return err
	}
	// whatever comes, so that a disk that is full does not stay so
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), placeEnd)
		defer cancel()
		if err := p.copy(ctx, p.with, true, func(w *tar.Writer) error {
			return w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: p.inRoot(stagedAt), Mode: 0o600})
		}); err != nil {
			log.Warn().Err(err).Str("step", p.step.Name).Msgf("files of inputs are left in %s too", path.Join(p.base, stagedAt))
		}
	}()
	staged := func(i int) string { return path.Join(p.inRoot(stagedAt), strconv.Itoa(i)) }
	if err := p.copy(ctx, p.with, true, func(w *tar.Writer) error {
		if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: p.inRoot(stagedAt), Mode: 0o700}); err != nil {
			return err
		}
		for i, f := range files {
			if err := w.WriteHeader(&tar.Header{
				Typeflag: tar.TypeReg, Name: staged(i), Mode: int64(f.Mode.Perm()), Size: f.Size, ModTime: f.made, Uid: f.uid, Format: tar.FormatPAX,
			}); err != nil {
				return err
			}
			if _, err := io.Copy(w, f.Open()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return p.copy(ctx, toContainerName(p.step), false, func(w *tar.Writer) error {
		for _, dir := range dirs {
			if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: p.inRoot(dir), Mode: 0o755, ModTime: files[0].made, Uid: uid}); err != nil {
				return err
			}
		}
		for i, f := range files {
			if err := w.WriteHeader(&tar.Header{
				Typeflag: tar.TypeLink, Name: p.inRoot(f.Path), Linkname: staged(i), Mode: int64(f.Mode.Perm()), ModTime: f.made, Uid: f.uid, Format: tar.FormatPAX,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// newDirectories are those of the files that are not there, for a step that is not
// root to write in: the daemon makes them for root.
func (p *placer) newDirectories(ctx context.Context, files []placement, uid int) (missing []string, err error) {
	if uid == 0 {
		return nil, nil
	}
	known := map[string]bool{".": true} // whether it is there
	var look func(dir string) error
	look = func(dir string) error {
		if _, looked := known[dir]; looked {
			return nil
		}
		if err := look(path.Dir(dir)); err != nil {
			return err
		}
		if known[path.Dir(dir)] {
			_, there, err := p.look(ctx, path.Join(p.base, dir))
			if err != nil {
				return err
			}
			known[dir] = there
		} else {
			known[dir] = false
		}
		if !known[dir] {
			missing = append(missing, dir)
		}
		return nil
	}
	for _, f := range files {
		if err := look(path.Dir(f.Path)); err != nil {
			return nil, err
		}
	}
	return missing, nil
}

// root is where archives are unpacked: links on the way are followed as the step does
// from there only.
func (p *placer) root() string {
	if len(p.base) > 1 && p.base[1] == ':' {
		return p.base[:2] + "/"
	}
	return "/"
}

// inRoot is a path of the workspace as it is in an archive.
func (p *placer) inRoot(name string) string {
	return strings.TrimPrefix(path.Join(p.base, name), p.root())
}

// What the daemon tells of a place that no other try makes a better one.
const (
	crossDevice   = "invalid cross-device link"
	overDirectory = "cannot overwrite directory"
	readOnly      = "read-only file system"
	busy          = "device or resource busy"
	notDirectory  = "not a directory"
)

// stagedFile is how the daemon tells of a file that it could not put in its place, or
// not unpack.
var stagedFile = regexp.MustCompile(regexp.QuoteMeta(stagedAt) + `/(\d+)\b`)

// copy has the daemon unpack an archive in a container. Each try writes it anew.
func (p *placer) copy(ctx context.Context, with string, overDirectories bool, write func(*tar.Writer) error) error {
	wait := backoff.NewExponentialBackOff()
	wait.InitialInterval = 500 * time.Millisecond //nolint:mnd
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		r, w := io.Pipe()
		written := make(chan struct{})
		go func() {
			defer close(written)
			archive := tar.NewWriter(w)
			err := write(archive)
			if err == nil {
				err = archive.Close()
			}
			_ = w.CloseWithError(err)
		}()
		_, err := p.client.CopyToContainer(ctx, with, client.CopyToContainerOptions{
			DestinationPath: p.root(), Content: r, AllowOverwriteDirWithFile: overDirectories,
		})
		_ = r.Close()
		<-written // the files are not read any more
		if err != nil && (strings.Contains(err.Error(), crossDevice) || strings.Contains(err.Error(), overDirectory)) {
			err = backoff.Permanent(err)
		}
		return struct{}{}, err
	}, backoff.WithMaxTries(placeTries), backoff.WithBackOff(wait))
	if last := backoff.AsRetryError(err); last != nil && last.LastErr != nil && ctx.Err() == nil {
		return last.LastErr
	}
	return err
}

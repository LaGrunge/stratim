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
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

const (
	// How many files are worth reading their directory at once, not each.
	worthDirectory = 4
	// What else may be read with directories for one step: bytes, and entries. One
	// directory takes half of what is left at most.
	besideBytes   = 64 << 20
	besideEntries = 20000
)

// comparing finds which files are in the workspace as they were put there: with the
// same content, mode and owner. The content is read, as a step may change it and leave
// its time.
type comparing struct {
	*placer
	bytes, entries int64 // what else may be read still
	each           []placement

	mu    sync.Mutex
	there map[string]bool // by the path
}

// errTooMuch ends the read of a directory.
var errTooMuch = errors.New("the directory has too much else")

// kept gives the paths of the files that are there as they were put there.
func (p *placer) kept(ctx context.Context, files []placement) (map[string]bool, error) {
	c := &comparing{placer: p, bytes: besideBytes, entries: besideEntries, there: make(map[string]bool)}
	c.directory(ctx, files)
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(seesAtOnce)
	for _, f := range c.each {
		group.Go(func() error { return c.file(ctx, f) })
	}
	return c.there, group.Wait()
}

// directory compares files by the directory they have in common. If it has too much
// else, or cannot be read as steps are at work there, it goes on with those in it; what
// is left is for a request each.
func (c *comparing) directory(ctx context.Context, files []placement) {
	if len(files) < worthDirectory || c.bytes <= 0 || c.entries <= 0 || ctx.Err() != nil {
		c.each = append(c.each, files...)
		return
	}
	dir := commonDirectory(files)
	var in []string
	by := make(map[string][]placement)
	for _, f := range c.read(ctx, dir, files) {
		below, _, deeper := strings.Cut(relative(f.Path, dir), "/")
		if !deeper {
			c.each = append(c.each, f)
			continue
		}
		if by[below] == nil {
			in = append(in, below)
		}
		by[below] = append(by[below], f)
	}
	for _, below := range in {
		c.directory(ctx, by[below])
	}
}

// read compares files with those the daemon gives of the directory, and gives the ones
// it did not find.
func (c *comparing) read(ctx context.Context, dir string, files []placement) (left []placement) {
	// with the dot a link to a directory is that
	res, err := c.client.CopyFromContainer(ctx, toContainerName(c.step), client.CopyFromContainerOptions{SourcePath: path.Join(c.base, dir) + "/."})
	if errdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return files
	}
	defer res.Content.Close()

	wanted := make(map[string]placement, len(files))
	for _, f := range files {
		wanted[f.Path] = f
	}
	bytes, entries := c.bytes/2, c.entries/2 //nolint:mnd // see besideBytes
	archive := tar.NewReader(res.Content)
	for err == nil {
		var h *tar.Header
		if h, err = archive.Next(); err != nil {
			break
		}
		name := path.Join(dir, h.Name)
		f, ours := wanted[name]
		switch {
		case ours && h.Typeflag == tar.TypeLink: // to another name of it, which may be none of ours
		case ours:
			var same bool
			if same, err = f.is(h, archive); err == nil {
				delete(wanted, name)
				c.there[name] = same
			}
		default:
			if h.Size > bytes || entries == 0 {
				err = errTooMuch
				break
			}
			bytes, c.bytes = bytes-h.Size, c.bytes-h.Size
			entries, c.entries = entries-1, c.entries-1
		}
	}
	// They may be behind a link, or the daemon broke off: that is no error it tells.
	for _, f := range files {
		if _, open := wanted[f.Path]; open {
			left = append(left, f)
		}
	}
	return left
}

// file compares one by a request of its own.
func (c *comparing) file(ctx context.Context, f placement) error {
	res, err := c.client.CopyFromContainer(ctx, toContainerName(c.step), client.CopyFromContainerOptions{SourcePath: path.Join(c.base, f.Path)})
	if errdefs.IsNotFound(err) {
		return nil
	}
	same := false
	if err == nil {
		defer res.Content.Close()
		var h *tar.Header
		archive := tar.NewReader(res.Content)
		if h, err = archive.Next(); err == nil {
			same, err = f.is(h, archive)
		}
	}
	if err != nil {
		return fmt.Errorf("the Docker daemon does not give %s: %w", snapshot.Text(f.Path), err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.there[f.Path] = same
	return nil
}

// is tells that what an archive has is the file as it was put there.
func (f placement) is(h *tar.Header, content io.Reader) (bool, error) {
	if h.Typeflag != tar.TypeReg || h.Size != f.Size || h.FileInfo().Mode() != f.Mode.Perm() || h.Uid != f.uid {
		return false, nil
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, content); err != nil {
		return false, err
	}
	return string(sum.Sum(nil)) == f.Sum, nil
}

// relative is a path in a directory of the workspace as seen from there.
func relative(name, dir string) string {
	if dir == "." {
		return name
	}
	return strings.TrimPrefix(name, dir+"/")
}

// commonDirectory is the deepest one all files are in, "." if that is the base.
func commonDirectory(files []placement) string {
	common := path.Dir(files[0].Path)
	for _, f := range files[1:] {
		for common != "." && !strings.HasPrefix(f.Path, common+"/") {
			common = path.Dir(common)
		}
	}
	return common
}

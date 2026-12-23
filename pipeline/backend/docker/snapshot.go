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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// Snapshot implements snapshot.Backend: the files are read out of the stopped
// container, which still has the volume of the workspace.
func (e *docker) Snapshot(ctx context.Context, step *backend_types.Step, _ string, req snapshot.Request) (snapshot.Snapshot, error) {
	return snapshot.Copy(ctx, req, func(ctx context.Context, root snapshot.Root, visit snapshot.Visit) error {
		// a Windows path has the slashes of its base
		r := &rootReader{
			client: e.client, container: toContainerName(step), base: strings.ReplaceAll(step.WorkspaceBase, `\`, "/"), root: root, visit: visit,
		}
		return r.read(ctx)
	})
}

// rootReader reads what is in a root of a container.
type rootReader struct {
	client    client.APIClient
	container string
	base      string
	root      snapshot.Root
	visit     snapshot.Visit
}

func (r *rootReader) read(ctx context.Context) error {
	if there, err := r.plain(ctx); err != nil || !there {
		return err
	}
	links, err := r.archive(ctx, r.root.Path, "")
	if err != nil {
		return err
	}
	// a file with a second name comes with its content only under the first,
	// which no output wanted: asked for alone it has it
	for _, link := range links {
		if _, err := r.archive(ctx, link, link); err != nil {
			return err
		}
	}
	return nil
}

// plain tells whether the root is there, with no symbolic link on the way from
// the base: the daemon would follow it. A link is visited.
func (r *rootReader) plain(ctx context.Context) (bool, error) {
	whole := path.Join(r.root.Dir, r.root.Path)
	if whole == "." {
		return true, nil
	}
	for i := 0; i <= len(whole); i++ {
		if i < len(whole) && whole[i] != '/' {
			continue
		}
		stat, err := r.client.ContainerStatPath(ctx, r.container, client.ContainerStatPathOptions{Path: path.Join(r.base, whole[:i])})
		if errdefs.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if stat.Stat.Mode&fs.ModeSymlink == 0 {
			continue
		}
		at, in := strings.CutPrefix("/"+whole[:i], strings.TrimSuffix("/"+r.root.Dir, "/.")+"/")
		if !in {
			return false, errors.New("the working directory is a symbolic link")
		}
		_, err = r.visit(snapshot.Entry{Path: at, Mode: stat.Stat.Mode})
		return false, err
	}
	return true, nil
}

// archive visits what is in name, relative to the directory of the root. It
// gives the files whose content is under another name that was not taken. With
// only, it visits that file alone.
func (r *rootReader) archive(ctx context.Context, name, only string) (links []string, err error) {
	res, err := r.client.CopyFromContainer(ctx, r.container, client.CopyFromContainerOptions{SourcePath: path.Join(r.base, r.root.Dir, name)})
	if errdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer res.Content.Close()
	content := &counter{r: res.Content}
	archive := tar.NewReader(content)
	for {
		content.n = 0
		header, err := archive.Next()
		switch {
		case errors.Is(err, io.EOF) && content.n >= tarEnd:
			return links, nil
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, tar.ErrHeader):
			// the daemon leaves off where it could not read on
			return nil, snapshot.ErrChanged
		case err != nil:
			return nil, err
		case header.Typeflag == tar.TypeDir:
			continue
		}
		entry := snapshot.Entry{Mode: header.FileInfo().Mode(), Size: header.Size, Content: archive}
		if entry.Path, err = below(name, header.Name); err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeLink {
			if entry.LinkTo, err = below(name, header.Linkname); err != nil {
				return nil, err
			}
		}
		if only != "" && entry.Path != only {
			continue
		}
		again, err := r.visit(entry)
		if err != nil {
			return nil, err
		}
		if again && only == "" {
			links = append(links, entry.Path)
		}
		// what is left of it is not for the count of the end
		if _, err := io.Copy(io.Discard, archive); err != nil {
			return nil, snapshot.ErrChanged
		}
	}
}

// tarEnd is how much an archive ends with after its last file.
const tarEnd = 2 * 512

// below is the path of an entry of the archive of name, whose entries start
// with the last part of it.
func below(name, entry string) (string, error) {
	entry = strings.Trim(entry, "/")
	if slices.Contains(strings.Split(entry, "/"), "..") {
		return "", fmt.Errorf("the archive has %q, which is not in %s", entry, name)
	}
	_, in, _ := strings.Cut(path.Clean(entry), "/")
	return path.Join(name, in), nil
}

// counter counts what was read.
type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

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

package snapshot

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

const mib = 1 << 20

var wide = Limits{StepBytes: 100, FileBytes: 50, Files: 10, PathBytes: 40, PathsBytes: 200, Time: time.Minute}

func testDisk(t *testing.T) *Disk {
	d := NewDisk(t.TempDir(), 1000*mib)
	d.free = func(string) (int64, error) { return minFree + 1000*mib, nil }
	return d
}

func text(path, content string) Entry {
	return Entry{Path: path, Mode: 0o640, Size: int64(len(content)), Content: strings.NewReader(content)}
}

// visits is a backend that has these entries.
func visits(entries ...Entry) ReadRoot {
	return func(_ context.Context, root Root, visit Visit) error {
		for _, e := range entries {
			here := root
			here.Path = e.Path
			if !root.has(here) && !here.has(root) {
				continue
			}
			if _, err := visit(e); err != nil {
				return err
			}
		}
		return nil
	}
}

func outputsOf(globs ...string) []*backend_types.Output {
	var outputs []*backend_types.Output
	for _, g := range globs {
		name, paths, _ := strings.Cut(g, "=")
		outputs = append(outputs, &backend_types.Output{Name: name, Paths: strings.Split(paths, " ")})
	}
	return outputs
}

func take(t *testing.T, disk *Disk, limits Limits, outputs []*backend_types.Output, read ReadRoot) []*Result {
	t.Helper()
	s, err := Copy(t.Context(), Request{Outputs: outputs, Limits: limits, Disk: disk}, read)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, s.Close())
		assert.Zero(t, disk.used, "all room is given back")
		left, err := os.ReadDir(disk.dir)
		assert.NoError(t, err)
		assert.Empty(t, left)
	})
	results, err := s.Read(t.Context())
	require.NoError(t, err)
	return results
}

func paths(r *Result) []string {
	var paths []string
	for _, f := range r.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

func TestCopy(t *testing.T) {
	t.Parallel()
	got := take(t, testDisk(t), wide, outputsOf("debs=build/*.{deb,rpm} !build/x*", "logs=logs", "all=**", "none=other/*"), visits(
		text("build/a.deb", "aaa"), text("build/x.deb", "x"), text("build/sub/c.deb", "c"), text("logs/a/b.log", ""), text("build/b.rpm", "bb"),
	))
	assert.Equal(t, []string{"build/a.deb", "build/b.rpm"}, paths(got[0]))
	assert.Equal(t, []string{"logs/a/b.log"}, paths(got[1]))
	assert.Len(t, got[2].Files, 5)
	assert.Empty(t, got[3].Files)
	for _, r := range got {
		assert.Empty(t, r.Failed)
		for _, f := range r.Files {
			content, err := io.ReadAll(f.Open())
			require.NoError(t, err)
			assert.Len(t, content, int(f.Size))
			sum := sha256.Sum256(content)
			assert.Equal(t, sum[:], f.SHA256)
			assert.Equal(t, fs.FileMode(0o640), f.Mode)
		}
	}
	assert.Same(t, got[0].Files[0], got[2].Files[0], "one copy for two outputs")
}

func TestCopyLeavesOut(t *testing.T) {
	t.Parallel()
	link := func(path string) Entry { return Entry{Path: path, Mode: fs.ModeSymlink | 0o777} }
	got := take(t, testDisk(t), wide, outputsOf("a=a", "way=var/log/*"), visits(
		text("a/ok", "1"), link("a/l1"), link("a/l2"), Entry{Path: "a/pipe", Mode: fs.ModeNamedPipe},
		text("a/\xff", "1"), text("a/new\nline", "1"), text(`a/back\slash`, "1"), text("a/../../up", "1"), text("a/"+strings.Repeat("n", 40), "1"),
		link("var"),
	))
	assert.Equal(t, []string{"a/ok"}, paths(got[0]))
	assert.Equal(t, 2, got[0].Links)
	assert.Equal(t, "a/l1", got[0].FirstLink)
	assert.Equal(t, 6, got[0].Others)
	assert.Empty(t, got[1].Files)
	assert.Equal(t, 1, got[1].Links, "a link on the way to it")
	assert.Equal(t, "var", got[1].FirstLink)
}

// TestCopyLimits: an output over a limit is not kept, the others are.
func TestCopyLimits(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		limits func(*Limits)
		disk   func(*Disk)
		want   string
	}{
		"file":   {func(l *Limits) { l.FileBytes = 5 }, nil, "big/a has 6 B, more than the 5 B a file may have"},
		"step":   {func(l *Limits) { l.StepBytes = 10 }, nil, "the step may keep 10 B at most, and big/b was too much"},
		"files":  {func(l *Limits) { l.Files = 3 }, nil, "the step may keep 3 files at most: pack them into one"},
		"paths":  {func(l *Limits) { l.PathsBytes = 25 }, nil, "too long together"},
		"budget": {nil, func(d *Disk) { d.max = 10 }, "the agent has room for 10 B of files not sent yet, and 9 B are taken"},
		"free":   {nil, func(d *Disk) { d.free = func(string) (int64, error) { return minFree + 5, nil } }, "the disk of the agent has only 2.0 GiB left"},
	} {
		limits, disk := wide, testDisk(t)
		if tt.limits != nil {
			tt.limits(&limits)
		}
		if tt.disk != nil {
			tt.disk(disk)
		}
		got := take(t, disk, limits, outputsOf("small=small", "big=big"), visits(
			text("small/a", "1"), text("big/a", "123456"), text("small/b", "2"), text("big/b", "123456"), text("big/c", "1"), text("small/c", "3"),
		))
		assert.Contains(t, got[1].Failed, tt.want, name)
		assert.Empty(t, got[1].Files, name)
		assert.Empty(t, got[0].Failed, name)
		assert.Len(t, got[0].Files, 3, name)
	}
}

func TestCopyHardLink(t *testing.T) {
	t.Parallel()
	again := make(map[string]bool)
	got := take(t, testDisk(t), wide, outputsOf("a=a"), func(_ context.Context, _ Root, visit Visit) error {
		for _, e := range []Entry{text("a/one", "12"), {Path: "a/two", Mode: 0o600, LinkTo: "a/one"}, {Path: "a/three", Mode: 0o600, LinkTo: "b/x"}, {Path: "b/y", LinkTo: "b/x"}} {
			more, err := visit(e)
			if err != nil {
				return err
			}
			again[e.Path] = more
		}
		return nil
	})
	assert.Equal(t, []string{"a/one", "a/two"}, paths(got[0]))
	assert.Equal(t, got[0].Files[0].SHA256, got[0].Files[1].SHA256)
	assert.Equal(t, map[string]bool{"a/one": false, "a/two": false, "a/three": true, "b/y": false}, again)
}

func TestCopyFails(t *testing.T) {
	t.Parallel()
	short := text("bad/a", "123")
	short.Size = 5
	got := take(t, testDisk(t), wide, outputsOf("good=good", "bad=bad"), visits(text("good/a", "1"), short, text("bad/b", "1")))
	assert.Equal(t, "its files could not be read: bad/a: a file changed while it was read", got[1].Failed)
	assert.Empty(t, got[1].Files)
	assert.Len(t, got[0].Files, 1)

	limits := wide
	limits.Time = 20 * time.Millisecond
	got = take(t, testDisk(t), limits, outputsOf("slow=slow", "quick=quick"), func(ctx context.Context, root Root, _ Visit) error {
		if root.Path == "slow" {
			<-ctx.Done()
			return errors.New("aborted")
		}
		return nil
	})
	assert.Equal(t, "its files could not be read: it took longer than 20ms", got[0].Failed)
}

// TestCopyRoots: a backend is asked only for what is in the workspace, whatever
// the config has.
func TestCopyRoots(t *testing.T) {
	t.Parallel()
	outputs := outputsOf("a=a/b a/b/c a/*.x", "all=**/*.log", "up=../../etc/*", "abs=/etc/passwd", "inner=a/../../etc/x")
	outputs = append(outputs, &backend_types.Output{Name: "dir", Dir: "../..", Paths: []string{"x"}},
		&backend_types.Output{Name: "base", Dir: "src", FromBase: true, Paths: []string{`src/\[x\]/*.deb`}})
	var asked []Root
	got := take(t, testDisk(t), wide, outputs, func(_ context.Context, root Root, _ Visit) error {
		asked = append(asked, root)
		return nil
	})
	assert.Equal(t, []Root{{Dir: ".", Path: "."}, {Dir: ".", Path: "src/[x]", FromBase: true}}, asked)
	for _, i := range []int{2, 3, 4, 5} {
		assert.Equal(t, "a path of it is not in the workspace", got[i].Failed, got[i].Output.Name)
	}
}

func TestDisk(t *testing.T) {
	t.Parallel()
	assert.NoError(t, NewDisk(t.TempDir(), 1).Check())
	assert.Error(t, NewDisk(filepath.Join(t.TempDir(), "none"), 1).Check())
	d := NewDisk(t.TempDir(), 1)
	d.free = func(string) (int64, error) { return 0, errors.ErrUnsupported }
	assert.NoError(t, d.take(1), "free space that is not known is no reason")
	assert.Error(t, d.take(1))
}

func TestBytes(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 3 << 29: "1.5 GiB", 5 << 40: "5.0 TiB", 5 << 50: "5120.0 TiB"} {
		assert.Equal(t, want, Bytes(n))
	}
}

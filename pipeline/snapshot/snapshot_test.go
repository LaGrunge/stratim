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
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

const mib = 1 << 20

var wide = Limits{StepBytes: 100, FileBytes: 50, Files: 10, PathBytes: 40, PathsBytes: 200, Time: time.Minute}

func testDisk(t *testing.T) *Disk {
	d := NewDisk(t.TempDir(), 1000*mib)
	d.stat = func(string) (DiskStat, error) { return DiskStat{Free: minFree + 1000*mib}, nil }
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
	assert.Equal(t, "a/pipe", got[0].FirstOther)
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
		"free":   {nil, func(d *Disk) { d.stat = func(string) (DiskStat, error) { return DiskStat{Free: minFree + 5}, nil } }, "the disk of the agent has only 2.0 GiB left"},
	} {
		limits, disk := wide, testDisk(t)
		if tt.limits != nil {
			tt.limits(&limits)
		}
		if tt.disk != nil {
			tt.disk(disk)
		}
		got := take(t, disk, limits, outputsOf("small=small", "big=big"), visits(
			text("small/a", "1"), text("big/a", "123456"), text("small/b", "2"), text("big/b", "abcdef"), text("big/c", "1"), text("small/c", "3"),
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
	d.stat = func(string) (DiskStat, error) { return DiskStat{}, errors.ErrUnsupported }
	assert.NoError(t, d.take(1, nil, 1), "free space that is not known is no reason")
	assert.Error(t, d.take(1, nil, 1))
}

func TestBytes(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 3 << 29: "1.5 GiB", 5 << 40: "5.0 TiB", 5 << 50: "5120.0 TiB"} {
		assert.Equal(t, want, Bytes(n))
	}
}

// TestCopyCountsContentsOnce: a content counts once against the limit of the
// step, whatever files of whatever outputs have it.
func TestCopyCountsContentsOnce(t *testing.T) {
	t.Parallel()
	limits := wide
	limits.StepBytes = 10
	got := take(t, testDisk(t), limits, outputsOf("all=a", "some=a/x*", "more=b"), visits(
		text("a/x1", "12345678"), text("a/x2", "12345678"), text("a/y", "yy"), text("b/x", "12345678"),
	))
	for _, r := range got {
		assert.Empty(t, r.Failed, r.Output.Name)
	}
	assert.Len(t, got[0].Files, 3)
	assert.Len(t, got[1].Files, 2)
	assert.Equal(t, got[0].Files[0].SHA256, got[2].Files[0].SHA256)

	got = take(t, testDisk(t), limits, outputsOf("a=a", "b=b"), visits(text("a/x", "12345678"), text("b/x", "87654321")))
	assert.Empty(t, got[0].Failed)
	assert.Equal(t, "the step may keep 10 B at most, and b/x was too much", got[1].Failed, "of the same size only")
}

// TestCopyGivesRoomBack: an output that fails has no part in the limit of the
// step, nor in the room of the agent.
func TestCopyGivesRoomBack(t *testing.T) {
	t.Parallel()
	limits, disk := wide, testDisk(t)
	limits.StepBytes, limits.FileBytes = 100*mib, 100*mib
	s, err := Copy(t.Context(), Request{Outputs: outputsOf("first=first", "kept=kept", "last=last"), Limits: limits, Disk: disk}, visits(
		text("first/a", strings.Repeat("a", 5*mib)), text("kept/a", strings.Repeat("k", mib)), text("first/b", strings.Repeat("b", 5*mib)),
		text("last/a", strings.Repeat("l", 5*mib)), text("first/c", strings.Repeat("c", 95*mib)), text("last/b", strings.Repeat("m", 98*mib)), text("kept/b", strings.Repeat("n", mib)),
	))
	require.NoError(t, err)
	defer s.Close()
	results, err := s.Read(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, results[0].Failed)
	assert.NotEmpty(t, results[2].Failed)
	require.Len(t, results[1].Files, 2)
	for i, c := range []string{"k", "n"} {
		read, err := io.ReadAll(results[1].Files[i].Open())
		require.NoError(t, err)
		assert.True(t, string(read) == strings.Repeat(c, mib), "the content of %s is whole", c)
	}
	if runtime.GOOS == "linux" {
		assert.EqualValues(t, 2*mib, disk.used)
	}
}

// TestCopyEndsRoot: nothing more is read once no output wants it.
func TestCopyEndsRoot(t *testing.T) {
	t.Parallel()
	limits := wide
	limits.Files = 3
	seen := 0
	got := take(t, testDisk(t), limits, outputsOf("a=a", "sub=a/sub"), func(_ context.Context, _ Root, visit Visit) error {
		for i := range 1000 {
			seen++
			if _, err := visit(text("a/sub/"+strings.Repeat("x", i%30+1), "1")); err != nil {
				return err
			}
		}
		return nil
	})
	assert.NotEmpty(t, got[0].Failed)
	assert.NotEmpty(t, got[1].Failed)
	assert.Less(t, seen, 6)
}

type noCloser struct{}

func (noCloser) Close() error { return nil }

// TestCopyUnreadable: what cannot be read fails the outputs that want it, not
// the others, and a file nobody wants is not opened.
func TestCopyUnreadable(t *testing.T) {
	t.Parallel()
	denied := func(path string) Entry {
		return Entry{Path: path, Open: func(*Entry) (io.Closer, error) { return nil, fs.ErrPermission }}
	}
	got := take(t, testDisk(t), wide,
		outputsOf("logs=d/*.log", "all=d !d/priv", "secret=d/s*\xff", "deep=d/**/*.x", "gone=d/gone", "braces=d/{a,b}/c"), visits(
			Entry{Path: "d/a.log", Open: func(e *Entry) (io.Closer, error) {
				e.Size, e.Content, e.Mode = 1, strings.NewReader("1"), 0o600
				return noCloser{}, nil
			}},
			denied("d/secret\x1b[1m\xff"), Entry{Path: "d/priv", Mode: fs.ModeDir, Err: fs.ErrPermission},
			Entry{Path: "d/gone", Open: func(*Entry) (io.Closer, error) { return nil, fs.ErrNotExist }},
		))
	assert.Equal(t, []string{"d/a.log"}, paths(got[0]))
	assert.Empty(t, got[1].Failed, "a name that is no text is only left out")
	assert.Equal(t, "d/secret?[1m?", got[1].FirstOther)
	assert.Equal(t, "d/priv could not be read: permission denied", got[3].Failed)
	assert.Empty(t, got[4].Failed)

	got = take(t, testDisk(t), wide, outputsOf("bad=d/b", "good=d/a"), visits(denied("d/b"), text("d/a", "1")))
	assert.Equal(t, "d/b could not be read: permission denied", got[0].Failed)
	assert.Len(t, got[1].Files, 1)
}

func TestReach(t *testing.T) {
	t.Parallel()
	for glob, dirs := range map[string][2][]string{
		"a/*.log":    {{"a", "."}, {"a/b", "b"}},
		"a/**/*.log": {{"a", "a/b", "a/b/c"}, {"b"}},
		"a":          {{"a", "a/b"}, {"b", "ab"}},
		"a/*/c":      {{"a/b", "a/b/c", "a/b/c/d"}, {"a/b/d"}},
	} {
		g := globs{in: []string{glob}}
		for _, dir := range dirs[0] {
			assert.True(t, g.reach(dir), "%s in %s", glob, dir)
		}
		for _, dir := range dirs[1] {
			assert.False(t, g.reach(dir), "%s in %s", glob, dir)
		}
		g.out = []string{"a/b"}
		assert.False(t, g.reach("a/b/c"), glob)
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "a?b?c?ü", Text("a\nb\x1bc\xffü"))
	c := &copied{Limits: wide, results: []*Result{{}}}
	c.fail(0, "x\xff\n")
	assert.Equal(t, "x??", c.results[0].Failed)
}

func TestNoDisk(t *testing.T) {
	t.Parallel()
	reason := errors.New("this agent keeps no files")
	_, err := Copy(t.Context(), Request{Outputs: outputsOf("a=a"), Limits: wide, Disk: NoDisk(reason)}, visits())
	assert.Equal(t, reason, err)
}

func TestDefaultDisk(t *testing.T) {
	t.Parallel()
	d := NewDefaultDisk(t.TempDir(), 1<<60)
	stat, err := diskStat(d.dir)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("the system does not tell")
	}
	require.NoError(t, err)
	assert.Equal(t, stat.Total/4, d.max)
	assert.EqualValues(t, 1, NewDefaultDisk(t.TempDir(), 1).max)

	for name, tt := range map[string]struct {
		stat DiskStat
		want []string
	}{
		"room":   {DiskStat{Free: 5 << 30}, []string{`"free":"5.0 GiB"`}},
		"little": {DiskStat{Free: 1 << 30}, []string{`none are kept while less than 2.0 GiB`}},
		"memory": {DiskStat{Free: 5 << 30, Memory: true}, []string{`the directory is in memory`}},
	} {
		var out bytes.Buffer
		d.stat = func(string) (DiskStat, error) { return tt.stat, nil }
		d.Log(zerolog.New(&out))
		for _, want := range tt.want {
			assert.Contains(t, out.String(), want, name)
		}
		assert.Equal(t, name != "room", strings.Contains(out.String(), `"warn"`), name)
	}
}

// TestExclamationMark: a name may start with one.
func TestExclamationMark(t *testing.T) {
	t.Parallel()
	got := take(t, testDisk(t), wide, outputsOf(`a=\!note/x`, `b=\!note`, `c=\!*/*`), visits(text("!note/x", "1"), text("note/x", "2")))
	for _, r := range got {
		assert.Equal(t, []string{"!note/x"}, paths(r), r.Output.Name)
	}
}

func TestRoom(t *testing.T) {
	disk := NewDisk(t.TempDir(), 100)
	disk.stat = func(string) (DiskStat, error) { return DiskStat{Free: 1 << 40, Total: 1 << 41}, nil }
	room, _, err := disk.Room(60)
	require.NoError(t, err)
	assert.EqualValues(t, 60, disk.Used())
	_, err = room.WriteAt([]byte("there"), 10)
	require.NoError(t, err)

	_, later, err := disk.Room(60)
	require.ErrorContains(t, err, "the agent has room for 100 B")
	assert.True(t, later, "once the other is given back")
	_, later, err = disk.Room(101)
	require.Error(t, err)
	assert.False(t, later, "it never fits")

	require.NoError(t, room.Close())
	assert.Zero(t, disk.Used())
	entries, err := os.ReadDir(disk.dir)
	require.NoError(t, err)
	assert.Empty(t, entries)

	refused := errors.New("this agent keeps no files")
	_, later, err = NoDisk(refused).Room(1)
	assert.ErrorIs(t, err, refused)
	assert.False(t, later)
	assert.ErrorIs(t, NoDisk(refused).Refused(), refused)
	assert.NoError(t, disk.Refused())

	gone := NewDisk(filepath.Join(t.TempDir(), "gone"), 100)
	gone.stat = disk.stat
	_, later, err = gone.Room(1)
	require.Error(t, err)
	assert.False(t, later)
	assert.Zero(t, gone.Used())
}

// What others reserved counts as taken until it is written, and once then.
func TestRoomCountsWhatIsToCome(t *testing.T) {
	const free = 16 * mib
	disk := NewDisk(t.TempDir(), 1<<40)
	var written int64
	disk.stat = func(string) (DiskStat, error) { return DiskStat{Free: minFree + free - written}, nil }
	first, _, err := disk.Room(5 * mib)
	require.NoError(t, err)
	_, later, err := disk.Room(5 * mib)
	require.ErrorContains(t, err, "10.0 MiB are to be written yet")
	assert.True(t, later)

	_, err = first.WriteAt(make([]byte, 5*mib), 0)
	require.NoError(t, err)
	require.NoError(t, first.Sync())
	written = 5 * mib
	second, _, err := disk.Room(3 * mib)
	require.NoError(t, err)
	require.NoError(t, second.Close())
	require.NoError(t, first.Close())
	written = 0
	third, _, err := disk.Room(free / 2)
	require.NoError(t, err)
	require.NoError(t, third.Close())
	assert.Empty(t, disk.files)
}

// Files are copied while room for others is taken and given back.
func TestCopyBesideRooms(t *testing.T) {
	disk := NewDisk(t.TempDir(), 1<<40)
	disk.stat = func(string) (DiskStat, error) { return DiskStat{Free: 1 << 40}, nil }
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 200 {
				room, _, err := disk.Room(1)
				if assert.NoError(t, err) {
					assert.NoError(t, room.Close())
				}
			}
		})
		group.Go(func() {
			for range 200 {
				s, err := Copy(t.Context(), Request{Outputs: outputsOf("a=a"), Limits: wide, Disk: disk}, visits(text("a", "1")))
				if assert.NoError(t, err) {
					assert.NoError(t, s.Close())
				}
			}
		})
	}
	group.Wait()
}

// The digest of an output is made of these lines: it is the same in the server and
// the agent, and may not change.
func TestDigestLine(t *testing.T) {
	assert.Equal(t, "ab 12 755 bin/a b\n", DigestLine("ab", 12, 0o100755, "bin/a b"))
}

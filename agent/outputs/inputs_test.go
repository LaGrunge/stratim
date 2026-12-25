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

//go:build test

package outputs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// inputServer has the files of inputs, and answers by what is set for a call.
type inputServer struct {
	proto.UnimplementedStratimOutputsServer
	t *testing.T

	// inputs are the files of each, by path.
	inputs []map[string]string
	// change changes what the server tells of an input.
	change func(*proto.StepInput)
	// perPage is how many files it tells of at once.
	perPage int
	// links tells to read by links.
	links bool

	waits func(n int) string
	files func(n int) error
	get   func(n int, stream grpc.ServerStreamingServer[proto.InputGetResponse], content []byte) error
	link  func(n int, w http.ResponseWriter, r *http.Request, content []byte) bool

	store string
	mu    sync.Mutex
	calls map[string]int
	from  []int64 // where the reads through the server began
	done  []*proto.InputResult
	lines []string
}

func (f *inputServer) called(what string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[what]++
	return f.calls[what]
}

func (f *inputServer) check(step *proto.OutputStep) {
	assert.Equal(f.t, "test", step.GetStepUuid())
	assert.Equal(f.t, "7", step.GetWorkflowId())
	assert.EqualValues(f.t, 2, step.GetAttempt())
}

func modeOf(name string) fs.FileMode {
	if strings.HasSuffix(name, ".sh") {
		return 0o755
	}
	return 0o644
}

func sumOf(content string) []byte {
	sum := sha256.Sum256([]byte(content))
	return sum[:]
}

func pathsOf(files map[string]string) []string {
	var paths []string
	for name := range files {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths
}

func (f *inputServer) Inputs(_ context.Context, req *proto.InputsRequest) (*proto.InputsResponse, error) {
	f.check(req.GetStep())
	if n := f.called("inputs"); f.waits != nil {
		if waits := f.waits(n); waits != "" {
			return &proto.InputsResponse{WaitsFor: waits}, nil
		}
	}
	resp := &proto.InputsResponse{MaxGets: 2}
	for i, files := range f.inputs {
		in := &proto.StepInput{Input: int32(i), Name: fmt.Sprintf("build/%d", i), State: proto.InputPending, Dir: "src", Pipeline: 3}
		digest := sha256.New()
		for _, name := range pathsOf(files) {
			in.Files++
			in.Size += int64(len(files[name]))
			_, _ = io.WriteString(digest, snapshot.DigestLine(hex.EncodeToString(sumOf(files[name])), int64(len(files[name])), modeOf(name), name))
		}
		in.Digest = hex.EncodeToString(digest.Sum(nil))
		if f.change != nil {
			f.change(in)
		}
		resp.Inputs = append(resp.Inputs, in)
	}
	return resp, nil
}

func (f *inputServer) InputFiles(_ context.Context, req *proto.InputFilesRequest) (*proto.InputFilesResponse, error) {
	f.check(req.GetStep())
	n := f.called("files")
	if f.files != nil {
		if err := f.files(n); err != nil {
			return nil, err
		}
	}
	files, resp := f.inputs[req.GetInput()], new(proto.InputFilesResponse)
	paths := pathsOf(files)
	for i := int(req.GetAfter()); i < len(paths); i++ {
		if len(resp.Files) == max(f.perPage, 1) {
			resp.Next = int64(i)
			break
		}
		content := files[paths[i]]
		file := &proto.InputFile{File: &proto.OutputFile{
			Path: paths[i], Sha256: sumOf(content), Size: int64(len(content)), Mode: int32(modeOf(paths[i])),
		}}
		if f.links {
			file.Link = fmt.Sprintf("%s/%d/%s?signature=hidden-%d", f.store, req.GetInput(), paths[i], n)
		}
		resp.Files = append(resp.Files, file)
	}
	return resp, nil
}

func (f *inputServer) InputGet(req *proto.InputGetRequest, stream grpc.ServerStreamingServer[proto.InputGetResponse]) error {
	f.check(req.GetStep())
	n := f.called("get")
	f.mu.Lock()
	f.from = append(f.from, req.GetOffset())
	f.mu.Unlock()
	content := []byte(f.inputs[req.GetInput()][req.GetPath()])[req.GetOffset():]
	if f.get != nil {
		return f.get(n, stream, content)
	}
	return send(stream, content)
}

func send(stream grpc.ServerStreamingServer[proto.InputGetResponse], content []byte) error {
	for part := range slices.Chunk(content, 64<<10) {
		if err := stream.Send(&proto.InputGetResponse{Data: part}); err != nil {
			return err
		}
	}
	return nil
}

func (f *inputServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := f.called("link")
	input, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	content := []byte(f.inputs[input[0]-'0'][name])
	if f.link != nil && f.link(n, w, r, content) {
		return
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
}

func (f *inputServer) InputsDone(_ context.Context, req *proto.InputsDoneRequest) (*proto.InputsDoneResponse, error) {
	f.check(req.GetStep())
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done = append(f.done, req.GetInputs()...)
	return new(proto.InputsDoneResponse), nil
}

// bring brings the inputs, and gives the files the step started with, by their
// paths: nil if it did not start.
func (f *inputServer) bring(ctx context.Context, start error, change ...func(*Workflow)) (map[string]string, error) {
	t := f.t
	t.Helper()
	f.calls = make(map[string]int)
	lis, srv := bufconn.Listen(1<<20), grpc.NewServer()
	proto.RegisterStratimOutputsServer(srv, f)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	store := httptest.NewServer(f)
	t.Cleanup(store.Close)
	f.store = store.URL
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	keeper := New(t.Context(), conn, "dummy", snapshot.NewDisk(t.TempDir(), 1<<20)) //nolint:contextcheck // the agent goes on
	w := keeper.Workflow(Config{
		Workflow: &rpc.Workflow{ID: "7", Attempt: 2}, StepUUID: func(s *backend_types.Step) string { return s.UUID },
		Line: func(_ *backend_types.Step, line string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.lines = append(f.lines, line)
		},
		Flush: func(context.Context) {},
	})
	for _, c := range change {
		c(w)
	}
	step := &backend_types.Step{Name: "test", UUID: "test"}
	for i, files := range f.inputs {
		in := &backend_types.Input{Step: "build", Output: fmt.Sprint(i)}
		if files != nil {
			in.Workflow = "pkg"
		}
		step.Inputs = append(step.Inputs, in)
	}
	var got map[string]string
	err = w.Bring(ctx, step, func(files []delivery.File, placed func()) error {
		got = make(map[string]string)
		for _, file := range files {
			for range 2 { // it is read again if the backend tries again
				content, err := io.ReadAll(file.Open())
				require.NoError(t, err)
				assert.Len(t, content, int(file.Size))
				got[file.Path] = string(content)
			}
			assert.Equal(t, modeOf(file.Path), file.Mode)
		}
		if start == nil {
			placed()
		}
		return start
	})
	w.sending.Wait()
	assert.Zero(t, keeper.disk.Used(), "the room is given back")
	assert.NotContains(t, f.log(), "signature")
	return got, err
}

// breakOff ends an answer in the middle of its content.
func breakOff(w http.ResponseWriter) {
	_ = http.NewResponseController(w).Flush()
	if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
		conn.Close()
	}
}

func (f *inputServer) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.lines, "\n")
}

// told is what the server was told of the inputs.
func (f *inputServer) told() (told []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, in := range f.done {
		text := fmt.Sprintf("%d %s", in.GetInput(), in.GetState())
		if in.GetReason() != "" {
			text += ": " + in.GetReason()
		}
		told = append(told, text)
	}
	return told
}

func byBoth(t *testing.T, test func(t *testing.T, links bool)) {
	for _, links := range []bool{false, true} {
		t.Run(fmt.Sprintf("links %t", links), func(t *testing.T) {
			t.Parallel()
			test(t, links)
		})
	}
}

func TestBring(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("0123456789", 30000)
	byBoth(t, func(t *testing.T, links bool) {
		f := &inputServer{t: t, links: links, perPage: 2, inputs: []map[string]string{
			{"pkg/a.deb": big, "pkg/again.deb": big, "pkg/run.sh": "#!", "empty": "", "z": "zz"},
			{"pkg/run.sh": "#!", "other": "zz"},
		}}
		f.waits = func(n int) string { return map[int]string{1: "0 of pkg/build", 2: "0 of pkg/build"}[n] }
		got, err := f.bring(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			"src/pkg/a.deb": big, "src/pkg/again.deb": big, "src/pkg/run.sh": "#!", "src/empty": "", "src/z": "zz", "src/other": "zz",
		}, got)
		assert.Equal(t, []string{"0 delivered", "1 delivered"}, f.told())
		assert.Equal(t, 3, f.calls["get"]+f.calls["link"], "a content once, and none for nothing")
		assert.Equal(t, 4, f.calls["files"])
		log := f.log()
		assert.Equal(t, 1, strings.Count(log, "waiting for 0 of pkg/build, which is still being sent, until 10 min after the end of its step at most"))
		assert.Contains(t, log, "inputs: build/0: getting 5 files, 585.9 KiB, for 10 min at most")
		assert.Contains(t, log, "inputs: build/0: 5 files, 585.9 KiB of pipeline #3 (got in ")
	})
}

// A step starts without the files of an input that is absent, and its log tells so.
func TestBringWithoutTheAbsent(t *testing.T) {
	t.Parallel()
	absent := func(input int32) func(*proto.StepInput) {
		return func(in *proto.StepInput) {
			if in.GetInput() == input {
				in.State, in.Reason, in.Files, in.Size, in.Digest = proto.InputAbsent, "the step did not run", 0, 0, ""
			}
		}
	}
	f := &inputServer{t: t, inputs: []map[string]string{{"a": "x"}, {"b": "y"}}, perPage: 2, change: absent(0)}
	got, err := f.bring(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"src/b": "y"}, got)
	assert.Equal(t, []string{"1 delivered"}, f.told())
	assert.Contains(t, f.log(), "inputs: build/0: not there, and optional: the step did not run")

	f = &inputServer{t: t, inputs: []map[string]string{{"a": "x"}}, change: absent(0)}
	got, err = f.bring(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, f.calls["files"])
}

// What the output left out is told again where its files are missed, and is no failure.
func TestBringTellsWhatWasLeftOut(t *testing.T) {
	t.Parallel()
	f := &inputServer{t: t, inputs: []map[string]string{{"a": "x"}}, change: func(in *proto.StepInput) { in.Reason = "symbolic links are not followed: 2, as lib/a.so" }}
	got, err := f.bring(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"src/a": "x"}, got)
	assert.Regexp(t, `inputs: build/0: 1 file, .* of pipeline #3 \(got in .*\); not in the output: symbolic links are not followed: 2, as lib/a.so`, f.log())
	assert.Equal(t, []string{"0 delivered"}, f.told())
}

// The log of a step tells of its folder.
func TestTell(t *testing.T) {
	t.Parallel()
	var lines []string
	w := New(t.Context(), nil, "dummy", snapshot.NewDisk(t.TempDir(), 1)).Workflow(Config{
		Workflow: new(rpc.Workflow), Line: func(step *backend_types.Step, line string) { lines = append(lines, step.Name+" "+line) }, Flush: func(context.Context) {},
	})
	w.Tell(&backend_types.Step{Name: "a"}, "it is slow")
	assert.Equal(t, []string{"a folder of the step: it is slow"}, lines)
	assert.True(t, w.wrote, "the lines are flushed at the end")
}

// A step whose files are not there, or not the ones that were kept, does not start;
// its log, the server and the user are told why.
func TestBringFails(t *testing.T) {
	t.Parallel()
	one := []map[string]string{{"a": "aaa"}}
	for name, c := range map[string]struct {
		f     *inputServer
		want  string
		told  bool // with that reason
		calls int  // reads, if they matter
	}{
		"the server tells of a failed one": {
			f:    &inputServer{inputs: one, change: func(in *proto.StepInput) { in.State, in.Reason = proto.InputFailed, "its files expired on 2026-12-01" }},
			want: "build/0: its files expired on 2026-12-01",
		},
		"they expire meanwhile": {
			f:    &inputServer{inputs: one, files: func(int) error { return status.Error(codes.NotFound, "its files expired just now") }},
			want: "build/0: its files expired just now", told: true,
		},
		"another file": {
			f: &inputServer{inputs: one, change: func(in *proto.StepInput) { in.Digest = "00" }}, want: "its files are not the ones that were kept", told: true,
		},
		"too few": {
			f: &inputServer{inputs: one, change: func(in *proto.StepInput) { in.Files = 2 }}, want: "it has 1 files, and not the 2 that were kept", told: true,
		},
		"too many": {
			f:    &inputServer{inputs: []map[string]string{{"a": "a", "b": "b", "c": "c"}}, change: func(in *proto.StepInput) { in.Files = 1 }},
			want: "it has 2 files, and not the 1 that were kept", told: true,
		},
		"a path out of the workspace": {
			f: &inputServer{inputs: []map[string]string{{"../a": "a"}}}, want: `a file "../a" that is none to be kept`, told: true,
		},
		"a directory out of the workspace": {
			f: &inputServer{inputs: one, change: func(in *proto.StepInput) { in.Dir = "../x" }}, want: "../x/a is not in the workspace", told: true,
		},
		"another content, always": {
			f: &inputServer{inputs: one, get: func(_ int, s grpc.ServerStreamingServer[proto.InputGetResponse], _ []byte) error {
				return send(s, []byte("bbb"))
			}}, want: "build/0: a: its content is not the one that was kept", told: true, calls: wrongTries,
		},
		"the server has it no more": {
			f: &inputServer{inputs: one, get: func(int, grpc.ServerStreamingServer[proto.InputGetResponse], []byte) error {
				return status.Error(codes.NotFound, "the file is gone")
			}}, want: "build/0: a: the file is gone", told: true, calls: 1,
		},
		"links are refused, always": {
			f: &inputServer{inputs: one, links: true, link: func(_ int, w http.ResponseWriter, _ *http.Request, _ []byte) bool {
				w.WriteHeader(http.StatusForbidden)
				return true
			}}, want: "403", told: true, calls: 1 + links,
		},
		"two files of a path": {
			f: &inputServer{inputs: []map[string]string{{"a": "a"}, {"a": "b"}}}, want: "build/0 and build/1 both have a file src/a, which are not the same", told: true,
		},
		"a file for a directory": {
			f: &inputServer{inputs: []map[string]string{{"a": "a"}, {"a/b": "b"}}}, want: "build/0 has a file src/a where build/1 has a directory", told: true,
		},
		"no room": {
			f: &inputServer{inputs: []map[string]string{{"a": strings.Repeat("a", 2<<20)}}}, want: "the agent has room for 1.0 MiB", told: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := c.f
			f.t = t
			got, err := f.bring(t.Context(), nil)
			require.ErrorContains(t, err, c.want)
			assert.ErrorContains(t, err, "the step did not start, for its inputs: ")
			assert.NotContains(t, err.Error(), "signature")
			assert.Nil(t, got, "it did not start")
			assert.Contains(t, f.log(), c.want)
			assert.Contains(t, f.log(), "inputs: the step does not start")
			if c.calls > 0 {
				assert.Equal(t, c.calls, f.calls["get"]+f.calls["link"])
			}
			if !c.told {
				assert.Empty(t, f.told())
				return
			}
			require.NotEmpty(t, f.told())
			for _, told := range f.told() {
				assert.Contains(t, told, " failed: ")
				assert.Contains(t, told, strings.TrimPrefix(c.want, "build/0: "))
			}
		})
	}
}

// One of several fails: the others are not told to be there.
func TestBringFailsForOne(t *testing.T) {
	t.Parallel()
	f := &inputServer{t: t, inputs: []map[string]string{{"a": "a"}, {"b": "b"}}}
	f.files = func(n int) error {
		if n == 2 {
			return status.Error(codes.NotFound, "it is gone")
		}
		return nil
	}
	_, err := f.bring(t.Context(), nil)
	require.ErrorContains(t, err, "build/1: it is gone")
	assert.Equal(t, []string{"0 failed: build/1: it is gone", "1 failed: it is gone"}, f.told())
}

// What breaks off is read on from there, and a content that is not right again.
func TestBringTriesAgain(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("abcdefgh", 50000)
	byBoth(t, func(t *testing.T, links bool) {
		f := &inputServer{t: t, links: links, inputs: []map[string]string{{"a": content}}}
		var ranges []string
		f.get = func(n int, s grpc.ServerStreamingServer[proto.InputGetResponse], left []byte) error {
			switch n {
			case 1:
				_ = send(s, left[:100000])
				return status.Error(codes.Unavailable, "the server restarts")
			case 2:
				return send(s, bytes.ToUpper(left))
			}
			return send(s, left)
		}
		f.link = func(n int, w http.ResponseWriter, r *http.Request, all []byte) bool {
			f.mu.Lock()
			ranges = append(ranges, r.Header.Get("Range"))
			f.mu.Unlock()
			switch n {
			case 1:
				w.Header().Set("Content-Length", fmt.Sprint(len(all)))
				_, _ = w.Write(all[:100000])
				breakOff(w)
				return true
			case 2:
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(bytes.ToUpper(all)))
				return true
			}
			return false
		}
		got, err := f.bring(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, content, got["src/a"])
		if links {
			require.Len(t, ranges, 3)
			assert.Regexp(t, `^bytes=[1-9]\d*-$`, ranges[1])
			assert.Empty(t, ranges[2])
		} else {
			require.Len(t, f.from, 3)
			assert.Positive(t, f.from[1])
			assert.Zero(t, f.from[2])
		}
		assert.Equal(t, []string{"0 delivered"}, f.told())
	})
}

// What is left is read from the byte the last try ended before; another part than that
// is not taken.
func TestBringGoesOnByLinks(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("abcdefg ", 50000)
	for part, tries := range map[string]int{"": 2, "bytes 7-399999/400000": 3} {
		f := &inputServer{t: t, links: true, inputs: []map[string]string{{"a": content}}}
		f.link = func(n int, w http.ResponseWriter, r *http.Request, all []byte) bool {
			switch {
			case n == 1:
				w.Header().Set("Content-Length", fmt.Sprint(len(all)))
				_, _ = w.Write(all[:100000])
				breakOff(w)
				return true
			case n == 2 && part != "":
				var from int
				_, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
				assert.NoError(t, err)
				w.Header().Set("Content-Range", part)
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(all[from:])
				return true
			}
			return false
		}
		got, err := f.bring(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, content, got["src/a"])
		assert.Equal(t, tries, f.calls["link"], part)
	}
}

// A read nothing comes of, or no more, is ended and goes on from there.
func TestBringFromASilentOne(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("abcdefg ", 50000)
	for sent, told := range map[int]string{0: "from 0 B of 390.6 KiB", 100000: "from 97.7 KiB of 390.6 KiB"} {
		byBoth(t, func(t *testing.T, links bool) {
			f := &inputServer{t: t, links: links, inputs: []map[string]string{{"a": content}}}
			f.get = func(n int, s grpc.ServerStreamingServer[proto.InputGetResponse], left []byte) error {
				if n > 1 {
					return send(s, left)
				}
				_ = send(s, left[:sent])
				<-s.Context().Done()
				return s.Context().Err()
			}
			f.link = func(n int, w http.ResponseWriter, r *http.Request, all []byte) bool {
				if n > 1 {
					return false
				}
				if sent > 0 {
					w.Header().Set("Content-Length", fmt.Sprint(len(all)))
					_, _ = w.Write(all[:sent])
					_ = http.NewResponseController(w).Flush()
				}
				<-r.Context().Done()
				return true
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			got, err := f.bring(ctx, nil, func(w *Workflow) { w.keeper.silence = 500 * time.Millisecond })
			require.NoError(t, err)
			assert.Equal(t, content, got["src/a"])
			assert.Equal(t, 2, f.calls["get"]+f.calls["link"])
			assert.Contains(t, f.log(), "nothing came for 500ms; going on "+told)
		})
	}
}

// No more files are read through the server at a time than it tells.
func TestBringAsManyAsTheServerTells(t *testing.T) {
	t.Parallel()
	files := make(map[string]string)
	for i := range 8 {
		files[fmt.Sprint(i)] = fmt.Sprint(i)
	}
	f := &inputServer{t: t, inputs: []map[string]string{files}, perPage: 8}
	var now, most atomic.Int64
	f.get = func(_ int, s grpc.ServerStreamingServer[proto.InputGetResponse], left []byte) error {
		most.Store(max(most.Load(), now.Add(1)))
		defer now.Add(-1)
		time.Sleep(50 * time.Millisecond)
		return send(s, left)
	}
	_, err := f.bring(t.Context(), nil)
	require.NoError(t, err)
	assert.EqualValues(t, 2, most.Load())
}

// The time to get files has a part for their size; once it is over the last error is
// told too.
func TestBringInTime(t *testing.T) {
	t.Parallel()
	f := &inputServer{t: t, inputs: []map[string]string{{"a": "a"}}, change: func(in *proto.StepInput) { in.Size = 600 << 20 }}
	_, err := f.bring(t.Context(), nil)
	require.Error(t, err)
	assert.Contains(t, f.log(), "getting 1 file, 600.0 MiB, for 20 min at most")

	f = &inputServer{t: t, inputs: []map[string]string{{"a": "a"}}}
	f.get = func(int, grpc.ServerStreamingServer[proto.InputGetResponse], []byte) error {
		return status.Error(codes.Unavailable, "the server restarts")
	}
	_, err = f.bring(t.Context(), nil, func(w *Workflow) { w.keeper.getFor = time.Second })
	require.ErrorContains(t, err, "the files could not be got within 1s: build/0: a: the server restarts")
}

// The time of a limit stands still while nobody is at work.
func TestWithinWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, watch, errOf, cancel := withinWork(t.Context(), 10*time.Second, "the files could not be got")
		defer cancel()
		time.Sleep(time.Hour)
		watch.work(true)
		watch.work(true)
		time.Sleep(6 * time.Second)
		watch.work(false)
		turns := make(chan struct{}, 1)
		turns <- struct{}{}
		time.AfterFunc(time.Hour, func() { <-turns })
		done, err := watch.turn(ctx, turns)
		require.NoError(t, err)
		done()
		time.Sleep(3 * time.Second)
		require.NoError(t, ctx.Err())
		time.Sleep(time.Second)
		synctest.Wait()
		assert.EqualError(t, errOf(ctx.Err()), "the files could not be got within 10s")
	})
}

// Room is waited for as long as told, but not if there can never be enough.
func TestWaitForRoom(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		keeper := New(t.Context(), nil, "dummy", snapshot.NewDisk(dir, 100))
		w := keeper.Workflow(Config{Workflow: new(rpc.Workflow), Line: func(*backend_types.Step, string) {}, Flush: func(context.Context) {}})
		s := &step{Step: new(backend_types.Step)}
		other, _, err := keeper.disk.Room(100)
		require.NoError(t, err)
		defer other.Close()
		began := time.Now()
		_, err = w.room(t.Context(), s, 101)
		require.Error(t, err)
		assert.Zero(t, time.Since(began))
		_, err = w.room(t.Context(), s, 1)
		require.Error(t, err)
		assert.InDelta(t, roomFor, time.Since(began), float64(2*roomPause))
	})
}

// Of a file that two inputs have, who may run one of them may run it.
func TestLayOutModes(t *testing.T) {
	t.Parallel()
	for _, modes := range [][2]int32{{0o644, 0o755}, {0o755, 0o644}} {
		var inputs []*input
		for _, mode := range modes {
			inputs = append(inputs, &input{StepInput: new(proto.StepInput), files: []*inputFile{{OutputFile: &proto.OutputFile{Path: "run", Mode: mode}, at: "run"}}})
		}
		files, err := layOut(inputs)
		require.NoError(t, err)
		require.Len(t, files, 1)
		assert.EqualValues(t, 0o755, files[0].GetMode())
	}
}

// A link that ran out is asked for again; a store that gives no parts gives all.
func TestBringLinks(t *testing.T) {
	t.Parallel()
	f := &inputServer{t: t, links: true, inputs: []map[string]string{{"a": "aaaaaaaa"}}}
	var signatures []string
	f.link = func(n int, w http.ResponseWriter, r *http.Request, all []byte) bool {
		f.mu.Lock()
		signatures = append(signatures, r.URL.Query().Get("signature"))
		f.mu.Unlock()
		switch n {
		case 1:
			w.WriteHeader(http.StatusForbidden)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 3:
			w.Header().Set("Content-Length", "8")
			_, _ = w.Write(all[:4])
			breakOff(w)
		default:
			_, _ = w.Write(all) // whatever it was asked for
		}
		return true
	}
	got, err := f.bring(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"src/a": "aaaaaaaa"}, got)
	assert.Equal(t, []string{"hidden-1", "hidden-2", "hidden-2", "hidden-2"}, signatures)
}

// A store that does not answer is told of without the link.
func TestBringFromAStoreThatIsAway(t *testing.T) {
	var out bytes.Buffer
	logger := log.Logger
	log.Logger = zerolog.New(zerolog.SyncWriter(&out)).Level(zerolog.TraceLevel)
	defer func() { log.Logger = logger }()
	f := &inputServer{t: t, links: true, inputs: []map[string]string{{"a": "a"}}}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	f.files = func(int) error { f.store = gone.URL; return nil }
	_, err := f.bring(t.Context(), nil, func(w *Workflow) { w.keeper.stores.wait = 2 * time.Second })
	require.ErrorContains(t, err, "the store does not answer")
	assert.ErrorContains(t, err, "connection refused")
	assert.NotContains(t, err.Error(), "signature")
	assert.NotContains(t, out.String(), "signature")
}

// The wait for room ends when others gave theirs back.
func TestBringWaitsForRoom(t *testing.T) {
	t.Parallel()
	f := &inputServer{t: t, inputs: []map[string]string{{"a": "a"}}}
	got, err := f.bring(t.Context(), nil, func(w *Workflow) {
		other, _, err := w.keeper.disk.Room(1 << 20)
		require.NoError(t, err)
		go func() {
			// given back once it is waited for, however long that takes to begin
			assert.Eventually(t, func() bool { return strings.Contains(f.log(), "waiting for room") }, 20*time.Second, 10*time.Millisecond)
			assert.NoError(t, other.Close())
		}()
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"src/a": "a"}, got)
	assert.Contains(t, f.log(), "waiting for room on the agent, for 5 min at most: the agent has room for")
}

func TestBringCanceled(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]*inputServer{
		"while it waits": {waits: func(int) string { return "0 of pkg/build" }},
		"while it reads": {get: func(_ int, s grpc.ServerStreamingServer[proto.InputGetResponse], _ []byte) error {
			<-s.Context().Done()
			return s.Context().Err()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f.t, f.inputs = t, []map[string]string{{"a": "a"}}
			ctx, cancel := context.WithCancelCause(t.Context())
			time.AfterFunc(300*time.Millisecond, func() { cancel(errors.New("canceled")) })
			got, err := f.bring(ctx, nil)
			require.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, got)
			assert.NotContains(t, f.log(), "does not start")
			assert.Empty(t, f.told(), "the server knows")
		})
	}
}

// The files are there and the step does not start all the same.
func TestBringAndNoStart(t *testing.T) {
	t.Parallel()
	for reason, start := range map[string]error{
		"its files could not be put in the workspace: the disk is full": &delivery.PlaceError{Err: errors.New("the disk is full")},
		"the step did not start: no such image":                         errors.New("no such image"),
	} {
		f := &inputServer{t: t, inputs: []map[string]string{{"a": "a"}}}
		_, err := f.bring(t.Context(), start)
		require.ErrorContains(t, err, start.Error())
		assert.Equal(t, []string{"0 failed: " + reason}, f.told())
		assert.NotContains(t, f.log(), "in place", "it is told once they are")
	}
}

func TestWithin(t *testing.T) {
	t.Parallel()
	ctx, errOf, cancel := within(t.Context(), 10*time.Millisecond, "the files could not be got")
	defer cancel()
	require.NoError(t, errOf(nil))
	<-ctx.Done()
	assert.Equal(t, "11 min", limitText(10*time.Minute+time.Second))
	assert.EqualError(t, errOf(ctx.Err()), "the files could not be got within 0s")
	assert.EqualError(t, errOf(errors.New("the store is away")), "the files could not be got within 0s: the store is away")
	stopped, stop := context.WithCancelCause(t.Context())
	_, errOf, cancel = within(stopped, time.Hour, "x")
	defer cancel()
	assert.EqualError(t, errOf(errors.New("broken")), "broken")
	stop(nil)
	assert.ErrorIs(t, errOf(errors.New("broken")), context.Canceled)
}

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
	"encoding/json"
	"errors"
	"io"
	std_log "log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// fakeServer keeps outputs, and answers a call by what is set for it, if any.
type fakeServer struct {
	proto.UnimplementedStratimOutputsServer
	t *testing.T

	mu     sync.Mutex
	limits func(n int) (*proto.OutputLimitsResponse, error)
	upload func(n int) error
	put    func(n int) error
	// answer is what the store of the links answers.
	answer  func(n int) int
	publish func(n int, req *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error)
	link    string
	expires time.Duration

	calls     map[string]int
	blobs     map[int64][]byte // by their id, nil until written
	sums      map[string]int64
	published []*proto.OutputPublishRequest
	lines     []string
	// between is done once the files were taken.
	between func(step *backend_types.Step)
	// noFiles is a backend that cannot take the files of steps.
	noFiles bool
	flushed int
	// stop has the agent stop.
	stop func()
}

func (f *fakeServer) called(what string) int {
	f.calls[what]++
	return f.calls[what]
}

func (f *fakeServer) Limits(context.Context, *proto.OutputLimitsRequest) (*proto.OutputLimitsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.called("limits"); f.limits != nil {
		return f.limits(n)
	}
	return &proto.OutputLimitsResponse{
		MaxStepBytes: 1 << 30, MaxFileBytes: 1 << 30, MaxFiles: 1000, MaxPathBytes: 1000, MaxPathsBytes: 1 << 20,
		ReadTimeoutMs: 60000, MaxPuts: 2, MaxContents: 3,
	}, nil
}

func (f *fakeServer) Upload(_ context.Context, req *proto.OutputUploadRequest) (*proto.OutputUploadResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	assert.LessOrEqual(f.t, len(req.GetContents()), 3)
	if n := f.called("upload"); f.upload != nil {
		if err := f.upload(n); err != nil {
			return nil, err
		}
	}
	resp := new(proto.OutputUploadResponse)
	for _, c := range req.GetContents() {
		id, there := f.sums[string(c.GetSha256())]
		if !there {
			id = int64(len(f.sums) + 1)
			f.sums[string(c.GetSha256())] = id
		}
		upload := &proto.OutputUpload{BlobId: id, Have: f.blobs[id] != nil}
		if f.link != "" && !upload.GetHave() {
			upload.Link = &proto.OutputLink{
				Method: http.MethodPut, Url: f.link + "/" + string(rune('a'+id)) + "?signature=hidden", Header: map[string]string{"If-None-Match": "*"},
				Expires: time.Now().Add(f.expires).Unix(),
			}
		}
		resp.Uploads = append(resp.Uploads, upload)
	}
	return resp, nil
}

func (f *fakeServer) Put(stream grpc.ClientStreamingServer[proto.OutputPutRequest, proto.OutputPutResponse]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	f.mu.Lock()
	n := f.called("put")
	f.mu.Unlock()
	if f.put != nil {
		if err := f.put(n); err != nil {
			return err
		}
	}
	content := []byte{}
	for {
		part, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		content = append(content, part.GetData()...)
	}
	f.wrote(first.GetStart().GetBlobId(), content)
	return stream.SendAndClose(new(proto.OutputPutResponse))
}

func (f *fakeServer) wrote(id int64, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256(content)
	assert.Equal(f.t, id, f.sums[string(sum[:])], "the content of another")
	f.blobs[id] = content
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	assert.Equal(f.t, "*", r.Header.Get("If-None-Match"))
	content, _ := io.ReadAll(r.Body)
	assert.EqualValues(f.t, len(content), r.ContentLength)
	f.mu.Lock()
	n := f.called("link")
	f.mu.Unlock()
	if f.answer != nil {
		if code := f.answer(n); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
	}
	f.wrote(int64(r.URL.Path[1]-'a'), content)
}

func (f *fakeServer) Publish(_ context.Context, req *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.published = append(f.published, req)
	if n := f.called("publish"); f.publish != nil {
		if resp, err := f.publish(n, req); resp != nil || err != nil {
			return resp, err
		}
	}
	resp := new(proto.OutputPublishResponse)
	for _, o := range req.GetOutputs() {
		for _, file := range o.GetFiles() {
			if f.blobs[f.sums[string(file.GetSha256())]] == nil {
				resp.Missing = append(resp.Missing, file.GetSha256())
			}
		}
	}
	return resp, nil
}

// run keeps the outputs of a step that left the files, as a workflow does.
func (f *fakeServer) run(succeeded bool, files []dummy.File, outputs []*backend_types.Output, change ...func(*Keeper)) *Workflow {
	t := f.t
	t.Helper()
	f.calls, f.blobs, f.sums = make(map[string]int), make(map[int64][]byte), make(map[string]int64)
	lis, srv := bufconn.Listen(1<<20), grpc.NewServer()
	proto.RegisterStratimOutputsServer(srv, f)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	text, err := json.Marshal(files)
	require.NoError(t, err)
	step := &backend_types.Step{Name: "build", UUID: "run-build", Outputs: outputs, Environment: map[string]string{dummy.EnvKeyStepFiles: string(text)}}
	config := &backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{step}}}}
	backend := dummy.New()
	require.NoError(t, backend.SetupWorkflow(t.Context(), config, "run"))
	require.NoError(t, backend.StartStep(t.Context(), step, "run"))
	ctx, stop := context.WithCancelCause(t.Context())
	f.stop = func() { stop(nil) }
	t.Cleanup(f.stop)
	keeper := New(ctx, conn, backend.Name(), snapshot.NewDisk(t.TempDir(), 1<<30))
	keeper.endWait = 20 * time.Second
	for _, c := range change {
		c(keeper)
	}
	w := keeper.Workflow(Config{
		Workflow: &rpc.Workflow{ID: "7", Attempt: 2}, TaskUUID: "run",
		StepUUID: func(s *backend_types.Step) string { return strings.TrimPrefix(s.UUID, "run-") },
		Line: func(_ *backend_types.Step, line string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.lines = append(f.lines, line)
		},
		Flush: func(context.Context) { f.flushed = len(f.lines) },
	})
	reads, ok := backend.(snapshot.Backend)
	require.True(t, ok)
	if f.noFiles {
		reads = nil
	}
	w.Keep(ctx, step, reads, succeeded)
	if f.between != nil {
		f.between(step)
	}
	w.End(ctx, config)
	return w
}

// told are the outputs as the server was told of them last.
func (f *fakeServer) told() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	told := make(map[string]string)
	if len(f.published) == 0 {
		return told
	}
	last := f.published[len(f.published)-1]
	assert.Equal(f.t, "build", last.GetStep().GetStepUuid())
	assert.Equal(f.t, "7", last.GetStep().GetWorkflowId())
	assert.EqualValues(f.t, 2, last.GetStep().GetAttempt())
	for _, o := range last.GetOutputs() {
		told[o.GetName()] = o.GetState()
		if o.GetReason() != "" {
			told[o.GetName()] += ": " + o.GetReason()
		}
	}
	return told
}

func (f *fakeServer) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.lines, "\n")
}

func out(name string, paths ...string) *backend_types.Output {
	return &backend_types.Output{Name: name, Paths: paths}
}

var twoFiles = []dummy.File{{Path: "logs/a", Content: "aaa"}, {Path: "logs/b", Content: "bbb"}}

func TestKeep(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]bool{"through the server": false, "by links": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeServer{t: t, expires: time.Hour}
			if store {
				srv := httptest.NewServer(f)
				t.Cleanup(srv.Close)
				f.link = srv.URL
			}
			onFailure := out("on failure", "logs")
			onFailure.When = "failure"
			f.run(true, []dummy.File{
				{Path: "logs/a", Content: "aaa"},
				{Path: "logs/same", Content: "aaa"},
				{Path: "logs/empty"},
				{Path: "big", Size: 3 << 20},
				{Path: "many/f", Count: 10, Size: 5},
				{Path: "logs/link", Link: true},
			}, []*backend_types.Output{out("logs", "logs"), out("big", "big"), out("many", "many/*"), out("none", "none/*"), out("links", "logs/link"), onFailure})
			assert.Equal(t, map[string]string{
				"logs": "kept: symbolic links are not followed: 1, as logs/link", "big": "kept", "many": "kept", "none": "empty", "on failure": "skipped",
				"links": "empty: symbolic links are not followed: 1, as logs/link",
			}, f.told())
			assert.Len(t, f.blobs, 13, "the same content once")
			assert.Equal(t, 1, f.calls["publish"])
			for _, o := range f.published[0].GetOutputs() {
				for _, file := range o.GetFiles() {
					assert.EqualValues(t, 0o644, file.GetMode(), file.GetPath())
				}
			}
			assert.Equal(t, len(f.lines), f.flushed, "before the workflow ends")
			log := f.log()
			assert.Contains(t, log, "outputs: logs: kept 3 files, 6 B (read in ")
			assert.Contains(t, log, "; symbolic links are not followed: 1, as logs/link)")
			assert.Contains(t, log, "outputs: big: kept 1 file, 3.0 MiB (read in ")
			assert.Contains(t, log, "sent 3.0 MiB in ")
			assert.Contains(t, log, "outputs: none: nothing matched none/*")
			assert.Contains(t, log, "outputs: links: nothing kept: symbolic links are not followed: 1")
			assert.NotContains(t, log, "on failure")
			assert.NotContains(t, log, "signature")
		})
	}
}

// TestKeepOnFailure: which outputs are kept is up to how the step ended.
func TestKeepOnFailure(t *testing.T) {
	t.Parallel()
	good, bad := out("good", "logs"), out("bad", "logs")
	good.When, bad.When = "success", "failure"
	f := &fakeServer{t: t}
	f.run(false, twoFiles, []*backend_types.Output{good, bad})
	assert.Equal(t, map[string]string{"good": "skipped", "bad": "kept"}, f.told())
}

func TestKeepTriesAgain(t *testing.T) {
	t.Parallel()
	once := func(err error) func(int) error {
		return func(n int) error {
			if n == 1 {
				return err
			}
			return nil
		}
	}
	answerOnce := func(code int) func(int) int {
		return func(n int) int {
			if n == 1 {
				return code
			}
			return http.StatusOK
		}
	}
	for name, tt := range map[string]struct {
		set   func(*fakeServer)
		calls map[string]int
		want  string
	}{
		"upload while the server is away": {func(f *fakeServer) { f.upload = once(status.Error(codes.Unavailable, "away")) }, map[string]int{"upload": 2, "put": 2}, "kept"},
		"put while the server is away":    {func(f *fakeServer) { f.put = once(status.Error(codes.Unavailable, "away")) }, map[string]int{"put": 3, "upload": 1}, "kept"},
		"upload fails in the server":      {func(f *fakeServer) { f.upload = once(status.Error(codes.Internal, "database")) }, map[string]int{"upload": 2, "put": 2}, "kept"},
		"put fails in the server":         {func(f *fakeServer) { f.put = once(status.Error(codes.Internal, "database")) }, map[string]int{"put": 3}, "kept"},
		"put always fails in the server": {
			func(f *fakeServer) { f.put = func(int) error { return status.Error(codes.Internal, "database\n") } },
			map[string]int{"put": 8, "publish": 1},
			"failed: logs/a could not be sent: database?",
		},
		"put of a blob gone": {func(f *fakeServer) { f.put = once(proto.OutputsStatus(proto.OutputsBlobGone, "gone")) }, map[string]int{"put": 3, "upload": 2}, "kept"},
		"put too slow": {
			func(f *fakeServer) { f.put = once(status.Error(codes.DeadlineExceeded, "too slow")) },
			map[string]int{"put": 2, "publish": 1},
			"failed: logs/X could not be sent: too slow",
		},
		"put without room": {
			func(f *fakeServer) { f.put = once(status.Error(codes.ResourceExhausted, "no room")) },
			map[string]int{"put": 2, "publish": 1},
			"failed: logs/X could not be sent: no room",
		},
		"upload refused": {
			func(f *fakeServer) {
				f.upload = func(int) error { return status.Error(codes.ResourceExhausted, "no room") }
			},
			map[string]int{"put": 0, "publish": 1},
			"failed: logs/a could not be sent: no room",
		},
		"publish while the server is away": {func(f *fakeServer) {
			f.publish = func(n int, _ *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
				return nil, once(status.Error(codes.Unavailable, "away"))(n)
			}
		}, map[string]int{"publish": 2, "put": 2}, "kept"},
		"files the server lost": {func(f *fakeServer) {
			f.publish = func(n int, _ *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
				if n == 1 {
					clear(f.blobs)
				}
				return nil, nil //nolint:nilnil
			}
		}, map[string]int{"publish": 2, "put": 4}, "kept"},
		"files the server always loses": {func(f *fakeServer) {
			f.publish = func(_ int, req *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
				if req.GetOutputs()[0].GetState() == "kept" {
					clear(f.blobs)
				}
				return nil, nil //nolint:nilnil
			}
		}, map[string]int{"publish": 4, "put": 6}, "failed: logs/a could not be sent: the server lost files again and again"},
		"files it does not take": {func(f *fakeServer) {
			f.publish = func(_ int, req *proto.OutputPublishRequest) (*proto.OutputPublishResponse, error) {
				if req.GetOutputs()[0].GetState() == "kept" {
					return nil, status.Error(codes.InvalidArgument, "a path too long")
				}
				return nil, nil //nolint:nilnil
			}
		}, map[string]int{"publish": 2}, "failed: logs/a could not be sent: a path too long"},
		"link of a store that is away": {func(f *fakeServer) { f.link, f.answer = "x", answerOnce(http.StatusServiceUnavailable) }, map[string]int{"link": 3, "upload": 1}, "kept"},
		"link refused":                 {func(f *fakeServer) { f.link, f.answer = "x", answerOnce(http.StatusForbidden) }, map[string]int{"link": 3, "upload": 2}, "kept"},
		"link always refused": {
			func(f *fakeServer) { f.link, f.answer = "x", func(int) int { return http.StatusForbidden } },
			map[string]int{"link": 8, "publish": 1},
			"failed: logs/a could not be sent: the store refused the file: 403 Forbidden",
		},
		"link expired": {
			func(f *fakeServer) { f.link, f.expires = "x", 0 },
			map[string]int{"link": 0},
			"failed: logs/a could not be sent: the store refused the file",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeServer{t: t, expires: time.Hour}
			tt.set(f)
			if f.link != "" {
				srv := httptest.NewServer(f)
				t.Cleanup(srv.Close)
				f.link = srv.URL
			}
			f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")})
			told := f.told()["logs"]
			if strings.Contains(tt.want, "logs/X") {
				told = strings.Replace(strings.Replace(told, "logs/a", "logs/X", 1), "logs/b", "logs/X", 1)
			}
			assert.Equal(t, tt.want, told)
			for call, n := range tt.calls {
				assert.Equal(t, n, f.calls[call], call)
			}
			if tt.want == "kept" {
				assert.Contains(t, f.log(), "outputs: logs: kept 2 files, 6 B")
			} else {
				assert.Contains(t, f.log(), "outputs: logs: not kept: ")
			}
		})
	}
}

// TestKeepStops: once the server takes nothing more of the step, nothing more
// is sent.
func TestKeepStops(t *testing.T) {
	t.Parallel()
	for _, reason := range []proto.OutputsReason{proto.OutputsOver, proto.OutputsSettled} {
		f := &fakeServer{t: t, put: func(int) error { return proto.OutputsStatus(reason, "told so") }}
		f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")})
		assert.Zero(t, f.calls["publish"])
		assert.Equal(t, 1, f.calls["upload"])
		assert.Equal(t, "outputs: logs: not kept: told so", f.log())
	}
}

func TestKeepNothing(t *testing.T) {
	t.Parallel()
	outputs := []*backend_types.Output{out("logs", "logs"), out("more", "logs/a")}

	f := &fakeServer{t: t, limits: func(int) (*proto.OutputLimitsResponse, error) { return nil, status.Error(codes.Unimplemented, "?") }}
	f.run(true, twoFiles, outputs)
	assert.Empty(t, f.published)
	assert.Equal(t, "outputs: logs: not kept: the server is of a version that keeps no outputs\n"+
		"outputs: more: not kept: the server is of a version that keeps no outputs", f.log())

	f = &fakeServer{t: t, limits: func(int) (*proto.OutputLimitsResponse, error) {
		return &proto.OutputLimitsResponse{Refused: "the server keeps none"}, nil
	}}
	f.run(true, twoFiles, outputs)
	assert.Equal(t, map[string]string{"logs": "failed: the server keeps none", "more": "failed: the server keeps none"}, f.told())

	f = &fakeServer{t: t}
	f.noFiles = true
	f.run(true, twoFiles, outputs)
	assert.Zero(t, f.calls["limits"], "nothing to ask")
	assert.Equal(t, "failed: the dummy backend cannot keep the files of steps yet", f.told()["logs"])
	assert.Contains(t, f.log(), "outputs: logs: not kept: the dummy backend cannot keep the files of steps yet")

	f = &fakeServer{t: t, limits: func(int) (*proto.OutputLimitsResponse, error) { return nil, status.Error(codes.Unavailable, "away") }}
	f.run(true, twoFiles, outputs)
	assert.Equal(t, "kept", f.told()["logs"], "with the limits every server has")
}

// TestEndOfSkipped: the server is told of the outputs of steps that never ran.
func TestEndOfSkipped(t *testing.T) {
	t.Parallel()
	f := &fakeServer{t: t}
	w := f.run(true, nil, nil)
	w = w.keeper.Workflow(Config{Workflow: &rpc.Workflow{ID: "7", Attempt: 2}, StepUUID: func(s *backend_types.Step) string { return s.UUID }, Line: w.line})
	w.End(t.Context(), &backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{
		{UUID: "plain"}, {UUID: "build", Outputs: []*backend_types.Output{out("logs", "logs")}},
	}}}})
	assert.Equal(t, map[string]string{"logs": "skipped"}, f.told())
	assert.Empty(t, f.log())
	assert.ErrorIs(t, w.ctx.Err(), context.Canceled)
}

// TestEndWaits: the end of a workflow waits for the files for a time only, tells
// that they are sent still, and they are.
func TestEndWaits(t *testing.T) {
	t.Parallel()
	free := make(chan struct{})
	f := &fakeServer{t: t, put: func(int) error {
		<-free
		return nil
	}}
	w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs"), out("none", "x")}, func(k *Keeper) { k.endWait = 300 * time.Millisecond })
	assert.Empty(t, f.told())
	assert.Equal(t, "outputs: logs: 2 files, 6 B are still being sent: the outputs of the step tell when they are kept", f.log())
	close(free)
	w.keeper.Wait()
	assert.Equal(t, "kept", f.told()["logs"])
	assert.Contains(t, f.log(), "outputs: logs: kept 2 files, 6 B")
	<-w.ctx.Done()

	// nor is a line written once the server takes none
	w.ended = time.Now().Add(-logFor)
	before := f.log()
	w.logf(w.steps[0], "late")
	assert.Equal(t, before, f.log())
}

// TestAbandon: nothing is sent of an attempt that is over.
func TestAbandon(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2)
	f := &fakeServer{t: t}
	f.put = func(int) error {
		started <- struct{}{}
		return status.Error(codes.Unavailable, "away")
	}
	w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")}, func(k *Keeper) { k.endWait = 50 * time.Millisecond })
	<-started
	w.Abandon(errors.New("another has it"))
	w.keeper.Wait()
	assert.Empty(t, f.published)
	assert.True(t, w.steps[0].done)
	assert.False(t, w.keeper.Sending())
	before := len(w.steps)
	w.Keep(t.Context(), w.steps[0].Step, nil, true)
	assert.Len(t, w.steps, before)
}

// TestKeepSendsWhatWasTaken: the next step may change the files.
func TestKeepSendsWhatWasTaken(t *testing.T) {
	t.Parallel()
	changed := make(chan struct{})
	f := &fakeServer{t: t, upload: func(int) error {
		<-changed
		return nil
	}}
	f.between = func(step *backend_types.Step) {
		step.Environment[dummy.EnvKeyStepFiles] = `[{"path": "logs/a", "content": "changed"}]`
		close(changed)
	}
	f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")})
	assert.Equal(t, "kept", f.told()["logs"])
	var contents []string
	for _, content := range f.blobs {
		contents = append(contents, string(content))
	}
	assert.ElementsMatch(t, []string{"aaa", "bbb"}, contents)
}

// TestStoreAway: a store that links are of and that does not answer is given up
// in time, at once if it is not trusted, with the reason told.
func TestStoreAway(t *testing.T) {
	t.Parallel()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = std_log.New(io.Discard, "", 0)
	t.Cleanup(untrusted.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for link, want := range map[string]string{
		untrusted.URL: "certificate signed by unknown authority",
		gone.URL:      "connection refused",
	} {
		f := &fakeServer{t: t, expires: time.Hour, link: link}
		w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")}, func(k *Keeper) { k.stores.wait = 2 * time.Second })
		assert.Contains(t, f.told()["logs"], "failed: logs/")
		assert.Contains(t, f.told()["logs"], want)
		assert.Contains(t, f.log(), want)
		assert.NotContains(t, f.log(), "signature")
		assert.Len(t, w.keeper.stores.failing, 1)
	}
}

func TestStores(t *testing.T) {
	var out bytes.Buffer
	logger := log.Logger
	log.Logger = zerolog.New(&out)
	defer func() { log.Logger = logger }()
	synctest.Test(t, func(t *testing.T) {
		s, err := &stores{wait: time.Minute}, errors.New("away")
		final := func() bool { return errors.Is(s.failed("a", time.Now(), err), backoff.ErrPermanent) }
		assert.False(t, final())
		time.Sleep(59 * time.Second)
		assert.False(t, final())
		assert.NotErrorIs(t, s.failed("b", time.Now(), err), backoff.ErrPermanent, "another")
		time.Sleep(time.Second)
		assert.True(t, final())
		s.answered("a")
		assert.False(t, final())
		time.Sleep(time.Hour)
		assert.False(t, final(), "nobody asked it since")

		s = &stores{wait: 2 * time.Second}
		assert.NotErrorIs(t, s.failed("c", time.Now(), err), backoff.ErrPermanent)
		time.Sleep(retryPause)
		assert.ErrorIs(t, s.failed("c", time.Now(), err), backoff.ErrPermanent, "a pause between tries is longer than the wait")
	})
	warned := make(map[string]int)
	for line := range strings.Lines(out.String()) {
		var told struct{ Level, Host string }
		require.NoError(t, json.Unmarshal([]byte(line), &told))
		assert.Equal(t, "warn", told.Level)
		warned[told.Host]++
	}
	assert.Equal(t, map[string]int{"a": 3, "b": 1, "c": 1}, warned, "once until it answers, or was not asked for long")
}

// TestAgentStops: the server and the log are told that the files are not kept.
func TestAgentStops(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2)
	f := &fakeServer{t: t}
	f.put = func(int) error {
		started <- struct{}{}
		return status.Error(codes.Unavailable, "away")
	}
	f.between = func(*backend_types.Step) {
		<-started
		f.stop()
	}
	never := out("never", "logs")
	never.When = "failure"
	w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs"), never})
	assert.Equal(t, map[string]string{"logs": "failed: the agent stopped before the files were sent", "never": "skipped"}, f.told())
	assert.Equal(t, "outputs: logs: not kept: the agent stopped before the files were sent", f.log())
	assert.Equal(t, 1, f.flushed)
	assert.Zero(t, w.keeper.disk.Used())

	// nor are those of a step that ends after
	w.Keep(w.keeper.ctx, w.steps[0].Step, nil, true)
	w.keeper.Wait()
	assert.Contains(t, f.told()["logs"], "failed: ")
}

// TestAgentStopsLater: it is told also of files still sent after their workflow
// ended.
func TestAgentStopsLater(t *testing.T) {
	t.Parallel()
	f := &fakeServer{t: t, put: func(int) error { return status.Error(codes.Unavailable, "away") }}
	w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")}, func(k *Keeper) { k.endWait = 50 * time.Millisecond })
	assert.Empty(t, f.told())
	assert.Contains(t, f.log(), "still being sent")
	f.stop()
	w.keeper.Wait()
	assert.Equal(t, map[string]string{"logs": "failed: the agent stopped before the files were sent"}, f.told())
	assert.Contains(t, f.log(), "outputs: logs: not kept: the agent stopped before the files were sent")
	assert.Zero(t, w.keeper.disk.Used())
}

// TestLost: of a step that ran and could not be ended it is told so.
func TestLost(t *testing.T) {
	t.Parallel()
	f := &fakeServer{t: t}
	w := f.run(true, nil, nil)
	success := out("good", "logs")
	success.When = "success"
	step := &backend_types.Step{UUID: "build", Outputs: []*backend_types.Output{out("logs", "logs"), success}}
	w = w.keeper.Workflow(Config{Workflow: &rpc.Workflow{ID: "7", Attempt: 2}, StepUUID: func(s *backend_types.Step) string { return s.UUID }, Line: w.line})
	w.Lost(step, errors.New("no daemon\xff"))
	w.End(t.Context(), &backend_types.Config{Stages: []*backend_types.Stage{{Steps: []*backend_types.Step{step}}}})
	assert.Equal(t, map[string]string{"logs": "failed: the step could not be ended: no daemon?", "good": "skipped"}, f.told())
	assert.Equal(t, "outputs: logs: not kept: the step could not be ended: no daemon?", f.log())
}

// TestTooLate: files that cannot be sent for long are let go of.
func TestTooLate(t *testing.T) {
	t.Parallel()
	f := &fakeServer{t: t, put: func(int) error { return status.Error(codes.Unavailable, "away") }}
	w := f.run(true, twoFiles, []*backend_types.Output{out("logs", "logs")}, func(k *Keeper) {
		k.endWait, k.lateFor = 50*time.Millisecond, 300*time.Millisecond
	})
	assert.Positive(t, w.keeper.disk.Used())
	assert.True(t, w.keeper.Sending())
	w.keeper.Wait()
	assert.ErrorIs(t, context.Cause(w.ctx), errLate)
	assert.Zero(t, w.keeper.disk.Used())
	assert.Empty(t, f.published)
}

// slowFiles takes the files of a step until it is told to stop.
type slowFiles struct{ snapshot.Backend }

func (slowFiles) Snapshot(ctx context.Context, _ *backend_types.Step, _ string, _ snapshot.Request) (snapshot.Snapshot, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestAbandonReading: the taking of files ends with the attempt.
func TestAbandonReading(t *testing.T) {
	t.Parallel()
	f := &fakeServer{t: t}
	w := f.run(true, nil, nil)
	w = w.keeper.Workflow(Config{Workflow: &rpc.Workflow{ID: "7"}, StepUUID: func(s *backend_types.Step) string { return s.UUID }, Line: w.line})
	before := len(f.published)
	time.AfterFunc(50*time.Millisecond, func() { w.Abandon(errors.New("another has it")) })
	w.Keep(t.Context(), &backend_types.Step{Outputs: []*backend_types.Output{out("logs", "logs")}}, slowFiles{}, true)
	w.keeper.Wait()
	assert.Len(t, f.published, before)
}

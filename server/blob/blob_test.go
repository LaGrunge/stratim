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

package blob_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/blobtest"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
)

func newFileStore(t *testing.T) *file.Store {
	t.Helper()
	s, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	s, err := blob.Measure(newFileStore(t), reg)
	require.NoError(t, err)
	ctx := t.Context()
	_, err = s.Put(ctx, "some-key", strings.NewReader("hello"), 5, blob.PutOptions{})
	require.NoError(t, err)
	_, err = s.Put(ctx, "some-key", strings.NewReader("hello"), 5, blob.PutOptions{IfAbsent: true})
	require.Error(t, err)
	_, err = s.Put(ctx, "some-key", strings.NewReader("hello"), 6, blob.PutOptions{})
	require.Error(t, err)
	_, err = s.Put(ctx, "some-key", iotest.ErrReader(io.ErrClosedPipe), 6, blob.PutOptions{})
	require.Error(t, err)
	r, _, err := s.Get(ctx, "some-key", blob.Range{Length: 3})
	require.NoError(t, err)
	_, err = io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	_ = r.Close()
	_, _, err = s.Get(ctx, "none", blob.Range{})
	require.Error(t, err)

	canceled, cancel := context.WithTimeout(ctx, time.Hour)
	r, _, err = s.Get(canceled, "some-key", blob.Range{})
	require.NoError(t, err)
	cancel()
	_, err = io.ReadAll(r)
	require.Error(t, err)
	require.NoError(t, r.Close())
	_, err = s.SignGet(ctx, "some-key", blob.SignGetOptions{Expires: time.Minute})
	require.ErrorIs(t, err, blob.ErrUnsupported)
	_, err = s.SignPut(ctx, "some-key", blob.SignPutOptions{Expires: time.Minute, SHA256: blobtest.Sum(nil)})
	require.ErrorIs(t, err, blob.ErrUnsupported)
	info, err := s.Stat(ctx, "some-key")
	require.NoError(t, err)
	assert.EqualValues(t, 5, info.Size)
	page, err := s.List(ctx, "some", "", 1)
	require.NoError(t, err)
	assert.Equal(t, []blob.Info{info}, page.Objects)
	require.NoError(t, s.Delete(ctx, "some-key"))
	_, err = s.Stat(ctx, "some-key")
	require.ErrorIs(t, err, blob.ErrNotFound)
	_, err = s.Sweep(ctx, time.Hour)
	require.NoError(t, err)

	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP woodpecker_blob_bytes_total Bytes the server moved to and from the blob store, by direction: written or read.
# TYPE woodpecker_blob_bytes_total counter
woodpecker_blob_bytes_total{direction="read"} 3
woodpecker_blob_bytes_total{direction="written"} 5
# HELP woodpecker_blob_operations_total Operations of the blob store, by operation and outcome: ok, not_found, exists, mismatch, invalid, source, unsupported, canceled, temporary or error. A read counts only if it failed after its get.
# TYPE woodpecker_blob_operations_total counter
woodpecker_blob_operations_total{operation="delete",outcome="ok"} 1
woodpecker_blob_operations_total{operation="get",outcome="not_found"} 1
woodpecker_blob_operations_total{operation="get",outcome="ok"} 2
woodpecker_blob_operations_total{operation="list",outcome="ok"} 1
woodpecker_blob_operations_total{operation="put",outcome="exists"} 1
woodpecker_blob_operations_total{operation="put",outcome="mismatch"} 1
woodpecker_blob_operations_total{operation="put",outcome="ok"} 1
woodpecker_blob_operations_total{operation="put",outcome="source"} 1
woodpecker_blob_operations_total{operation="read",outcome="canceled"} 1
woodpecker_blob_operations_total{operation="sign_get",outcome="unsupported"} 1
woodpecker_blob_operations_total{operation="sign_put",outcome="unsupported"} 1
woodpecker_blob_operations_total{operation="stat",outcome="not_found"} 1
woodpecker_blob_operations_total{operation="stat",outcome="ok"} 1
woodpecker_blob_operations_total{operation="sweep",outcome="ok"} 1
`), "woodpecker_blob_bytes_total", "woodpecker_blob_operations_total"))

	_, err = blob.Measure(newFileStore(t), reg)
	require.Error(t, err, "two stores do not share the metrics")
}

func TestSource(t *testing.T) {
	content := string(blobtest.Content(1, 1000))
	for _, size := range []int64{1000, blob.SizeUnknown} {
		// a reader that gives its end with the last bytes, and one byte at a time
		for _, r := range []io.Reader{
			iotest.DataErrReader(strings.NewReader(content)),
			iotest.OneByteReader(strings.NewReader(content)),
		} {
			src := blob.NewSource(t.Context(), r, size, blob.PutOptions{SHA256: blobtest.Sum([]byte(content))})
			buf := make([]byte, 600)
			n, done, err := src.Fill(buf)
			require.NoError(t, err)
			assert.Equal(t, content[:600], string(buf[:n]))
			assert.False(t, done)
			n, done, err = src.Fill(buf[:400])
			require.NoError(t, err)
			assert.Equal(t, content[600:], string(buf[:n]))
			if size != blob.SizeUnknown {
				assert.True(t, done, "nothing is left to read")
			}
			n, done, err = src.Fill(buf)
			require.NoError(t, err)
			assert.Zero(t, n)
			assert.True(t, done)
			assert.Equal(t, blob.Written{Size: 1000, SHA256: blobtest.Sum([]byte(content))}, src.Written())
		}
	}
}

// endless is a content without an end.
type endless struct{ n int }

func (e *endless) Read(p []byte) (int, error) {
	e.n += len(p)
	return len(p), nil
}

func TestSourceLongerThanAnnounced(t *testing.T) {
	r := new(endless)
	src := blob.NewSource(t.Context(), r, 1000, blob.PutOptions{})
	_, _, err := src.Fill(make([]byte, 1000))
	require.ErrorIs(t, err, blob.ErrMismatch)
	src = blob.NewSource(t.Context(), r, 1000, blob.PutOptions{})
	_, err = src.Read(make([]byte, 2000))
	require.ErrorIs(t, err, blob.ErrMismatch)
	assert.Less(t, r.n, 4000, "the rest is not read")
}

// brokenStore breaks one promise of a store.
type brokenStore struct {
	blob.Store
	ignoresIfAbsent bool
	readsOther      bool
}

func (s brokenStore) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) (blob.Written, error) {
	opts.IfAbsent = opts.IfAbsent && !s.ignoresIfAbsent
	return s.Store.Put(ctx, key, r, size, opts)
}

func (s brokenStore) Get(ctx context.Context, key string, rng blob.Range) (io.ReadCloser, blob.Info, error) {
	if s.readsOther {
		rng.Offset++
	}
	return s.Store.Get(ctx, key, rng)
}

func TestProbe(t *testing.T) {
	assert.ErrorContains(t, blob.Probe(t.Context(), brokenStore{Store: newFileStore(t), ignoresIfAbsent: true}), "If-None-Match")
	s := newFileStore(t)
	assert.ErrorContains(t, blob.Probe(t.Context(), brokenStore{Store: s, readsOther: true}), "read other than")
	page, err := s.List(t.Context(), "", "", 1)
	require.NoError(t, err)
	assert.Empty(t, page.Objects, "what it wrote is deleted")
}

// sweptStore tells of its sweeps.
type sweptStore struct {
	blob.Store
	swept chan time.Duration
}

func (s sweptStore) Sweep(_ context.Context, olderThan time.Duration) (int, error) {
	s.swept <- olderThan
	return 0, errors.New("a failure does not end it")
}

func TestRunSweep(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s := sweptStore{swept: make(chan time.Duration, 1)}
	done := make(chan struct{})
	go func() { defer close(done); blob.RunSweep(ctx, s) }()
	assert.Equal(t, 24*time.Hour, <-s.swept)
	select {
	case <-done:
		t.Fatal("it ended")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	<-done
}

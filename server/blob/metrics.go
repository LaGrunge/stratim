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

package blob

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// measured is a store that counts what it does.
type measured struct {
	store Store
	ops   *prometheus.CounterVec
	took  *prometheus.HistogramVec
	bytes *prometheus.CounterVec
}

// Measure gives s with metrics of what it does, registered with reg: none
// of their labels has a key.
func Measure(s Store, reg prometheus.Registerer) (Store, error) {
	m := &measured{
		store: s,
		ops: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "blob_operations_total",
			Help: "Operations of the blob store, by operation and outcome: ok, not_found, exists, mismatch, invalid, " +
				"source, unsupported, canceled, temporary or error. A read counts only if it failed after its get.",
		}, []string{"operation", "outcome"}),
		took: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "woodpecker",
			Name:      "blob_operation_duration_seconds",
			Help:      "How long operations of the blob store took, by operation; a get until its first byte can be read.",
			Buckets:   []float64{.0005, .001, .005, .01, .05, .1, .5, 1, 5, 10, 30, 60, 300},
		}, []string{"operation"}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "blob_bytes_total",
			Help:      "Bytes the server moved to and from the blob store, by direction: written or read.",
		}, []string{"direction"}),
	}
	var done []prometheus.Collector
	for _, c := range []prometheus.Collector{m.ops, m.took, m.bytes} {
		if err := reg.Register(c); err != nil {
			// none left behind: a registry tried again takes them all
			for _, d := range done {
				reg.Unregister(d)
			}
			return nil, err
		}
		done = append(done, c)
	}
	return m, nil
}

// outcome names how an operation ended.
func outcome(err error) string {
	if err == nil {
		return "ok"
	}
	for _, o := range []struct {
		err  error
		name string
	}{
		{context.Canceled, "canceled"},
		{context.DeadlineExceeded, "canceled"},
		{ErrNotFound, "not_found"},
		{ErrExists, "exists"},
		{ErrMismatch, "mismatch"},
		{ErrInvalid, "invalid"},
		{ErrRange, "invalid"},
		{ErrSource, "source"},
		{ErrTemporary, "temporary"},
		{ErrUnsupported, "unsupported"},
	} {
		if errors.Is(err, o.err) {
			return o.name
		}
	}
	return "error"
}

func (m *measured) observe(operation string, start time.Time, err error) {
	m.ops.WithLabelValues(operation, outcome(err)).Inc()
	m.took.WithLabelValues(operation).Observe(time.Since(start).Seconds())
}

func (m *measured) Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) (Written, error) {
	start := time.Now()
	written, err := m.store.Put(ctx, key, r, size, opts)
	m.observe("put", start, err)
	if err == nil {
		m.bytes.WithLabelValues("written").Add(float64(written.Size))
	}
	return written, err
}

func (m *measured) Get(ctx context.Context, key string, rng Range) (io.ReadCloser, Info, error) {
	start := time.Now()
	r, info, err := m.store.Get(ctx, key, rng)
	m.observe("get", start, err)
	if err != nil {
		return nil, Info{}, err
	}
	return &measuredReader{ReadCloser: r, store: m}, info, nil
}

// measuredReader counts what is read, once it is closed.
type measuredReader struct {
	io.ReadCloser
	store *measured
	n     int64
	err   error
}

func (r *measuredReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

func (r *measuredReader) Close() error {
	r.store.bytes.WithLabelValues("read").Add(float64(r.n))
	if r.err != nil {
		r.store.ops.WithLabelValues("read", outcome(r.err)).Inc()
	}
	r.n, r.err = 0, nil // closed again it counts nothing
	return r.ReadCloser.Close()
}

func (m *measured) Stat(ctx context.Context, key string) (Info, error) {
	start := time.Now()
	info, err := m.store.Stat(ctx, key)
	m.observe("stat", start, err)
	return info, err
}

func (m *measured) Delete(ctx context.Context, key string) error {
	start := time.Now()
	err := m.store.Delete(ctx, key)
	m.observe("delete", start, err)
	return err
}

func (m *measured) List(ctx context.Context, prefix, after string, limit int) (Page, error) {
	start := time.Now()
	page, err := m.store.List(ctx, prefix, after, limit)
	m.observe("list", start, err)
	return page, err
}

func (m *measured) SignGet(ctx context.Context, key string, opts SignGetOptions) (SignedURL, error) {
	start := time.Now()
	signed, err := m.store.SignGet(ctx, key, opts)
	m.observe("sign_get", start, err)
	return signed, err
}

func (m *measured) SignPut(ctx context.Context, key string, opts SignPutOptions) (SignedURL, error) {
	start := time.Now()
	signed, err := m.store.SignPut(ctx, key, opts)
	m.observe("sign_put", start, err)
	return signed, err
}

func (m *measured) Sweep(ctx context.Context, olderThan time.Duration) (int, error) {
	start := time.Now()
	n, err := m.store.Sweep(ctx, olderThan)
	m.observe("sweep", start, err)
	return n, err
}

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

package outputs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// room is what the blobs take, as this server knows it: as last counted, with
// what changed since.
type room struct {
	// first is held for the first count: another during it would count what is
	// added after that one twice.
	first sync.Mutex

	mu      sync.Mutex
	counted bool
	// used is what they take or will, pending what of it is not known to be
	// written, and arrived what the Puts now running got of that.
	used, pending, arrived int64
	// creating is what is added and maybe not in the database yet, during what
	// was added since a count began.
	creating, during int64
	// refusing tells that files were refused and the log has it, refused that
	// some were since the last count.
	refusing, refused bool
}

// written runs mark, which gives which of the blobs were not known to be
// written, and counts those as such. It gives how many they are.
func (r *room) written(mark func() ([]int64, error), sizes map[int64]int64) (int, error) {
	if len(sizes) == 0 {
		return 0, nil
	}
	marked, err := mark()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range marked {
		r.pending -= sizes[id]
	}
	return len(marked), err
}

// arrival counts what a Put reads: that is on the disk already, or about to be.
type arrival struct {
	r    io.Reader
	room *room
	// n is how much came, counted in the room until it ended.
	n     int64
	ended bool
}

func (a *arrival) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	a.room.mu.Lock()
	defer a.room.mu.Unlock()
	a.n += int64(n)
	if !a.ended {
		a.room.arrived += int64(n)
	}
	return n, err
}

// all tells whether as much came.
func (a *arrival) all(size int64) bool {
	a.room.mu.Lock()
	defer a.room.mu.Unlock()
	return a.n >= size
}

// end has it not counted any more; a store may still read then.
func (a *arrival) end() {
	a.room.mu.Lock()
	defer a.room.mu.Unlock()
	a.room.arrived -= a.n
	a.ended = true
}

// count counts what the blobs take, and tells the log once there is room again.
func (s *Service) count(ctx context.Context) error {
	id, err := s.id(ctx)
	if err != nil {
		return err
	}
	r := &s.room
	r.mu.Lock()
	creating := r.creating
	r.during = 0
	r.mu.Unlock()
	used, pending, err := s.store.BlobsSize(ctx, id)
	if err != nil {
		return fmt.Errorf("count what the blobs take: %w", err)
	}
	r.mu.Lock()
	// what was being added may be in the count too: rather too much until the
	// next one than too little
	added := creating + r.during
	r.counted, r.used, r.pending = true, used+added, pending+added
	again := r.refusing && !r.refused
	r.refused = false
	r.mu.Unlock()
	if again && s.hasRoom(0) == nil {
		r.mu.Lock()
		r.refusing = false
		r.mu.Unlock()
		log.Info().Msg("outputs: there is room for the files of steps again")
	}
	return nil
}

// countFirst counts what the blobs take if nobody did yet.
func (s *Service) countFirst(ctx context.Context) error {
	r := &s.room
	r.first.Lock()
	defer r.first.Unlock()
	r.mu.Lock()
	counted := r.counted
	r.mu.Unlock()
	if counted {
		return nil
	}
	return s.count(ctx)
}

// reserve has size bytes more counted, if there is room for them, and create
// keep the rows of them; without the rows they are not.
func (s *Service) reserve(ctx context.Context, size int64, create func() error) error {
	if err := s.countFirst(ctx); err != nil {
		return err
	}
	if reason, err := s.promise(size); err != nil {
		return s.refuse(reason, err)
	}
	created := false
	// also if create panics, or no room would be left some time
	defer func() { s.room.promised(size, created) }()
	if err := create(); err != nil {
		return err
	}
	created = true
	return nil
}

// promise has size bytes more counted if there is room for them, until promised
// is called; or it tells what there is none in.
func (s *Service) promise(size int64) (string, error) {
	r := &s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if reason, err := s.lacks(size); err != nil {
		return reason, err
	}
	r.used += size
	r.pending += size
	r.creating += size
	r.during += size
	return "", nil
}

// promised ends a promise: without the rows of what it is for it is not counted.
func (r *room) promised(size int64, created bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.creating -= size
	if !created {
		r.used -= size
		r.pending -= size
	}
}

// hasRoom tells whether there is room for size bytes more.
func (s *Service) hasRoom(size int64) error {
	reason, err := func() (string, error) {
		s.room.mu.Lock()
		defer s.room.mu.Unlock()
		return s.lacks(size)
	}()
	if err != nil {
		return s.refuse(reason, err)
	}
	return nil
}

// Why files are refused, as the metric tells it.
const (
	refusedTotal = "total"
	refusedDisk  = "disk"
	refusedStore = "store"
)

// storeError is a store of blobs that does not work: ErrRefused, whose message
// goes to users, and what is wrong with it.
type storeError struct{ err error }

func (e storeError) Error() string {
	return ErrRefused.Error() + ": its blob store does not work now"
}

func (e storeError) Unwrap() []error { return []error{ErrRefused, e.err} }

// lacks tells what there is no room in for size bytes more; the room is locked.
func (s *Service) lacks(size int64) (string, error) {
	r := &s.room
	if s.opts.MaxTotal > 0 && r.used+size > s.opts.MaxTotal {
		return refusedTotal, fmt.Errorf("%w: they may take %s in all", ErrRefused, bytesText(s.opts.MaxTotal))
	}
	free, err := blob.Free(s.blobs)
	switch {
	case errors.Is(err, blob.ErrUnsupported):
	case err != nil:
		return refusedStore, storeError{err}
	// what others may write yet is as good as taken
	case s.opts.MinFree > 0 && free-max(r.pending-r.arrived, 0)-size < s.opts.MinFree:
		return refusedDisk, fmt.Errorf("%w: its disk has to have %s left", ErrRefused, bytesText(s.opts.MinFree))
	}
	return "", nil
}

// refuse counts that files are not kept because of err, and tells the log of
// the first: the next is told of once there was room for a while.
func (s *Service) refuse(reason string, err error) error {
	s.metrics.refused.WithLabelValues(reason).Inc()
	cause := err
	if broken, ok := errors.AsType[storeError](err); ok {
		cause = broken.err
	}
	s.room.mu.Lock()
	first := !s.room.refusing
	s.room.refusing, s.room.refused = true, true
	s.room.mu.Unlock()
	if first {
		log.Warn().Err(cause).Msg("outputs: the files of steps are not kept for now")
	}
	return err
}

// metrics are those of the Service.
type metrics struct {
	refused, published *prometheus.CounterVec
}

func newMetrics() metrics {
	m := metrics{refused: prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "woodpecker",
		Name:      "outputs_refused_total",
		Help: "How often files of steps were not to be kept, by what there was no room in: total, the limit of all outputs, " +
			"disk, the free space it has to have, or store, which does not work.",
	}, []string{"reason"}), published: prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "woodpecker",
		Name:      "outputs_published_total",
		Help:      "What agents told of outputs of steps, by state: kept, empty, skipped or failed. One told again, as the answer was lost, counts again.",
	}, []string{"state"})}
	for _, state := range []model.OutputState{model.OutputKept, model.OutputEmpty, model.OutputSkipped, model.OutputFailed} {
		m.published.WithLabelValues(string(state))
	}
	for _, reason := range []string{refusedTotal, refusedDisk, refusedStore} {
		m.refused.WithLabelValues(reason)
	}
	return m
}

// collectors are the metrics, those of the room as they are asked for.
func (s *Service) collectors() []prometheus.Collector {
	gauge := func(name, help string, value func() int64) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Namespace: "woodpecker", Name: name, Help: help}, func() float64 {
			s.room.mu.Lock()
			defer s.room.mu.Unlock()
			return float64(value())
		})
	}
	return []prometheus.Collector{
		s.metrics.refused, s.metrics.published,
		gauge("outputs_bytes", "What the files of steps take in the blob store, with those announced.", func() int64 { return s.room.used }),
		gauge("outputs_pending_bytes", "What of outputs_bytes was announced and is not known to be written.", func() int64 { return s.room.pending }),
		gauge("outputs_limit_bytes", "What the files of steps may take in all, 0 for no limit.", func() int64 { return s.opts.MaxTotal }),
	}
}

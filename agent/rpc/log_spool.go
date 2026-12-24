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

package rpc

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	grpc_proto "google.golang.org/protobuf/proto"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

const (
	// DefaultLogSpoolMaxBytes is how many bytes of log batches not sent yet
	// an agent keeps on disk by default.
	DefaultLogSpoolMaxBytes int64 = 1 << 30

	// The bytes of log batches not sent yet kept in memory before the next
	// ones go to disk.
	logSpoolMemBytes = 8 * maxLogBatchSize

	// The start of the names of the spools' directories.
	logSpoolPrefix = "stratim-agent-logs-"

	// How long a spool's directory is left untouched before an agent
	// starting takes it for one an agent stopped without removing (killed,
	// its machine rebooted): longer than an agent waits for the server,
	// every batch spilled touching it.
	staleLogSpoolAge = 2 * DefaultConnectionRetryTimeout

	// The wait before the lines that tell of lost ones are sent again, once the
	// server could not store them.
	lostRetryWait = 10 * time.Second
)

// Why lines are missing from a log, said in the line put in their place.
const (
	lostSpoolFull  = "the agent's log buffer was full"
	lostNotTaken   = "the server did not take them"
	lostNotStored  = "the server could not store them"
	lostServerFull = "the server had no room for them"
	lostUnread     = "the agent could not read them back from disk"
)

// lineRange is the lines of one step a batch carries, first to last.
type lineRange struct {
	step        string
	attempt     int32
	first, last int32
	count       int // 0 if it is not known
	time        int64
	why         string // they are lost, "" if they are not
}

// logFlush waits for the lines queued before it, for the run, an attempt of a
// workflow. The sender closes over once they were sent, or the run waited for long
// enough.
type logFlush struct {
	over chan struct{}
	// gone is closed once nobody waits any more.
	gone  <-chan struct{}
	since time.Time
	run   string
	// refused is how long it waited for lines the server could not store, others
	// stored in between or not.
	refused time.Duration
}

// spoolItem is one batch of log entries to send, or a flush.
type spoolItem struct {
	entries []*proto.LogEntry // nil while on disk
	path    string            // where the batch waits, if on disk
	size    int
	ranges  []lineRange
	// marks tells the batch is the lines put in place of lost ones: they are
	// not replaced in turn.
	marks bool
	flush *logFlush
}

// logSpool holds the log batches not sent yet, in order: the first ones in
// memory, the next ones on disk, as long as they fit; a batch that does not
// is dropped, a line in each of its steps' logs saying so (see lostMarks).
type logSpool struct {
	mu        sync.Mutex
	items     []*spoolItem
	memBytes  int
	diskBytes int64
	memLimit  int
	diskLimit int64
	baseDir   string
	dir       string // made at the first batch to disk
	seq       int
	ready     chan struct{}
	// closed is set once the spool is closed: batches pushed after are
	// dropped, no directory made for them.
	closed bool

	// lost are the lines lost that no log tells of yet, a range for each step. That
	// is sent before the next batch, as a file takes no line after a later one,
	// and if there is none, again from lostRetry on.
	lost      []lineRange
	lostRetry time.Time
	// lostTried tells that it was sent, in vain, just before the batch that is next.
	lostTried bool

	// spent is how long each run waited for lines the server could not store, since
	// it stored some last. refusedAt is when it told so, zero if its last answer
	// was another.
	spent map[string]time.Duration
	// failing is how much of it was for lines the server failed on: others stored
	// since do not tell that it takes those. One for each run that met such.
	failing   map[string]time.Duration
	refusedAt time.Time
	// flushed wakes a sender that pauses: somebody waits.
	flushed chan struct{}
}

func newLogSpool(baseDir string, diskLimit int64) *logSpool {
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	removeStaleLogSpools(baseDir, time.Now())
	return &logSpool{
		memLimit:  logSpoolMemBytes,
		diskLimit: diskLimit,
		baseDir:   baseDir,
		ready:     make(chan struct{}, 1),
		flushed:   make(chan struct{}, 1),
		spent:     make(map[string]time.Duration),
		failing:   make(map[string]time.Duration),
	}
}

// push queues entries, a batch of size bytes, after the others.
func (s *logSpool) push(entries []*proto.LogEntry, size int) {
	item := &spoolItem{entries: entries, size: size, ranges: rangesOf(entries)}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if len(s.items) == 0 {
		s.lostTried = false // some time ago
	}
	if s.memBytes+size > s.memLimit && len(s.items) > 0 {
		if err := s.toDisk(item); err != nil {
			log.Error().Err(err).Int("entries", len(entries)).Msg("log spool: dropping log lines")
			item = marksItem(because(item.ranges, lostSpoolFull))
		}
	}
	s.add(item)
}

// because has the ranges lost for why, unless they were lost before.
func because(ranges []lineRange, why string) []lineRange {
	lost := slices.Clone(ranges)
	for i := range lost {
		lost[i].why = cmp.Or(lost[i].why, why)
	}
	return lost
}

// lose has lines put in place of the lines of ranges, which were lost for why
// after they were sent: the server may have some of them.
func (s *logSpool) lose(ranges []lineRange, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range ranges {
		if r.why == "" {
			r.why, r.count = why, 0
		}
		i := slices.IndexFunc(s.lost, func(l lineRange) bool { return l.step == r.step && l.attempt == r.attempt })
		if i < 0 {
			s.lost = append(s.lost, r)
			continue
		}
		l := &s.lost[i]
		l.first, l.last, l.time = min(l.first, r.first), max(l.last, r.last), max(l.time, r.time)
		if l.count == 0 || r.count == 0 {
			l.count = 0
		} else {
			l.count += r.count
		}
	}
	s.lostRetry = time.Now().Add(lostRetryWait)
}

// answered takes the server's answer to a batch, now. If it could not store the
// lines, those who wait for them do so only for as long as their run may: tired
// is when the next one is let go, 0 if nobody waits. Failed tells that it failed on
// them, not that it has no room.
func (s *logSpool) answered(now time.Time, stored, notStored, failed bool) (tired time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.refusedAt
	s.refusedAt = time.Time{}
	if stored {
		clear(s.spent)
	}
	if !notStored {
		return 0
	}
	s.refusedAt = now
	waited := make(map[string]time.Duration)
	for _, item := range s.items {
		if flush := item.flush; flush != nil && !isDone(flush.gone) {
			d := time.Duration(0)
			if !before.IsZero() {
				d = min(now.Sub(before), now.Sub(flush.since))
			}
			flush.refused += d
			waited[flush.run] = max(waited[flush.run], d)
		}
	}
	for run, d := range waited {
		s.spent[run] += d
		if failed {
			s.failing[run] += d
		}
	}
	s.items = slices.DeleteFunc(s.items, func(item *spoolItem) bool {
		if item.flush == nil {
			return false
		}
		left := maxLogRefusedWait - max(s.spent[item.flush.run], s.failing[item.flush.run], item.flush.refused)
		if left <= 0 {
			close(item.flush.over)
			return true
		}
		if !isDone(item.flush.gone) && (tired == 0 || left < tired) {
			tired = left
		}
		return false
	})
	return tired
}

func isDone(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// pause waits before a batch is sent again: less if somebody begins to wait
// for it.
func (s *logSpool) pause(ctx context.Context, wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-s.flushed:
	}
}

// pushFlush queues a flush, told once all before it was sent.
func (s *logSpool) pushFlush(flush *logFlush) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.add(&spoolItem{flush: flush})
	select {
	case s.flushed <- struct{}{}:
	default:
	}
}

func (s *logSpool) add(item *spoolItem) {
	if item.entries != nil {
		s.memBytes += item.size
	}
	s.items = append(s.items, item)
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// toDisk writes item's entries to a file of the spool's directory, if they
// fit in what the spool may keep on disk.
func (s *logSpool) toDisk(item *spoolItem) error {
	if s.diskBytes+int64(item.size) > s.diskLimit {
		return fmt.Errorf("%d bytes on disk already, at most %d", s.diskBytes, s.diskLimit)
	}
	if s.dir == "" {
		dir, err := os.MkdirTemp(s.baseDir, logSpoolPrefix)
		if err != nil {
			return err
		}
		s.dir = dir
	}
	data, err := grpc_proto.Marshal(&proto.LogRequest{LogEntries: item.entries})
	if err != nil {
		return err
	}
	s.seq++
	path := filepath.Join(s.dir, fmt.Sprintf("%08d.pb", s.seq))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		_ = os.Remove(path)
		return err
	}
	item.entries = nil
	item.path = path
	item.size = len(data)
	s.diskBytes += int64(len(data))
	return nil
}

// next takes the first item, waiting for one until ctx is done; a batch
// waiting on disk is read back. What tells of lost lines goes before it, see
// lost. Nil once ctx is done.
func (s *logSpool) next(ctx context.Context) *spoolItem {
	for {
		item, retry := s.take()
		if item != nil {
			if item.path != "" {
				item = readBack(item)
			}
			return item
		}
		if !s.wait(ctx, retry) {
			return nil
		}
	}
}

// take takes the first item, if there is one. If not, retry is when there will be
// one that tells of lost lines, zero if there are none.
func (s *logSpool) take() (item *spoolItem, retry time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lost) > 0 && (!s.lostTried || !time.Now().Before(s.lostRetry)) {
		item, s.lost, s.lostTried = marksItem(s.lost), nil, true
		return item, retry
	}
	if len(s.items) == 0 {
		if len(s.lost) > 0 {
			retry = s.lostRetry
		}
		return nil, retry
	}
	item = s.items[0]
	s.items[0] = nil
	s.items = s.items[1:]
	s.lostTried = false
	switch {
	case item.flush != nil:
	case item.path == "":
		s.memBytes -= item.size
	default:
		s.diskBytes -= int64(item.size)
	}
	return item, retry
}

// wait waits for an item, or until retry unless that is zero; false once ctx is
// done.
func (s *logSpool) wait(ctx context.Context, retry time.Time) bool {
	var due <-chan time.Time
	if !retry.IsZero() {
		timer := time.NewTimer(time.Until(retry))
		defer timer.Stop()
		due = timer.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-s.ready:
	case <-due:
	}
	return true
}

// readBack reads the entries of item from its file, removing it; ones it
// cannot read are told lost.
func readBack(item *spoolItem) *spoolItem {
	defer os.Remove(item.path)
	data, err := os.ReadFile(item.path)
	if err == nil {
		req := new(proto.LogRequest)
		if err = grpc_proto.Unmarshal(data, req); err == nil {
			item.entries = req.GetLogEntries()
			item.path = ""
			return item
		}
	}
	log.Error().Err(err).Str("path", item.path).Msg("log spool: cannot read log lines back")
	return marksItem(because(item.ranges, lostUnread))
}

// close removes the spool's directory, with the batches waiting in it.
func (s *logSpool) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.dir != "" {
		_ = os.RemoveAll(s.dir)
		s.dir = ""
	}
}

// removeStaleLogSpools removes the spools' directories in baseDir untouched
// for staleLogSpoolAge before now: an agent stopped without removing its
// own; another agent's, in use, is touched by each batch it spills.
func removeStaleLogSpools(baseDir string, now time.Time) {
	stale, err := filepath.Glob(filepath.Join(baseDir, logSpoolPrefix+"*"))
	if err != nil {
		return
	}
	for _, dir := range stale {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < staleLogSpoolAge {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Warn().Err(err).Str("dir", dir).Msg("log spool: cannot remove a stale spool")
			continue
		}
		log.Info().Str("dir", dir).Msg("log spool: removed the spool an agent left")
	}
}

// CheckLogSpoolDir checks that the logs not sent yet can wait in dir, the
// system's temporary directory if empty: an agent that cannot tells at
// start, not once the server is away.
func CheckLogSpoolDir(dir string) error {
	if dir == "" {
		dir = os.TempDir()
	}
	probe, err := os.MkdirTemp(dir, logSpoolPrefix)
	if err != nil {
		return fmt.Errorf("the log spool directory %s cannot be written: %w", dir, err)
	}
	return os.RemoveAll(probe)
}

// rangesOf tells, for each step entries are of, which of its lines they
// carry.
func rangesOf(entries []*proto.LogEntry) []lineRange {
	var ranges []lineRange
	type run struct {
		step    string
		attempt int32
	}
	index := make(map[run]int)
	for _, e := range entries {
		of := run{e.GetStepUuid(), e.GetAttempt()}
		i, ok := index[of]
		if !ok {
			index[of] = len(ranges)
			ranges = append(ranges, lineRange{step: of.step, attempt: of.attempt, first: e.GetLine(), last: e.GetLine(), count: 1, time: e.GetTime()})
			continue
		}
		r := &ranges[i]
		r.first = min(r.first, e.GetLine())
		r.last = max(r.last, e.GetLine())
		r.time = max(r.time, e.GetTime())
		r.count++
	}
	return ranges
}

// marksItem is the lines put in place of the lines of ranges, which are lost:
// one per step, as its last lost line, the first number the server still
// takes (it drops lines up to the last it has).
func marksItem(ranges []lineRange) *spoolItem {
	entries := make([]*proto.LogEntry, 0, len(ranges))
	size := 0
	for _, r := range ranges {
		lines := "log lines"
		if r.count > 0 {
			lines = fmt.Sprintf("%d log lines", r.count)
		}
		e := &proto.LogEntry{
			StepUuid: r.step,
			Attempt:  r.attempt,
			Line:     r.last,
			Time:     r.time,
			Type:     int32(rpc.LogEntryStdout),
			Data:     fmt.Appendf(nil, "[stratim] %s are missing here: %s", lines, r.why),
		}
		entries = append(entries, e)
		size += grpc_proto.Size(e)
	}
	return &spoolItem{entries: entries, size: size, ranges: ranges, marks: true}
}

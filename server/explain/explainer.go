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

package explain

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

const (
	// TailLines are the most lines of the end of a log the rules look at.
	TailLines = 4000
	// TailBytes are the most bytes of the end of a log the rules look at.
	TailBytes = 2 << 20
	// MaxLineBytes is the most bytes a line is kept with; the rest is cut.
	MaxLineBytes = 2048

	// DefaultCacheSize is how many steps' results are kept.
	DefaultCacheSize = 1024

	// PartialTTL is how long the result of a log not looked through whole
	// in time is kept: asked again within it, it is not read again.
	PartialTTL = time.Minute

	// Of a store that reads a log only whole, a result is kept as final
	// once it was found wholeLogGrace after the step finished: the lines an
	// agent sends late are stored by then.
	wholeLogGrace = time.Minute
)

// Logs reads the logs of steps from their end, as log.Service does.
type Logs interface {
	// LogLastLine gives the line of a step's last entry, -1 when none.
	LogLastLine(ctx context.Context, step *model.Step) (int, error)
	// LogStreamFrom calls fn on the entries of a step from the line from
	// on, reading only those.
	LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error
}

// Result is what explaining a step gives.
type Result struct {
	StepID     int64  `json:"step_id"`
	StepStatus string `json:"step_status"`
	// Part is the part it did not pass for, commands or after, of a step with an after:
	// the causes are of that part, found in its lines only.
	Part model.StepPart `json:"part,omitempty"`
	// ExitCode is set once a step that started ended.
	ExitCode *int `json:"exit_code,omitempty"`
	// Causes are the causes found, the first cause first; none when the
	// step did not fail.
	Causes []Cause `json:"causes"`
	// LineCount are the lines of the log; From is the first of its end the
	// rules looked at all of.
	LineCount int `json:"line_count"`
	From      int `json:"from,omitempty"`
	// Whole tells that the rules looked through the whole log: of the lines
	// before From, at those that look like causes and the lines around
	// them, up to HeadLines lines. A log too long to read through in time
	// is not, and its result is found again when asked again.
	Whole bool `json:"whole"`
	// Untrusted is always true: the titles and excerpts are text of the
	// log.
	Untrusted bool `json:"untrusted"`
	Gone
} //	@name	StepExplanation

// Explainer explains steps from their logs and keeps the results of the
// steps that failed and ended.
type Explainer struct {
	flight singleflight.Group
	logs   Logs
	whole  bool
	cache  *cache
	now    func() time.Time
	tests  TestsStore
	causes CausesStore
	groups *Groups
}

// CausesStore has the causes found before.
type CausesStore interface {
	StepCausesOf(stepIDs []int64, excerpts bool) (map[int64]*model.StepCause, error)
}

// TestsStore has the tests read of the steps that ended.
type TestsStore interface {
	StepTestsOfStep(stepID int64) ([]*model.StepTests, error)
	TestResultsFind(stepIDs []int64, statuses []model.TestStatus, repeats bool, limit int) ([]*model.TestResult, error)
}

// maxKeptResults are the most results read of the tests of a step.
const maxKeptResults = 1000

// Options configure an explainer; zero fields take the defaults.
type Options struct {
	CacheSize int
	// Now is the clock, time.Now by default.
	Now func() time.Time
	// Tests are asked for the tests of a log not read through in time;
	// none are if nil.
	Tests TestsStore
	// Causes are asked for the cause of a step whose log was deleted; none are
	// if nil.
	Causes CausesStore
	// Groups are those of the lines of the logs; none are told if nil.
	Groups *Groups
}

// New makes an explainer of the steps' logs.
func New(logs Logs, o Options) *Explainer {
	if o.CacheSize <= 0 {
		o.CacheSize = DefaultCacheSize
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Explainer{logs: logs, whole: service_log.ReadsWhole(logs), cache: newCache(o.CacheSize), now: o.Now, tests: o.Tests, causes: o.Causes, groups: o.Groups}
}

// errPanicked is the error of an explanation that panicked.
var errPanicked = errors.New("explaining the step failed")

// Explain finds why the step failed. The result of a step that failed and
// ended is kept with the last line of the log it was found from: it is found
// again when the log has another last line since, e.g. when lines that came
// late were stored, and after a restart of the server. Of a store that reads
// a log only whole, the last line is not asked: a result found
// wholeLogGrace after the step finished is final, an earlier one is found
// again. A result of a log too long to look through whole in time is kept
// PartialTTL. A step asked for at once by several is explained once.
func (x *Explainer) Explain(ctx context.Context, step *model.Step) (r *Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Error().Int64("step", step.ID).Str("recovered", fmt.Sprint(p)).Str("stack", string(debug.Stack())).
				Msg("explain: a rule broke")
			r, err = nil, errPanicked
		}
	}()

	// the explanations of a step asked at once are found once, with the
	// context of the first that asked
	key := fmt.Sprintf("%d/%d/%s/%d/%t", step.ID, step.Attempt, step.State, step.Finished, step.LogGone(step.Attempt))
	v, err, _ := x.flight.Do(key, func() (any, error) { return x.explain(ctx, step) })
	if err != nil {
		return nil, err
	}
	r, _ = v.(*Result) // it is
	return r, nil
}

// explain is Explain without its guards.
func (x *Explainer) explain(ctx context.Context, step *model.Step) (*Result, error) {
	// what is kept of a log that is deleted may be of one that began before
	final := !step.Running() && step.Failing() && !step.LogGone(step.Attempt)
	if final {
		if cached, last, at, whole, ok := x.cache.get(step.ID, step.Attempt); ok {
			switch {
			case !whole:
				if x.now().Before(at.Add(PartialTTL)) {
					return cached, nil
				}
			case x.whole:
				if at.Unix() >= step.Finished+int64(wholeLogGrace/time.Second) {
					return cached, nil
				}
			default:
				current, err := x.logs.LogLastLine(ctx, step)
				if err != nil {
					return nil, err
				}
				if current == last {
					return cached, nil
				}
			}
		}
	}

	found := x.now()
	part := step.FailedPart()
	in := inputOf(step, part)
	all := -1 // the last line of the whole log
	if part != "" {
		var err error
		if all, err = x.logs.LogLastLine(ctx, step); err != nil {
			return nil, err
		}
	}
	from, last, whole, err := x.read(ctx, partOf(x.logs, step, part), step, in)
	if err != nil {
		return nil, err
	}
	last = max(last, all)
	var gone Gone
	var causes []Cause
	if last < 0 {
		gone = GoneOf(step)
	}
	if gone.Deleted && failed(in) {
		causes, err = x.goneResult(ctx, step, in)
	} else {
		causes, err = Analyze(ctx, in)
	}
	if err != nil {
		return nil, err
	}
	r := &Result{
		StepID:     step.ID,
		StepStatus: string(step.State),
		Part:       part,
		Causes:     causes,
		LineCount:  last + 1,
		From:       from,
		Whole:      whole,
		Untrusted:  true,
		Gone:       gone,
	}
	if step.State.IsDone() && step.Started > 0 {
		code := step.ExitCode
		r.ExitCode = &code
	}
	if final {
		// a result of a log not looked through whole is kept PartialTTL, then
		// found again
		x.cache.put(step.ID, step.Attempt, r, last, found, whole)
	}
	return r, nil
}

// Forget drops what is kept of the step, as when its log is deleted.
func (x *Explainer) Forget(stepID int64) {
	x.cache.remove(stepID)
	if x.groups != nil {
		x.groups.Forget(stepID)
	}
}

// errLogTooSlow ends reading a log whose context is done.
var errLogTooSlow = errors.New("reading the log took too long")

// errHeadRead ends reading the start of a log once it was read up to its end
// or as far as lines are kept of it.
var errHeadRead = errors.New("the start of the log is read")

// headShare is the share of the time left that reading the start of a log
// takes at most; the rest is for the rules.
const headShare = 0.75

// read reads what the rules look at of a step's log, or of a part of it: its end, as ReadTail
// reads it, and of a step that failed the lines before it that look like
// causes, the first ones first, as head keeps them; every line of it is given
// to the parsers of tests, whose reports a log not read through in time has
// none of. It sets the lines and the tests of in, and gives the first line of
// the end, the line of the log's last entry (-1 when it has none), and
// whether the log was read through in time. Of a store that reads a log only
// whole, the log is read once.
func (x *Explainer) read(ctx context.Context, logs Logs, step *model.Step, in *Input) (from, last int, whole bool, err error) {
	failing := failed(in)
	var h *head
	var tests *testparse.Reader
	if failing {
		h, tests = &head{}, testparse.NewReader()
	}
	// of a store that reads a log only whole, the lines before the end are
	// those the tail lets go; of another, they are read after it
	evicted := h
	if !x.whole {
		evicted = nil
	}
	tail, last, all, err := readTail(ctx, logs, step, evicted, tests)
	if err != nil {
		return 0, 0, false, err
	}
	if len(tail) > 0 {
		from = tail[0].N
	}
	whole = true
	if failing && !x.whole && from > 1 {
		rest := tests
		if all {
			rest = nil // read with the end: a short log of long lines
		}
		whole, err = readHead(ctx, logs, step, from-1, last, h, rest)
		if err != nil {
			return 0, 0, false, err
		}
	}
	in.Lines = tail
	if failing {
		in.Lines = slices.Concat(h.lines, tail)
		if whole || all {
			in.Tests, in.TestsRead = tests.Reports(), true
		} else {
			x.keptTests(step, in)
		}
	}
	return from, last, whole, nil
}

// keptTests sets the tests of in to those the store has of the step, if they
// were read: the failed and the flaky ones.
func (x *Explainer) keptTests(step *model.Step, in *Input) {
	if x.tests == nil || in.After { // they are of the commands
		return
	}
	read, err := x.tests.StepTestsOfStep(step.ID)
	if err != nil || len(read) == 0 {
		if err != nil {
			log.Warn().Err(err).Int64("step", step.ID).Msg("explain: cannot load the tests of the step")
		}
		return
	}
	results, err := x.tests.TestResultsFind([]int64{step.ID}, []model.TestStatus{model.TestFailed, model.TestFlaky}, true, maxKeptResults)
	if err != nil {
		log.Warn().Err(err).Int64("step", step.ID).Msg("explain: cannot load the tests of the step")
		return
	}
	for _, st := range read {
		rep := &testparse.Report{Framework: st.Framework, Truncated: st.Truncated || len(results) == maxKeptResults}
		for _, r := range results {
			if r.Framework == st.Framework {
				rep.Results = append(rep.Results, testparse.Result{
					Name: r.Name, Status: testparse.Status(r.Status), Runs: r.Runs, Line: r.Line, Message: r.Message,
				})
			}
		}
		in.Tests = append(in.Tests, rep)
	}
	in.TestsRead, in.TestsKept = true, true
}

// readHead reads the lines of a log before the line end into h, and those up
// to the line last into tests, if set, for at most headShare of the time
// left: false when that is not enough.
func readHead(ctx context.Context, logs Logs, step *model.Step, end, last int, h *head, tests *testparse.Reader) (bool, error) {
	headCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		headCtx, cancel = context.WithDeadline(ctx, time.Now().Add(time.Duration(float64(time.Until(deadline))*headShare)))
		defer cancel()
	}
	var buf []byte
	err := logs.LogStreamFrom(headCtx, step, 0, func(entry *model.LogEntry) error {
		if headCtx.Err() != nil {
			return errLogTooSlow
		}
		if entry.Line > last || (tests == nil && (entry.Line >= end || h.full)) {
			return errHeadRead
		}
		buf = ansi.StripLine(buf[:0], entry.Data)
		if entry.Line < end {
			h.add(entry.Line+1, buf)
		}
		if tests != nil {
			tests.Line(entry.Line+1, buf)
		}
		return nil
	})
	switch {
	case err == nil, errors.Is(err, errHeadRead):
		return true, nil
	case ctx.Err() != nil:
		return false, ctx.Err()
	case headCtx.Err() != nil:
		return false, nil
	}
	return false, err
}

// ReadTail reads the end of a step's log, its last TailLines lines and at
// most TailBytes bytes of them, without their escape sequences and each cut
// to MaxLineBytes. Only those lines are read; of a store that reads a log
// only whole, the log is read once. It also gives the line of the log's last
// entry, -1 when it has none.
func ReadTail(ctx context.Context, logs Logs, step *model.Step) ([]Line, int, error) {
	tail, last, _, err := readTail(ctx, logs, step, nil, nil)
	return tail, last, err
}

// readTail is ReadTail that, of a store that reads a log only whole, gives
// h, if set, the lines before the end as they are read. When it reads the
// log from its first line, which all tells, it gives tests, if set, every
// line.
func readTail(ctx context.Context, logs Logs, step *model.Step, h *head, tests *testparse.Reader) (tail []Line, seen int, all bool, err error) {
	from, last := 0, math.MaxInt
	if !service_log.ReadsWhole(logs) {
		if last, err = logs.LogLastLine(ctx, step); err != nil || last < 0 {
			return nil, -1, true, err
		}
		from = max(last-TailLines+1, 0)
	}
	seen, all = -1, from == 0
	var size int
	var buf []byte
	err = logs.LogStreamFrom(ctx, step, from, func(entry *model.LogEntry) error {
		if ctx.Err() != nil {
			return errLogTooSlow
		}
		if entry.Line > last {
			return nil // written since
		}
		seen = max(seen, entry.Line)
		buf = ansi.StripLine(buf[:0], entry.Data)
		if all && tests != nil {
			tests.Line(entry.Line+1, buf)
		}
		text := truncateBytes(string(buf), MaxLineBytes)
		tail = append(tail, Line{N: entry.Line + 1, Text: text})
		size += len(text)
		for len(tail) > TailLines || size > TailBytes {
			size -= len(tail[0].Text)
			if h != nil {
				h.add(tail[0].N, []byte(tail[0].Text))
			}
			tail[0] = Line{}
			tail = tail[1:]
		}
		return nil
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, 0, all, err
	}
	return tail, seen, all, nil
}

// cache keeps the latest results by step, the least recently used dropped
// first.
type cache struct {
	mu    sync.Mutex
	size  int
	order *list.List // of *cacheEntry, the most recently used first
	byID  map[int64]*list.Element
}

type cacheEntry struct {
	stepID int64
	// attempt is the one of the step the result is of
	attempt int
	result  *Result
	// last is the last line of the log the result was found from, at when
	// it was found.
	last int
	at   time.Time
	// whole is that of the result
	whole bool
}

func newCache(size int) *cache {
	return &cache{size: size, order: list.New(), byID: make(map[int64]*list.Element)}
}

func (c *cache) get(stepID int64, attempt int) (*Result, int, time.Time, bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.byID[stepID]
	if !ok || entryOf(el).attempt != attempt {
		return nil, 0, time.Time{}, false, false
	}
	c.order.MoveToFront(el)
	entry := entryOf(el)
	return entry.result, entry.last, entry.at, entry.whole, true
}

func (c *cache) put(stepID int64, attempt int, r *Result, last int, at time.Time, whole bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.byID[stepID]; ok {
		entry := entryOf(el)
		entry.attempt, entry.result, entry.last, entry.at, entry.whole = attempt, r, last, at, whole
		c.order.MoveToFront(el)
		return
	}
	c.byID[stepID] = c.order.PushFront(&cacheEntry{stepID: stepID, attempt: attempt, result: r, last: last, at: at, whole: whole})
	for c.order.Len() > c.size {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.byID, entryOf(oldest).stepID)
	}
}

func (c *cache) remove(stepID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.byID[stepID]; ok {
		c.order.Remove(el)
		delete(c.byID, stepID)
	}
}

// entryOf is the entry of an element of the cache's order.
func entryOf(el *list.Element) *cacheEntry {
	entry, _ := el.Value.(*cacheEntry) // all are
	return entry
}

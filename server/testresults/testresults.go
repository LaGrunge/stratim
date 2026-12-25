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

// Package testresults keeps the tests of each step that ended, read from
// its log by a background job: queued as the step's end comes, before it
// is written, and run once it is, the log read once, the tests counted and
// those that did not pass kept a row each. The groups of the lines are found
// as the log is read, and kept too, see loggroup.
package testresults

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/loggroup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/testparse"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// Kind is the kind of the jobs that read the tests of a step.
const Kind = "tests.read"

const (
	// The wait after a step's end before its log is read: the end is
	// written right after the job is queued.
	readDelay = 2 * time.Second
	// How long reading a log may take before it is deleted: somebody waits.
	readNowTimeout = 20 * time.Second
	// How long reading a log may take.
	readTimeout = 2 * time.Minute
	// The runs of a reading that may fail: each reads the whole log.
	readAttempts = 3
	// The wait after lines a step logged once it ended before its log is
	// read again: lines late together are read once.
	lateDelay = 30 * time.Second
	// The most bytes the durations of a step's tests are kept in: those of
	// more are not, in one row a database takes. Of each, durationBytes are
	// about what is not its name.
	maxDurationsBytes = 4 << 20
	durationBytes     = 10
	// The most bytes kept of the names that passed, 8 a name: more than
	// the tests of a report; and the most groups kept of one subtest.
	maxPassedNamesBytes = 1 << 20
	maxGroups           = 16
)

// Store is what the reading needs of the store.
type Store interface {
	JobsOfKind(kind string) ([]*model.Job, error)
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
	GetPipeline(id int64) (*model.Pipeline, error)
	StepTestsSave(ctx context.Context, stepID int64, attempt int, tests []*model.StepTests, results []*model.TestResult) (saved bool, err error)
	StepGroupsSave(ctx context.Context, attempt int, groups *model.StepGroups) (saved bool, err error)
}

// payload is a job's: the step whose tests are read.
type payload struct {
	Pipeline int64 `json:"pipeline"`
	Step     int64 `json:"step"`
}

// Enqueue queues the reading of the tests of a step that ends: before its
// end is written, as the contract of the jobs asks.
func Enqueue(q jobs.Enqueuer, step *model.Step) error {
	return enqueue(q, step, readDelay)
}

// EnqueueLate queues the reading of the tests of a step that ended again,
// for the lines it logged since: agents send lines held back up to minutes
// after the end. Queued while its reading waits, it is that one.
func EnqueueLate(q jobs.Enqueuer, step *model.Step) error {
	return enqueue(q, step, lateDelay)
}

func enqueue(q jobs.Enqueuer, step *model.Step, delay time.Duration) error {
	_, err := q.Enqueue(Kind, key(step), payload{Pipeline: step.PipelineID, Step: step.ID}, delay)
	return err
}

// key is that of the job of a step.
func key(step *model.Step) string { return fmt.Sprintf("step:%d", step.ID) }

// ErrNotRead is a step whose tests are not read of its log yet.
var ErrNotRead = errors.New("the tests of the step are not read from its log yet: try again in some seconds")

// ReadNow reads the tests of a step that ended, if the job that is to is not done: its log
// is about to be deleted. It gives ErrNotRead if it cannot, which ends once the job is done
// or was given up.
func ReadNow(ctx context.Context, s Store, logs log.Service, step *model.Step) error {
	stored, err := s.JobsOfKind(Kind)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(stored, func(job *model.Job) bool { return job.Key == key(step) }) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, readNowTimeout)
	defer cancel()
	h := &reader{store: s, logs: logs, now: time.Now}
	if err := h.read(ctx, step.PipelineID, step.ID); err != nil {
		return fmt.Errorf("%w (%w)", ErrNotRead, err)
	}
	return nil
}

// Register has the runner read the tests of steps, from the logs of logs
// into s.
func Register(r *jobs.Runner, s Store, logs log.Service) error {
	h := &reader{store: s, logs: logs, now: time.Now}
	return r.Handle(Kind, h.handle, jobs.KindOptions{Timeout: readTimeout, MaxAttempts: readAttempts})
}

type reader struct {
	store Store
	logs  log.Service
	now   func() time.Time
}

func (h *reader) handle(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	return h.read(ctx, p.Pipeline, p.Step)
}

func (h *reader) read(ctx context.Context, pipelineID, stepID int64) error {
	step, err := h.store.StepLoad(pipelineID, stepID)
	if errors.Is(err, types.ErrRecordNotExist) {
		// deleted with its pipeline: nothing to read
		return nil
	}
	if err != nil {
		return err
	}
	if step.LogDeleted {
		// what was read of it before stays
		return nil
	}
	if !step.State.IsDone() {
		return jobs.NotYet(fmt.Errorf("step %d is %s", step.ID, step.State))
	}
	pipeline, err := h.store.GetPipeline(step.PipelineID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	r := testparse.NewReader()
	groups := loggroup.NewScanner(step)
	var buf []byte
	// an after may print the results of the commands once more, or of other tests
	_, end := step.LogPart(model.PartCommands)
	if err := h.logs.LogStream(ctx, step, func(entry *model.LogEntry) error {
		groups.Add(entry)
		if entry.Line >= end {
			return nil
		}
		buf = ansi.StripLine(buf[:0], entry.Data)
		r.Line(entry.Line+1, buf)
		return nil
	}); err != nil {
		err = fmt.Errorf("read the log of step %d: %w", step.ID, err)
		if errors.Is(err, context.DeadlineExceeded) {
			// too long to read: it would be again
			return jobs.Permanent(err)
		}
		return err
	}
	lines, err := groups.Table().Encode()
	if err != nil {
		return jobs.Permanent(err)
	}
	saved, err := h.store.StepGroupsSave(ctx, step.Attempt, &model.StepGroups{StepID: step.ID, PipelineID: step.PipelineID, LineCount: groups.Next(), Lines: lines})
	if err == nil && !saved {
		err = againErr(step)
	}
	if err != nil {
		return err
	}
	tests, results, err := kept(r.Reports(), pipeline, step, h.now().Unix())
	if err != nil {
		return err
	}
	saved, err = h.store.StepTestsSave(ctx, step.ID, step.Attempt, tests, results)
	if err == nil && !saved {
		return againErr(step)
	}
	return err
}

// againErr tells that what was read is of an attempt that is over.
func againErr(step *model.Step) error {
	return jobs.NotYet(fmt.Errorf("step %d runs again", step.ID))
}

// kept is what is kept of the reports of a step: the tests of each
// framework that printed results, none if none did.
func kept(reports []*testparse.Report, pipeline *model.Pipeline, step *model.Step, now int64) ([]*model.StepTests, []*model.TestResult, error) {
	var (
		tests   []*model.StepTests
		results []*model.TestResult
	)
	for _, rep := range reports {
		c, again := rep.Count(), rep.CountRepeats()
		durations := make(map[string]int64, c.Passed)
		size := 0
		names := newPassedNames(rep.Framework)
		for i := range rep.Results {
			res := &rep.Results[i]
			if res.Status == testparse.Passed {
				names.add(res.Name)
				if size += len(res.Name) + durationBytes; size <= maxDurationsBytes {
					durations[res.Name] = res.DurationMS
				}
				continue
			}
			status, err := statusOf(res.Status)
			if err != nil {
				return nil, nil, jobs.Permanent(err)
			}
			results = append(results, &model.TestResult{
				StepID: step.ID, PipelineID: step.PipelineID, RepoID: pipeline.RepoID, Name: res.Name,
				Status: status, Runs: res.Runs, DurationMS: res.DurationMS, Line: res.Line, Message: res.Message,
				Framework: rep.Framework, Repeats: res.Repeats,
			})
		}
		data, err := json.Marshal(durations)
		if err != nil {
			return nil, nil, jobs.Permanent(err)
		}
		tests = append(tests, &model.StepTests{
			StepID: step.ID, PipelineID: step.PipelineID, RepoID: pipeline.RepoID, Framework: rep.Framework,
			Total: c.Total, Passed: c.Passed, Failed: c.Failed, Flaky: c.Flaky, Skipped: c.Skipped, Disabled: c.Disabled,
			DurationMS: c.DurationMS, Durations: data, PassedNames: names.hashes, PassedNamesCut: names.cut, Truncated: rep.Truncated,
			PassedUnlisted: rep.PassedUnlisted, Created: now,
			Repeats: model.TestCounts{
				Passed: again.Passed, Failed: again.Failed, Flaky: again.Flaky, Skipped: again.Skipped, Disabled: again.Disabled,
				DurationMS: again.DurationMS,
			},
		})
	}
	return tests, results, nil
}

// passedNames gathers the PassedNames of a step, each once and at most
// maxPassedNamesBytes of them: cut tells that one was left out.
type passedNames struct {
	hashes []byte
	seen   map[uint64]struct{}
	gotest bool
	cut    bool
}

func newPassedNames(framework string) *passedNames {
	return &passedNames{hashes: []byte{}, seen: make(map[uint64]struct{}), gotest: framework == testparse.GoTest}
}

// add adds a test, and the tests of go test it is a subtest of, the
// outermost maxGroups: a test with subtests is no result itself.
func (p *passedNames) add(name string) {
	p.hash(name)
	if !p.gotest {
		return
	}
	_, test, _ := testparse.CutGoTest(name)
	groups := 0
	for i := len(name) - len(test); i < len(name) && !p.full(); i++ {
		if name[i] != '/' || name[i-1] == '/' {
			continue
		}
		if groups++; groups > maxGroups {
			p.cut = true
			return
		}
		p.hash(name[:i])
	}
}

func (p *passedNames) full() bool {
	return len(p.hashes) >= maxPassedNamesBytes
}

func (p *passedNames) hash(name string) {
	h := model.TestNameHash(name)
	key := binary.BigEndian.Uint64(h)
	if _, ok := p.seen[key]; ok {
		return
	}
	if p.full() {
		p.cut = true
		return
	}
	p.seen[key] = struct{}{}
	p.hashes = append(p.hashes, h...)
}

// statusOf is the status a result of a test that did not pass is kept with.
func statusOf(s testparse.Status) (model.TestStatus, error) {
	switch s {
	case testparse.Failed:
		return model.TestFailed, nil
	case testparse.Flaky:
		return model.TestFlaky, nil
	case testparse.Skipped:
		return model.TestSkipped, nil
	case testparse.Disabled:
		return model.TestDisabled, nil
	default:
		return "", fmt.Errorf("a test status kept of none: %q", s)
	}
}

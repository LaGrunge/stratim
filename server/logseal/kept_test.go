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

package logseal

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	service_log_file "go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ended has the pipeline and the step end now.
func (e *env) ended() {
	e.t.Helper()
	e.step.Finished = e.now.Unix()
	require.NoError(e.t, e.db.StepUpdate(e.step))
	pipeline, err := e.db.GetPipeline(e.step.PipelineID)
	require.NoError(e.t, err)
	pipeline.Finished = e.now.Unix()
	require.NoError(e.t, e.db.UpdatePipeline(pipeline))
}

// Lines are missing, and the agent sends them again after the log was read: it
// is not sealed before that is over.
func TestGapFilledLate(t *testing.T) {
	e := newEnv(t, "database")
	e.ended()
	e.add(0, 10)
	e.add(20, 10)
	require.NoError(t, e.run(0))
	assert.Nil(t, e.object())
	assert.Equal(t, 1, e.count(outcomeGap))
	e.add(10, 10)
	want := text(lines(e.step, 0, 30))
	assert.Equal(t, want, e.text(e.logs))
	require.NoError(t, e.run(0), "now nothing is missing")
	assert.Equal(t, want, e.text(e.logs))
	assert.Empty(t, e.text(e.inner))

	// lines that never come do not keep the log from being sealed for ever
	e.add(40, 10)
	want = e.text(e.logs)
	require.NoError(t, e.run(0))
	assert.Equal(t, 2, e.count(outcomeGap))
	e.now = e.now.Add(service_log.LateFor + settleMargin + 2*time.Second)
	require.NoError(t, e.run(0))
	assert.Equal(t, 49, e.object().LastLine)
	assert.Equal(t, want, e.text(e.logs))
	assert.Empty(t, e.text(e.inner))
}

// The run that sealed later lines read the log before a gap in it was filled,
// another one after that: what the other sealed is not replaced.
func TestGapFilledWhileSealed(t *testing.T) {
	e := newEnv(t, "database")
	e.add(0, 2000)
	e.add(2100, 300)
	e.db.sealing = func() {
		e.db.sealing = nil
		e.add(2000, 100)
		// the other began when there were 2200 lines
		storeID, err := blob.ID(t.Context(), e.blobs)
		require.NoError(t, err)
		object := &model.LogObject{StepID: e.step.ID, Attempt: 1, RepoID: 1, PipelineID: e.step.PipelineID, Key: fmt.Sprint("logs/other-", e.step.ID), StoreID: storeID}
		require.NoError(t, e.db.LogObjectCreate(t.Context(), object))
		sum, err := Seal(t.Context(), e.blobs, object.Key, func(_ context.Context, fn func(*model.LogEntry) error) error {
			for _, entry := range lines(e.step, 0, 2200) {
				if err := fn(entry); err != nil {
					return err
				}
			}
			return nil
		})
		require.NoError(t, err)
		e.fill(object, sum, true)
		sealed, err := e.db.LogObjectSeal(t.Context(), object, 0)
		require.NoError(t, err)
		require.True(t, sealed)
		_, err = e.logs.LogErase(t.Context(), e.step, service_log.Kept{First: 0, Last: 2199, Count: 2200})
		require.NoError(t, err)
	}
	require.NoError(t, e.run(0))
	want := text(lines(e.step, 0, 2400))
	assert.Equal(t, want, e.text(e.logs))
	require.NoError(t, e.run(0))
	assert.Equal(t, want, e.text(e.logs))
	assert.Empty(t, e.text(e.inner))
}

// The log was sealed and not erased, and its object is not where it is looked
// for now: what is left in the log store is all there is.
func TestObjectIsNotThere(t *testing.T) {
	for name, lose := range map[string]func(e *env){
		"another blob store": func(e *env) {
			other, err := file.New(t.TempDir())
			require.NoError(t, err)
			e.blobs.Store = other
		},
		"deleted": func(e *env) { require.NoError(e.t, e.blobs.Delete(e.t.Context(), e.object().Key)) },
		"another size": func(e *env) {
			_, err := e.blobs.Put(e.t.Context(), e.object().Key, bytesOf(100), 100, blob.PutOptions{})
			require.NoError(e.t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			e.add(0, 100)
			require.NoError(t, e.run(0))
			require.NoError(t, e.inner.LogAppend(t.Context(), e.step, lines(e.step, 0, 100)))
			lose(e)
			require.NoError(t, e.run(0))
			assert.Equal(t, 1, e.count(outcomeUnerased))
			assert.Equal(t, text(lines(e.step, 0, 100)), e.text(e.inner))
		})
	}
}

// Two servers, each with files of its own, have a part of the log each. None
// erases what the other's object does not have.
func TestLogInTwoDirectories(t *testing.T) {
	e := newEnv(t, "file")
	inner, err := service_log_file.NewLogStore(filepath.Join(t.TempDir(), "logs"))
	require.NoError(t, err)
	logs := chunked.New(inner, e.db, e.blobs)
	second := *e
	second.Sealer = New(e.db, logs, e.blobs, Options{Enabled: true, Now: e.opts.Now})
	second.inner, second.logs = inner, logs

	e.add(0, 100)
	second.add(100, 50)
	require.NoError(t, second.run(0))
	assert.Nil(t, e.object(), "it does not begin with the first line")
	assert.Equal(t, 1, second.count(outcomePartial))
	require.NoError(t, e.run(0))
	require.NoError(t, second.run(0))
	want := text(lines(e.step, 0, 150))
	assert.Equal(t, want, e.text(e.logs))
	assert.Equal(t, want, second.text(second.logs))
	assert.Empty(t, e.text(e.inner))
	assert.Empty(t, e.text(second.inner))

	// lines between those of an object with lines missing
	e.add(200, 100)
	second.add(350, 50)
	require.NoError(t, second.run(0))
	require.NoError(t, e.run(0))
	assert.Equal(t, 1, e.count(outcomeUnerased))
	assert.Equal(t, text(lines(e.step, 200, 100)), e.text(e.inner))
}

// The logs that are sealed leave the runner workers for other jobs, however many
// are asked for.
func TestOtherJobsRun(t *testing.T) {
	db := datastore.NewTestStore(t)
	runner, err := jobs.New(db, jobs.Options{Poll: 10 * time.Millisecond})
	require.NoError(t, err)
	started, release := make(chan struct{}, 20), make(chan struct{})
	s := New(&blockedStore{hookedStore{Store: db}, started, release}, nil, nil, Options{Enabled: true, Workers: 16})
	require.NoError(t, s.Register(runner, nil))
	ran := make(chan struct{})
	require.NoError(t, runner.Handle("other", func(context.Context, jobs.Job) error { close(ran); return nil }, jobs.KindOptions{}))
	for i := range 10 {
		_, err := runner.Enqueue(Kind, payload{Step: int64(i)}.key(), payload{Step: int64(i)}, 0)
		require.NoError(t, err)
	}
	ctx, stop := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); runner.Run(ctx) }()
	for range runner.Workers() - otherWorkers {
		<-started
	}
	_, err = runner.Enqueue("other", "a", struct{}{}, 0)
	require.NoError(t, err)
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Error("no worker is left")
	}
	close(release)
	stop(nil)
	<-done
}

// blockedStore holds whoever loads a step until release is closed.
type blockedStore struct {
	hookedStore
	started, release chan struct{}
}

func (s *blockedStore) StepLoad(int64, int64) (*model.Step, error) {
	s.started <- struct{}{}
	<-s.release
	return nil, context.Canceled
}

func TestTimeoutIsCounted(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 10)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	p := payload{Pipeline: e.step.PipelineID, Step: e.step.ID, Attempt: 1}
	require.Error(t, e.handle(ctx, jobs.Job{Key: p.key(), Payload: []byte(`{"pipeline":1,"step":1,"attempt":1}`)}))
	assert.Equal(t, 1, e.count(outcomeTimeout))
}

// orphan writes the log as an object that is not used, as a database restored
// from before it was sealed knows it.
func (e *env) orphan(n int) *model.LogObject {
	e.t.Helper()
	storeID, err := blob.ID(e.t.Context(), e.blobs)
	require.NoError(e.t, err)
	object := &model.LogObject{
		StepID: e.step.ID, Attempt: 1, RepoID: 1, PipelineID: e.step.PipelineID, Key: fmt.Sprint("logs/orphan-", e.step.ID), StoreID: storeID, Created: e.now.Unix(),
	}
	require.NoError(e.t, e.db.LogObjectCreate(e.t.Context(), object))
	_, err = Seal(e.t.Context(), e.blobs, object.Key, func(_ context.Context, fn func(*model.LogEntry) error) error {
		for _, entry := range lines(e.step, 0, n) {
			if err := fn(entry); err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(e.t, err)
	return object
}

// A database was restored that knows an object as one that is being written. The
// sweep takes the log from it, as it is nowhere else.
func TestSweepAfterARestore(t *testing.T) {
	for _, kind := range []string{"file", "database"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, kind)
			e.opts.Enabled = false
			object := e.orphan(1000)
			require.NoError(t, e.Sweep(t.Context()))
			assert.Nil(t, e.object(), "it may be being written")
			e.now = e.now.Add(pendingFor + time.Hour)
			require.NoError(t, e.Sweep(t.Context()))
			require.NotNil(t, e.object())
			assert.Equal(t, object.ID, e.object().ID)
			assert.Equal(t, 1000, e.object().LineCount)
			assert.True(t, e.object().Failed)
			require.NoError(t, e.Sweep(t.Context()))
			assert.Equal(t, text(lines(e.step, 0, 1000)), e.text(e.logs))
		})
	}

	t.Run("the log is in the log store", func(t *testing.T) {
		e := newEnv(t, "file")
		e.add(0, 1000)
		e.orphan(1000)
		e.now = e.now.Add(pendingFor + time.Hour)
		require.NoError(t, e.Sweep(t.Context()))
		assert.Nil(t, e.object())
		assert.Empty(t, e.keys())
		assert.Equal(t, text(lines(e.step, 0, 1000)), e.text(e.logs))
	})

	t.Run("an object that is cut off", func(t *testing.T) {
		e := newEnv(t, "file")
		object := e.orphan(1000)
		_, err := e.blobs.Store.Put(t.Context(), object.Key, bytesOf(100), 100, blob.PutOptions{})
		require.NoError(t, err)
		e.now = e.now.Add(pendingFor + time.Hour)
		require.NoError(t, e.Sweep(t.Context()))
		assert.Nil(t, e.object())
		assert.Empty(t, e.keys())
	})

	t.Run("it is not to sweep", func(t *testing.T) {
		e := newEnv(t, "file")
		e.opts.NoSweep = true
		object := e.orphan(10)
		require.NoError(t, e.db.LogObjectDrop(t.Context(), object.ID))
		e.now = e.now.Add(pendingFor + time.Hour)
		require.NoError(t, e.Sweep(t.Context()))
		assert.Len(t, e.keys(), 1)
	})
}

func TestNeeded(t *testing.T) {
	object := func(last, count int) *model.LogObject {
		return &model.LogObject{LastLine: last, LineCount: count, RawSize: int64(count)}
	}
	kept := func(first, last, count int) service_log.Kept {
		return service_log.Kept{First: first, Last: last, Count: count}
	}
	none := kept(-1, -1, 0)
	for name, tc := range map[string]struct {
		object, now *model.LogObject
		kept        service_log.Kept
		want        answer
	}{
		"only there":                            {object(99, 100), nil, none, yes},
		"only there, lines missing":             {object(99, 90), nil, none, yes},
		"all kept":                              {object(99, 100), nil, kept(0, 120, 121), no},
		"a part kept":                           {object(99, 100), nil, kept(0, 50, 51), yes},
		"kept with lines missing":               {object(99, 100), nil, kept(0, 120, 100), yes},
		"the end kept":                          {object(99, 100), nil, kept(80, 120, 41), yes},
		"sealed":                                {object(99, 100), object(99, 100), none, no},
		"sealed with more":                      {object(99, 100), object(120, 121), none, no},
		"sealed with less":                      {object(99, 100), object(50, 51), none, yes},
		"sealed with less, the rest kept":       {object(99, 100), object(50, 51), kept(51, 99, 49), no},
		"sealed with less, the end kept":        {object(99, 100), object(50, 51), kept(60, 99, 40), yes},
		"sealed with lines missing":             {object(99, 100), object(120, 100), none, unknown},
		"lines missing, sealed whole":           {object(99, 90), object(99, 100), none, no},
		"lines missing, sealed with more":       {object(99, 90), object(120, 121), none, no},
		"lines missing, all kept":               {object(99, 90), nil, kept(0, 99, 100), no},
		"lines missing, sealed and kept":        {object(99, 90), object(50, 51), kept(40, 99, 60), no},
		"lines missing, sealed and kept, a gap": {object(99, 90), object(50, 51), kept(52, 99, 48), unknown},
		"both with lines missing":               {object(99, 90), object(120, 100), none, unknown},
		"the same with lines missing":           {object(99, 90), object(99, 90), none, no},
		"lines missing, others kept":            {object(99, 90), nil, kept(0, 99, 95), unknown},
		"sealed with less, both missing, extra": {object(99, 90), object(50, 50), none, unknown},
	} {
		assert.Equal(t, tc.want, needed(tc.object, tc.now, tc.kept), name)
	}
}

func TestScan(t *testing.T) {
	e := newEnv(t, "file")
	q := queue{}
	e.queue = &q
	start := e.now
	scan := func() []string {
		t.Helper()
		q = nil
		require.NoError(t, e.Scan(t.Context()))
		keys := []string{}
		for _, job := range q {
			keys = append(keys, job.key)
		}
		return keys
	}
	add := func(state model.StatusValue, attempt int, finished time.Time) *model.Step {
		t.Helper()
		step := &model.Step{UUID: time.Now().String(), State: state, Attempt: attempt, Finished: finished.Unix()}
		pipeline := &model.Pipeline{RepoID: 1, Status: model.StatusSuccess, Finished: step.Finished}
		if !state.IsDone() {
			pipeline.Status = state
		}
		require.NoError(t, e.db.CreatePipeline(pipeline, step))
		for i := range attempt {
			of := *step
			of.Attempt = i + 1
			require.NoError(t, e.inner.LogAppend(t.Context(), &of, lines(&of, 0, 5)))
		}
		return step
	}
	key := func(step *model.Step, attempt int) string { return payload{Step: step.ID, Attempt: attempt}.key() }
	require.NoError(t, e.begin())
	e.now = start.Add(time.Hour)
	add(model.StatusSuccess, 1, start.Add(-time.Minute)) // ended before
	killed := add(model.StatusKilled, 2, start.Add(time.Minute))
	running := add(model.StatusRunning, 1, time.Unix(0, 0))
	stays := add(model.StatusSuccess, 1, start.Add(time.Minute))
	fresh := add(model.StatusSuccess, 1, e.now.Add(-time.Minute))
	e.stay[key(stays, 1)] = true
	assert.Equal(t, []string{key(killed, 1), key(killed, 2)}, scan())
	p, err := e.progress()
	require.NoError(t, err)
	assert.Equal(t, start.Unix(), p.Since)
	assert.Equal(t, killed.ID-1, p.After)

	// sealed, it is done with, and so is all before the step that runs
	for attempt := 1; attempt <= 2; attempt++ {
		require.NoError(t, e.inner.LogDelete(t.Context(), &model.Step{ID: killed.ID, Attempt: attempt}))
	}
	assert.Empty(t, scan())
	p, err = e.progress()
	require.NoError(t, err)
	assert.Equal(t, running.ID-1, p.After)

	e.now = e.now.Add(scanAfter)
	assert.Equal(t, []string{key(fresh, 1)}, scan(), "again, as long as it is there")
	assert.Equal(t, []string{key(fresh, 1)}, scan())
	e.now = e.now.Add(scanFor)
	for range 3 {
		assert.Empty(t, scan())
	}
	assert.Equal(t, 2, e.count(outcomeLeft), "of the last one and of the one that stays, told once")
}

// scanned gives the keys of the logs that a scan of a new server queues.
func (e *env) scanned() []string {
	e.t.Helper()
	q := queue{}
	e.queue = &q
	require.NoError(e.t, e.Scan(e.t.Context()))
	keys := []string{}
	for _, job := range q {
		keys = append(keys, job.key)
	}
	return keys
}

func (e *env) key(attempt int) string { return payload{Step: e.step.ID, Attempt: attempt}.key() }

func (e *env) restart() {
	e.t.Helper()
	e.Sealer = New(e.db, e.logs, e.blobs, Options{Enabled: true, Now: e.opts.Now})
	require.NoError(e.t, e.begin())
}

// The agent is lost after a step of the workflow ended and was sealed. The server
// ends the second attempt itself: its log is found.
func TestScanFindsALaterAttempt(t *testing.T) {
	e := newEnv(t, "file")
	require.NoError(t, e.begin())
	setPipeline := func(status model.StatusValue, finished int64) {
		pipeline, err := e.db.GetPipeline(e.step.PipelineID)
		require.NoError(t, err)
		pipeline.Status, pipeline.Finished = status, finished
		require.NoError(t, e.db.UpdatePipeline(pipeline))
	}
	setPipeline(model.StatusRunning, 0)
	e.add(0, 10)
	e.now = e.now.Add(time.Minute)
	e.step.Finished = e.now.Unix()
	require.NoError(t, e.db.StepUpdate(e.step))
	e.now = e.now.Add(time.Hour)
	require.Equal(t, []string{e.key(1)}, e.scanned())
	require.NoError(t, e.run(0))
	assert.Empty(t, e.scanned())

	workflow := &model.Workflow{PipelineID: e.step.PipelineID, PID: 77, State: model.StatusRunning, Attempt: 1}
	e.step.PPID = workflow.PID
	require.NoError(t, e.db.StepUpdate(e.step))
	require.NoError(t, e.db.WorkflowsCreate([]*model.Workflow{workflow}))
	_, err := e.db.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	e.step, err = e.db.StepLoad(e.step.PipelineID, e.step.ID)
	require.NoError(t, err)
	require.Equal(t, 2, e.step.Attempt)
	e.add(0, 10)
	assert.Empty(t, e.scanned(), "it runs")
	e.step.State, e.step.Finished = model.StatusKilled, e.now.Unix()
	require.NoError(t, e.db.StepUpdate(e.step))
	setPipeline(model.StatusKilled, e.now.Unix())
	e.now = e.now.Add(time.Hour)
	assert.Equal(t, []string{e.key(2)}, e.scanned())
}

// A log that cannot be read, or not be looked at, holds up no other.
func TestScanGoesOn(t *testing.T) {
	for name, tc := range map[string]struct {
		broken  func(e *env)
		err     bool
		outcome string
	}{
		"unreadable":    {func(e *env) { require.NoError(e.t, os.WriteFile(e.file(), []byte("{\"line\":x}\n"), 0o600)) }, false, outcomeUnreadable},
		"another error": {func(e *env) { require.NoError(e.t, os.MkdirAll(e.file(), 0o700)) }, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			require.NoError(t, e.begin())
			e.now = e.now.Add(time.Minute)
			e.ended()
			tc.broken(e)
			first := e.step.ID
			e.addStep()
			e.ended()
			e.add(0, 10)
			e.now = e.now.Add(time.Hour)
			for range 2 {
				q := queue{}
				e.queue = &q
				err := e.Scan(t.Context())
				assert.Equal(t, tc.err, err != nil, "%v", err)
				require.Len(t, q, 1)
				assert.Equal(t, e.key(1), q[0].key)
			}
			if tc.outcome != "" {
				assert.Equal(t, 1, e.count(tc.outcome), "told once")
			}
			p, err := e.progress()
			require.NoError(t, err)
			assert.Equal(t, first-1, p.After)
			require.NoError(t, e.run(0))
			e.now = e.now.Add(scanFor)
			assert.Empty(t, e.scanned())
			assert.Equal(t, 1, e.count(outcomeLeft))
			p, err = e.progress()
			require.NoError(t, err)
			assert.Equal(t, e.step.ID, p.After, "it is let go")
		})
	}
}

// take takes an object away.
func (e *env) take(key string) []byte {
	e.t.Helper()
	r, _, err := e.blobs.Get(e.t.Context(), key, blob.Range{})
	require.NoError(e.t, err)
	defer r.Close()
	b, err := io.ReadAll(r)
	require.NoError(e.t, err)
	require.NoError(e.t, e.blobs.Delete(e.t.Context(), key))
	return b
}

// A log that was sealed, but not erased as its object was not found, is erased
// once it is; one that stays for its own sake is tried again by the next server.
func TestScanTriesAgain(t *testing.T) {
	e := newEnv(t, "file")
	require.NoError(t, e.begin())
	e.now = e.now.Add(time.Minute)
	e.ended()
	e.add(0, 10)
	e.now = e.now.Add(time.Hour)
	require.NoError(t, e.run(0))
	require.NotNil(t, e.object())
	key := e.object().Key
	// as if they were never erased
	require.NoError(t, e.inner.LogAppend(t.Context(), e.step, lines(e.step, 0, 10)))
	object := e.take(key)
	require.NoError(t, e.run(0))
	require.Equal(t, 1, e.count(outcomeUnerased))
	assert.Equal(t, []string{e.key(1)}, e.scanned())
	_, err := e.blobs.Store.Put(t.Context(), key, bytes.NewReader(object), int64(len(object)), blob.PutOptions{})
	require.NoError(t, err)
	e.restart()
	require.Equal(t, []string{e.key(1)}, e.scanned())
	require.NoError(t, e.run(0))
	assert.NoFileExists(t, e.file())
	assert.Empty(t, e.scanned())

	e.addStep()
	e.ended()
	e.add(5, 10)
	e.now = e.now.Add(time.Hour)
	require.NoError(t, e.run(0))
	require.Equal(t, 1, e.count(outcomePartial))
	assert.Empty(t, e.scanned())
	e.restart()
	assert.Equal(t, []string{e.key(1)}, e.scanned())
}

// The setting is off for a start: nothing is forgotten, and the logs that waited
// and those that ended meanwhile are sealed once it is on again.
func TestOffAndOn(t *testing.T) {
	for name, tc := range map[string]struct {
		off    time.Duration
		sealed []bool // queued before, ended before it was off, ended meanwhile
	}{
		"for an hour": {time.Hour, []bool{true, true, true}},
		"for long":    {scanFor + time.Hour, []bool{true, false, false}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			start := e.now
			restart := func(enabled bool) {
				e.Sealer = New(e.db, e.logs, e.blobs, Options{Enabled: enabled, Now: e.opts.Now})
				require.NoError(t, e.begin())
			}
			run := func() {
				t.Helper()
				r := e.runner(24 * time.Hour)
				require.NoError(t, e.Scan(t.Context()))
				ctx, stop := context.WithCancelCause(t.Context())
				done := make(chan struct{})
				go func() { defer close(done); r.Run(ctx) }()
				time.Sleep(300 * time.Millisecond)
				if e.opts.Enabled {
					assert.Eventually(t, func() bool {
						left, err := e.db.JobsCount()
						return err == nil && len(left) == 0
					}, 30*time.Second, 20*time.Millisecond)
				}
				stop(nil)
				<-done
			}
			var steps []*model.Step
			ended := func() {
				e.addStep()
				e.ended()
				e.add(0, 20)
				steps = append(steps, e.step)
			}
			restart(true)
			e.now = start.Add(time.Minute)
			ended()
			require.NoError(t, e.Ended(e.runner(0), e.step))
			ended()

			e.now = start.Add(2 * time.Minute)
			restart(false)
			run()
			e.now = e.now.Add(time.Minute)
			ended()
			restart(false)
			e.now = start.Add(tc.off)
			restart(true)
			p, err := e.progress()
			require.NoError(t, err)
			assert.Zero(t, p.Off)
			assert.Equal(t, max(start.Unix(), e.now.Add(-scanFor).Unix()), p.Since)
			run()
			for i, step := range steps {
				object, err := e.db.LogObjectFind(t.Context(), step.ID, 1, false)
				require.NoError(t, err)
				assert.Equal(t, tc.sealed[i], object != nil, "step %d", i)
			}
		})
	}

	e := newEnv(t, "file")
	e.opts.Enabled = false
	require.NoError(t, e.begin())
	_, err := e.db.ServerConfigGet(progressKey)
	require.ErrorIs(t, err, types.ErrRecordNotExist, "it never was on")
}

// An object of which it cannot be told whether it is needed is read and told once.
func TestUnknownToldOnce(t *testing.T) {
	e := newEnv(t, "file")
	object := e.orphan(1000)
	e.add(10, 1000)
	e.add(1020, 10)
	storeID, err := blob.ID(t.Context(), e.blobs)
	require.NoError(t, err)
	sealed := &model.LogObject{StepID: e.step.ID, Attempt: 1, RepoID: 1, PipelineID: e.step.PipelineID, Key: "logs/sealed", StoreID: storeID, Created: e.now.Unix()}
	require.NoError(t, e.db.LogObjectCreate(t.Context(), sealed))
	sealed.LastLine, sealed.LineCount = 1100, 900
	ok, err := e.db.LogObjectSeal(t.Context(), sealed, 0)
	require.NoError(t, err)
	require.True(t, ok)
	e.now = e.now.Add(pendingFor + time.Hour)
	require.NoError(t, e.Sweep(t.Context()))
	assert.InDelta(t, 1, testutil.ToFloat64(e.unknown), 0)
	require.NoError(t, e.blobs.Delete(t.Context(), object.Key))
	require.NoError(t, e.Sweep(t.Context()))
	assert.InDelta(t, 1, testutil.ToFloat64(e.unknown), 0, "it is not read again at once")
	e.now = e.now.Add(unknownEvery)
	require.NoError(t, e.Sweep(t.Context()))
	assert.InDelta(t, 0, testutil.ToFloat64(e.unknown), 0, "somebody deleted it")
	rows, err := e.db.LogObjectsPending(t.Context(), e.now.Unix(), 0, 10)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

// A log whose sealing was given up is sealed after a scan.
func TestScanSeals(t *testing.T) {
	e := newEnv(t, "file")
	require.NoError(t, e.begin())
	e.now = e.now.Add(time.Minute)
	e.ended()
	e.add(0, 50)
	e.now = e.now.Add(time.Hour)
	r := e.runner(0)
	require.NoError(t, e.Scan(t.Context()))
	ctx, stop := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	assert.Eventually(t, func() bool {
		left, err := e.db.JobsCount()
		return err == nil && len(left) == 0
	}, 30*time.Second, 20*time.Millisecond)
	stop(nil)
	<-done
	require.NotNil(t, e.object())
	assert.NoFileExists(t, e.file())
}

func bytesOf(n int) io.Reader { return bytes.NewReader(make([]byte, n)) }

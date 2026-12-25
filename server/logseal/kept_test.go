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
	"errors"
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
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	service_log_file "go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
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
	start := e.now.Add(scanFor + tellFor) // so long after the pipelines are created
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
	e.now = start.Add(time.Hour)
	add(model.StatusSuccess, 1, start.Add(-scanFor-tellFor)) // too long ago, and not known to be left
	killed := add(model.StatusKilled, 2, start.Add(time.Minute))
	running := add(model.StatusRunning, 1, time.Unix(0, 0))
	stays := add(model.StatusSuccess, 1, start.Add(time.Minute))
	fresh := add(model.StatusSuccess, 1, e.now.Add(-time.Minute))
	e.left[key(stays, 1)] = leftToStay
	assert.Equal(t, []string{key(killed, 1), key(killed, 2)}, scan())
	assert.Equal(t, killed.ID-1, e.after)

	// sealed, it is done with, and so is all before the step that runs
	for attempt := 1; attempt <= 2; attempt++ {
		require.NoError(t, e.inner.LogDelete(t.Context(), &model.Step{ID: killed.ID, Attempt: attempt}))
	}
	assert.Empty(t, scan())
	assert.Equal(t, running.ID-1, e.after)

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
}

// The agent is lost after a step of the workflow ended and was sealed. The server
// ends the second attempt itself: its log is found.
func TestScanFindsALaterAttempt(t *testing.T) {
	e := newEnv(t, "file")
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
			assert.Equal(t, first-1, e.after)
			require.NoError(t, e.run(0))
			assert.Equal(t, tc.err, e.Scan(t.Context()) != nil)
			assert.Equal(t, first-1, e.after, "the first one holds it still")
			e.now = e.now.Add(scanFor)
			assert.Empty(t, e.scanned())
			assert.Equal(t, 1, e.count(outcomeLeft))
			assert.Equal(t, e.step.ID, e.after, "it is let go")

			// and deleted once it was kept for long enough
			e.opts.Keep, e.opts.Delete = 90*24*time.Hour, e.logs.LogDelete
			e.now = e.now.Add(e.opts.Keep + time.Minute)
			require.NoError(t, e.Sweep(t.Context()))
			assert.NoFileExists(t, filepath.Join(e.logsDir, fmt.Sprintf("%d.json", first)))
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

// The server restarts before a log is let go: the next one tells of it, once, and
// it is deleted by its age. It does not look for long.
func TestScanLetsGoAfterARestart(t *testing.T) {
	for name, tc := range map[string]struct {
		after time.Duration
		told  int
	}{
		"soon": {scanFor + time.Hour, 1},
		"late": {scanFor + tellFor + time.Hour, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file") // it runs, and holds the position
			e.step.State = model.StatusRunning
			require.NoError(t, e.db.StepUpdate(e.step))
			first, err := e.db.GetPipeline(e.step.PipelineID)
			require.NoError(t, err)
			first.Status = model.StatusRunning
			require.NoError(t, e.db.UpdatePipeline(first))
			e.addStep()
			e.ended()
			e.add(0, 10)
			e.now = e.now.Add(time.Hour)
			require.Equal(t, []string{e.key(1)}, e.scanned())
			e.now = e.now.Add(tc.after - time.Hour)
			e.restart()
			for range 2 {
				assert.Empty(t, e.scanned())
				assert.Equal(t, tc.told, e.count(outcomeLeft))
			}
			rows, err := e.db.LogObjectsOld(t.Context(), e.now.Unix()+1, 0, 10)
			require.NoError(t, err)
			assert.Len(t, rows, tc.told)
			first.Status = model.StatusSuccess
			require.NoError(t, e.db.UpdatePipeline(first))
			assert.Empty(t, e.scanned())
			assert.Equal(t, e.step.ID, e.after)
			assert.Equal(t, tc.told, e.count(outcomeLeft))
			assert.Empty(t, e.left)
		})
	}
}

// A step that ended without a time of its own, as one that never started, may have
// lines: its log is found once the pipeline is over.
func TestScanFindsAStepWithoutAnEnd(t *testing.T) {
	e := newEnv(t, "file")
	e.add(0, 10)
	pipeline, err := e.db.GetPipeline(e.step.PipelineID)
	require.NoError(t, err)
	pipeline.Status = model.StatusRunning
	require.NoError(t, e.db.UpdatePipeline(pipeline))
	assert.Empty(t, e.scanned(), "it may get more lines")
	e.now = time.Now()
	pipeline.Status, pipeline.Finished = model.StatusKilled, e.now.Unix()
	require.NoError(t, e.db.UpdatePipeline(pipeline))
	assert.Empty(t, e.scanned())
	e.now = e.now.Add(time.Hour)
	assert.Equal(t, []string{e.key(1)}, e.scanned())
}

// While the setting is off nothing is sealed, neither by a job queued before.
func TestOff(t *testing.T) {
	e := newEnv(t, "file")
	e.ended()
	e.add(0, 10)
	e.now = e.now.Add(time.Hour)
	e.opts.Enabled = false
	assert.Empty(t, e.scanned())
	require.NoError(t, e.run(0))
	assert.Nil(t, e.object())
	e.opts.Enabled = true
	assert.Equal(t, []string{e.key(1)}, e.scanned())
	require.NoError(t, e.run(0))
	assert.NotNil(t, e.object())
}

// What is left of a log somebody deleted is deleted by a scan, that of all its attempts, sealed
// or not, and also while nothing is sealed; what is told of the deletion stays.
func TestScanDeletesTheRest(t *testing.T) {
	for name, tc := range map[string]struct {
		enabled, sealed bool
		deleted         time.Duration // ago
		gone            bool
	}{
		"in the log store":             {enabled: true, gone: true},
		"sealed":                       {enabled: true, sealed: true, gone: true},
		"while nothing is sealed":      {gone: true},
		"for a week":                   {enabled: true, deleted: scanFor - time.Hour, gone: true},
		"not for longer, as all scans": {enabled: true, deleted: scanFor + time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			e.step = &model.Step{UUID: "again", State: model.StatusFailure, Attempt: 2}
			require.NoError(t, e.db.CreatePipeline(&model.Pipeline{RepoID: 1, Status: model.StatusFailure}, e.step))
			for _, attempt := range []int{1, 2} {
				e.step.Attempt = attempt
				e.add(0, 10)
				if tc.sealed {
					require.NoError(t, e.run(0))
					require.NotNil(t, e.object())
				}
			}
			require.NoError(t, e.db.StepLogDeleted(t.Context(), e.step, 1, model.ChangedBy{Login: "ann"}, model.DeletedLogEntry(1, "build", e.step, 20)))
			before := e.loaded()
			assert.Empty(t, e.text(readerOf{e.logs, before}), "nobody reads it")

			e.now = time.Now().Add(tc.deleted)
			e.opts.Enabled, e.opts.Delete = tc.enabled, e.forgetting()
			for range 2 {
				assert.Empty(t, e.scanned())
			}
			for _, attempt := range []int{1, 2} {
				e.step.Attempt = attempt
				last, err := e.logs.LogLastLine(t.Context(), e.step)
				require.NoError(t, err)
				assert.Equal(t, tc.gone, last < 0, attempt)
			}
			assert.Equal(t, before, e.loaded())
		})
	}
}

// What is left of the log of an attempt that was deleted is read by nobody, not sealed, and
// deleted, also when the step runs again since; the log of the new attempt is as usual.
func TestScanDeletesTheRestOfAnAttemptBefore(t *testing.T) {
	e := newEnv(t, "file")
	workflow := &model.Workflow{PipelineID: e.step.PipelineID, PID: 77, State: model.StatusRunning, Attempt: 1}
	e.step.PPID = workflow.PID
	require.NoError(t, e.db.StepUpdate(e.step))
	require.NoError(t, e.db.WorkflowsCreate([]*model.Workflow{workflow}))
	e.add(0, 10)
	require.NoError(t, e.db.StepLogDeleted(t.Context(), e.step, 1, model.ChangedBy{Login: "ann"}, model.DeletedLogEntry(1, "build", e.step, 10)))
	_, err := e.db.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	again := e.loaded()
	require.Equal(t, 2, again.Attempt)
	require.False(t, again.LogDeleted)
	e.step = again
	e.add(0, 5)
	want := text(lines(again, 0, 5))

	first := *again
	first.Attempt = 1
	assert.Empty(t, e.text(readerOf{e.logs, &first}))
	e.now, e.opts.Delete = time.Now(), e.forgetting()
	require.NoError(t, e.Scan(t.Context()))
	last, err := e.logs.LogKeptLast(t.Context(), &first)
	require.NoError(t, err)
	assert.Negative(t, last)
	assert.Equal(t, want, e.text(e.logs))
	assert.Equal(t, again, e.loaded())
}

// readerOf reads the log of the step, whichever is asked for.
type readerOf struct {
	service_log.FromStreamer
	step *model.Step
}

func (r readerOf) LogStreamFrom(ctx context.Context, _ *model.Step, from int, fn func(*model.LogEntry) error) error {
	return r.FromStreamer.LogStreamFrom(ctx, r.step, from, fn)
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

// A log is deleted once it was kept for long enough, its row with its object, and
// that of another attempt only when its own time is over.
func TestExpire(t *testing.T) {
	e := newEnv(t, "file")
	e.step = &model.Step{UUID: "again", State: model.StatusFailure, Attempt: 2}
	require.NoError(t, e.db.CreatePipeline(&model.Pipeline{RepoID: 1, Status: model.StatusFailure}, e.step))
	start := e.now
	seal := func(attempt int) {
		t.Helper()
		e.step.Attempt = attempt
		e.add(0, 100)
		require.NoError(t, e.run(0))
	}
	seal(1)
	e.now = start.Add(time.Hour)
	seal(2)
	require.Len(t, e.keys(), 2)
	var deleted []int
	remove := e.forgetting()
	e.opts.Delete = func(ctx context.Context, step *model.Step) error {
		deleted = append(deleted, step.Attempt)
		return remove(ctx, step)
	}
	sweepAt := func(at time.Duration) {
		t.Helper()
		e.now = start.Add(at)
		require.NoError(t, e.Sweep(t.Context()))
	}
	const day = 24 * time.Hour
	sweepAt(1000 * day)
	assert.Len(t, e.keys(), 2, "they are kept for ever")

	e.opts.Keep = 90 * day
	sweepAt(90 * day)
	assert.Len(t, e.keys(), 2)
	e.opts.NoSweep = true
	sweepAt(200 * day)
	assert.Len(t, e.keys(), 2)
	e.opts.NoSweep = false
	sweepAt(90*day + time.Minute)
	assert.Equal(t, []string{e.object().Key}, e.keys(), "the other attempt was sealed later")
	assert.Equal(t, []int{1}, deleted)
	assert.Equal(t, text(lines(e.step, 0, 100)), e.text(e.logs))
	assert.False(t, e.loaded().LogDeleted, "it is that of the last attempt")
	assert.Zero(t, e.loaded().LogExpired)
	sweepAt(91 * day)
	assert.Equal(t, []int{1, 2}, deleted)
	assert.Empty(t, e.keys())
	assert.Empty(t, e.text(e.logs))
	assert.InDelta(t, 2, testutil.ToFloat64(e.expired), 0)
	rows, err := e.db.LogObjectsDead(t.Context(), 0, 10)
	require.NoError(t, err)
	assert.Empty(t, rows, "no row is left")
	require.NoError(t, e.Sweep(t.Context()))

	assert.True(t, e.loaded().LogDeleted)
	assert.Equal(t, e.now.Unix(), e.loaded().LogExpired)
}

func (e *env) loaded() *model.Step {
	e.t.Helper()
	step, err := e.db.StepLoad(e.step.PipelineID, e.step.ID)
	require.NoError(e.t, err)
	return step
}

// forgetting deletes logs as the server does.
func (e *env) forgetting() func(context.Context, *model.Step) error {
	return explain.ForgetDeleted(e.logs, explain.New(e.logs, explain.Options{}), e.db, events.NewHub(events.Options{})).LogDelete
}

// The time a log is kept counts from the end of its step, also if it was let go
// days later.
func TestExpireCountsFromTheEnd(t *testing.T) {
	const day = 24 * time.Hour
	for _, own := range []bool{true, false} { // the step has an end of its own
		e := newEnv(t, "file")
		e.opts.Keep, e.opts.Delete = 90*day, e.forgetting()
		end := e.now
		e.ended()
		if !own {
			e.step.Finished = 0
			require.NoError(t, e.db.StepUpdate(e.step))
		}
		e.add(0, 10)
		e.now = end.Add(scanFor + time.Hour)
		assert.Empty(t, e.scanned())
		require.Equal(t, 1, e.count(outcomeLeft))
		e.now = end.Add(90*day - time.Minute)
		require.NoError(t, e.Sweep(t.Context()))
		assert.FileExists(t, e.file())
		e.now = end.Add(90*day + time.Minute)
		require.NoError(t, e.Sweep(t.Context()))
		assert.NoFileExists(t, e.file())
		gone := explain.GoneOf(e.loaded())
		assert.Equal(t, e.now.UTC().Format(time.RFC3339), gone.ExpiredAt)
		assert.Equal(t, 90, gone.KeptDays)
	}
}

// endedAt has the step and the pipeline end at these times, as their agent tells.
func (e *env) endedAt(step, pipeline int64) {
	e.t.Helper()
	now := e.now
	e.now = time.Unix(pipeline, 0)
	e.ended()
	e.now = now
	e.step.Finished = step
	require.NoError(e.t, e.db.StepUpdate(e.step))
}

// An end that cannot be right, as the clock of the agent is wrong, is not what the
// time a log is kept counts from, nor is it told.
func TestExpireOfAWrongClock(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Now().Add(time.Hour)
	past, future := int64(100), now.Add(1000*day).Unix()
	step, pipeline := now.Add(-20*time.Minute).Unix(), now.Add(-10*time.Minute).Unix()
	for name, tc := range map[string]struct{ step, pipeline, want int64 }{
		"right":                   {step, pipeline, step},
		"step behind":             {past, pipeline, pipeline},
		"step ahead":              {future, pipeline, pipeline},
		"both behind":             {past, past, now.Unix()},
		"both ahead":              {future, future, now.Unix()},
		"no end, pipeline behind": {0, past, now.Unix()},
	} {
		for _, left := range []bool{false, true} { // the log has no first lines, and stays
			t.Run(fmt.Sprintf("%s, left: %t", name, left), func(t *testing.T) {
				e := newEnv(t, "file")
				e.now = now
				e.opts.Keep, e.opts.Delete = 90*day, e.forgetting()
				e.endedAt(tc.step, tc.pipeline)
				from := 0
				if left {
					from = 5
				}
				e.add(from, 10)
				require.NoError(t, e.run(0))
				rows, err := e.db.LogObjectsOld(t.Context(), now.Unix()+1, 0, 10)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				assert.Equal(t, tc.want, rows[0].Ended)

				for _, after := range []time.Duration{time.Minute, 90*day - time.Minute} {
					e.now = time.Unix(tc.want, 0).Add(after)
					require.NoError(t, e.Sweep(t.Context()))
					assert.NotEmpty(t, e.text(e.logs))
				}
				e.now = time.Unix(tc.want, 0).Add(90*day + time.Minute)
				require.NoError(t, e.Sweep(t.Context()))
				assert.Empty(t, e.text(e.logs))
				assert.Equal(t, 90, explain.GoneOf(e.loaded()).KeptDays)
			})
		}
	}
}

// The scan goes by when the server learned of the end of a pipeline: with a clock
// that is far behind no log is let go early, with one that is far ahead none is
// left for years.
func TestScanWithAWrongClock(t *testing.T) {
	for name, end := range map[string]int64{"behind": 100, "ahead": time.Now().Add(10000 * time.Hour).Unix()} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			e.endedAt(end, end)
			e.add(0, 10)
			e.now = time.Now()
			assert.Empty(t, e.scanned(), "lines may still come")
			assert.Less(t, e.after, e.step.ID)
			e.now = time.Now().Add(time.Hour)
			assert.Equal(t, []string{e.key(1)}, e.scanned())
			assert.Zero(t, e.count(outcomeLeft))
			assert.Less(t, e.after, e.step.ID)
			e.now = time.Now().Add(scanFor + time.Hour)
			assert.Empty(t, e.scanned())
			assert.Equal(t, 1, e.count(outcomeLeft))
			assert.Equal(t, e.step.ID, e.after)
			rows, err := e.db.LogObjectsOld(t.Context(), e.now.Unix()+1, 0, 10)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			assert.Equal(t, e.now.Unix(), rows[0].Ended)
		})
	}
}

// Nor are missing lines given up early.
func TestGapWithAWrongClock(t *testing.T) {
	for name, end := range map[string]int64{"behind": 100, "ahead": time.Now().Add(10000 * time.Hour).Unix()} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "file")
			e.endedAt(end, end)
			e.add(0, 10)
			e.add(20, 10)
			e.now = time.Now()
			require.NoError(t, e.run(0))
			assert.Equal(t, 1, e.count(outcomeGap))
			assert.Nil(t, e.object())
			e.now = time.Now().Add(time.Hour)
			require.NoError(t, e.run(0))
			assert.NotNil(t, e.object())
		})
	}
}

// A log that the scan lets go is kept from the end of its step on, not from that of
// the pipeline.
func TestScanKeepsTheEndOfTheStep(t *testing.T) {
	e := newEnv(t, "file")
	end := e.now.Unix()
	e.now = e.now.Add(2 * time.Hour)
	e.endedAt(end, e.now.Unix())
	e.add(0, 10)
	e.now = e.now.Add(scanFor + time.Hour)
	assert.Empty(t, e.scanned())
	rows, err := e.db.LogObjectsOld(t.Context(), e.now.Unix(), 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, end, rows[0].Ended)
}

// brokenLogs fail to delete the log of a step.
type brokenLogs struct {
	service_log.Service
	step int64
}

func (l *brokenLogs) LogDelete(ctx context.Context, step *model.Step) error {
	if step.ID == l.step {
		return errors.New("not now")
	}
	return l.Service.LogDelete(ctx, step)
}

// A log that cannot be deleted holds up no other, and is deleted later: one that
// was sealed, with later lines in the log store, and one that stayed there.
func TestExpireFailsAndGoesOn(t *testing.T) {
	for _, left := range []bool{false, true} {
		t.Run(fmt.Sprintf("left: %t", left), func(t *testing.T) {
			e := newEnv(t, "file")
			broken := &brokenLogs{Service: e.inner, step: e.step.ID}
			e.logs = chunked.New(broken, e.db, e.blobs)
			e.restart()
			e.batch = 1
			from := 0
			if left {
				from = 5
			}
			e.ended()
			e.add(from, 10)
			require.NoError(t, e.run(0))
			e.add(15, 5)
			first := e.step
			for range 2 {
				e.addStep()
				e.ended()
				e.add(0, 10)
				require.NoError(t, e.run(0))
			}
			e.opts.Keep, e.opts.Delete = time.Hour, e.forgetting()
			e.now = e.now.Add(2 * time.Hour)
			for range 2 {
				require.ErrorContains(t, e.Sweep(t.Context()), "not now")
				assert.Empty(t, e.text(e.logs))
				assert.InDelta(t, 2, testutil.ToFloat64(e.expired), 0)
			}
			broken.step = 0
			require.NoError(t, e.Sweep(t.Context()))
			e.step = first
			assert.NoFileExists(t, e.file())
			assert.Empty(t, e.text(e.logs))
			assert.Empty(t, e.keys())
			assert.InDelta(t, 3, testutil.ToFloat64(e.expired), 0)
		})
	}
}

// Many old logs do not take the time to delete their objects: each sweep makes
// room.
func TestExpireLeavesTime(t *testing.T) {
	e := newEnv(t, "file")
	const count = 8
	for i := range count {
		if i > 0 {
			e.addStep()
		}
		e.ended()
		e.add(0, 10)
		require.NoError(t, e.run(0))
	}
	remove := e.forgetting()
	e.opts.Keep = time.Hour
	e.opts.Delete = func(ctx context.Context, step *model.Step) error {
		time.Sleep(400 * time.Millisecond)
		return remove(ctx, step)
	}
	e.now = e.now.Add(2 * time.Hour)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	require.NoError(t, e.Sweep(ctx))
	left := len(e.keys())
	assert.Positive(t, left)
	assert.Less(t, left, count)
	assert.InDelta(t, count-left, testutil.ToFloat64(e.expired), 0, "the objects of those expired are deleted")
	e.opts.Delete = remove
	require.NoError(t, e.Sweep(t.Context()))
	assert.Empty(t, e.keys())
}

// A log that is let go, but whose row cannot be written, is tried again, also after
// the time in which it is looked for.
func TestLeaveFails(t *testing.T) {
	e := newEnv(t, "file")
	e.ended()
	e.add(0, 10)
	e.now = e.now.Add(scanFor + time.Hour)
	e.db.leaving = errors.New("away")
	require.ErrorIs(t, e.Scan(t.Context()), e.db.leaving)
	e.now = e.now.Add(2 * tellFor)
	require.ErrorIs(t, e.Scan(t.Context()), e.db.leaving)
	assert.Zero(t, e.count(outcomeLeft))
	e.db.leaving = nil
	require.NoError(t, e.Scan(t.Context()))
	assert.Equal(t, 1, e.count(outcomeLeft))
	assert.Equal(t, e.step.ID, e.after)

	// nor is it lost of a log that cannot be sealed
	e.addStep()
	e.ended()
	e.add(5, 10)
	e.db.leaving = errors.New("away")
	require.ErrorIs(t, e.run(0), e.db.leaving)
}

// A log without its first lines stays where it is, and is deleted there; one that
// got them later is sealed, and deleted as others are.
func TestExpirePartial(t *testing.T) {
	for _, kind := range []string{"file", "database"} {
		for _, completed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, completed: %t", kind, completed), func(t *testing.T) {
				e := newEnv(t, kind)
				e.opts.Keep, e.opts.Delete = 90*24*time.Hour, e.logs.LogDelete
				e.add(5, 10)
				e.ended()
				require.NoError(t, e.run(0))
				require.NoError(t, e.run(0))
				require.Equal(t, 2, e.count(outcomePartial))
				rows, err := e.db.LogObjectsOld(t.Context(), e.now.Unix()+1, 0, 10)
				require.NoError(t, err)
				require.Len(t, rows, 1, "told once")
				require.Equal(t, model.LogObjectLeft, rows[0].State)
				if completed {
					e.now = e.now.Add(time.Hour)
					require.NoError(t, e.inner.LogDelete(t.Context(), e.step))
					e.add(0, 15)
					require.NoError(t, e.run(0))
					require.NotNil(t, e.object())
					rows, err = e.db.LogObjectsOld(t.Context(), e.now.Unix()+1, 0, 10)
					require.NoError(t, err)
					require.Len(t, rows, 1, "one row, that of the object")
					require.Equal(t, model.LogObjectSealed, rows[0].State)
				}
				e.now = time.Unix(rows[0].Ended, 0).Add(e.opts.Keep + time.Minute)
				require.NoError(t, e.Sweep(t.Context()))
				assert.Empty(t, e.text(e.logs))
				assert.Empty(t, e.text(e.inner))
				assert.Empty(t, e.keys())
			})
		}
	}
}

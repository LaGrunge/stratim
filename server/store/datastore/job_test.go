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

package datastore

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func newJob(kind, key string, runAt int64) *model.Job {
	return &model.Job{
		Kind: kind, Key: key, Payload: []byte(`{"n":1}`), State: model.JobPending,
		RunAt: runAt, Created: runAt, Updated: runAt,
	}
}

func TestJobEnqueueOnce(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	created, err := store.JobEnqueue(newJob("parse", "step-1", 100))
	require.NoError(t, err)
	assert.True(t, created)

	again := newJob("parse", "step-1", 50)
	again.Payload = []byte(`{"n":2}`)
	created, err = store.JobEnqueue(again)
	require.NoError(t, err)
	assert.False(t, created, "the same key is queued once")
	// the first stays as it was queued
	jobs, err := store.JobsClaim([]string{"parse"}, 99, 1000, 10, false)
	require.NoError(t, err)
	assert.Empty(t, jobs, "not at the turn of the duplicate")
	jobs, err = store.JobsClaim([]string{"parse"}, 100, 1000, 10, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.JSONEq(t, `{"n":1}`, string(jobs[0].Payload))
	held, err := store.JobDone(jobs[0])
	require.NoError(t, err)
	require.True(t, held)
	created, err = store.JobEnqueue(newJob("parse", "step-1", 300))
	require.NoError(t, err)
	assert.True(t, created, "a job done is queued anew")

	created, err = store.JobEnqueue(newJob("upload", "step-1", 100))
	require.NoError(t, err)
	assert.True(t, created, "another kind's key is another")

	count, err := store.JobsCount()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count[model.JobPending])
}

// Keys are told apart byte for byte on every store, whatever their
// collation, and of any length.
func TestJobKeysExact(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	long := strings.Repeat("x", 300)
	for _, key := range []string{"k", "K", "k ", "ké", "ke", long, long + "y"} {
		created, err := store.JobEnqueue(newJob("parse", key, 100))
		require.NoError(t, err)
		assert.True(t, created, "%q is a key of its own", key)
	}
	jobs, err := store.JobsClaim([]string{"parse"}, 100, 1000, 100, false)
	require.NoError(t, err)
	keys := make([]string, 0, len(jobs))
	for _, job := range jobs {
		keys = append(keys, job.Key)
	}
	assert.ElementsMatch(t, []string{"k", "K", "k ", "ké", "ke", long, long + "y"}, keys, "kept as queued")
}

func TestJobsClaimDueInOrder(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	for i, runAt := range []int64{300, 100, 200, 900} {
		_, err := store.JobEnqueue(newJob("parse", fmt.Sprint("k", i), runAt))
		require.NoError(t, err)
	}
	_, err := store.JobEnqueue(newJob("other", "k", 50))
	require.NoError(t, err)

	jobs, err := store.JobsClaim([]string{"parse"}, 500, 2000, 10, false)
	require.NoError(t, err)
	require.Len(t, jobs, 3, "the due ones of the kind, not the later one nor another kind")
	assert.Equal(t, []string{"k1", "k2", "k0"}, []string{jobs[0].Key, jobs[1].Key, jobs[2].Key})
	for _, job := range jobs {
		assert.Equal(t, model.JobRunning, job.State)
		assert.Equal(t, int64(2000), job.RunAt)
		assert.Equal(t, 1, job.Attempts)
		assert.JSONEq(t, `{"n":1}`, string(job.Payload))
	}

	again, err := store.JobsClaim([]string{"parse"}, 600, 2000, 10, false)
	require.NoError(t, err)
	assert.Empty(t, again, "leased jobs are not taken again")

	limited, err := store.JobsClaim([]string{"parse", "other"}, 1000, 3000, 1, false)
	require.NoError(t, err)
	require.Len(t, limited, 1)
	assert.Equal(t, "other", limited[0].Kind)
}

func TestJobLeaseExpiredTakenAgain(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	_, err := store.JobEnqueue(newJob("parse", "k", 100))
	require.NoError(t, err)
	first, err := store.JobsClaim([]string{"parse"}, 100, 1000, 1, false)
	require.NoError(t, err)
	require.Len(t, first, 1)

	// the server that took it stopped: its lease expires
	second, err := store.JobsClaim([]string{"parse"}, 1001, 2000, 1, false)
	require.NoError(t, err)
	require.Len(t, second, 1)
	assert.Equal(t, 2, second[0].Attempts)
	assert.Zero(t, first[0].Failures, "taken while pending")
	assert.Equal(t, 1, second[0].Failures, "the lease expired is a failure")

	// the first run's writes are fenced off
	held, err := store.JobDone(first[0])
	require.NoError(t, err)
	assert.False(t, held)
	held, err = store.JobRetry(first[0], 5000, 1500, 1, "late")
	require.NoError(t, err)
	assert.False(t, held)
	held, err = store.JobFail(first[0], 1500, 1, "late")
	require.NoError(t, err)
	assert.False(t, held)
	none, err := store.JobsClaim([]string{"parse"}, 1500, 5000, 1, false)
	require.NoError(t, err)
	assert.Empty(t, none, "the second lease holds")

	held, err = store.JobDone(second[0])
	require.NoError(t, err)
	assert.True(t, held)
	count, err := store.JobsCount()
	require.NoError(t, err)
	assert.Empty(t, count, "a job done is deleted")
}

func TestJobRetryFailRequeuePurge(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	_, err := store.JobEnqueue(newJob("parse", "k", 100))
	require.NoError(t, err)
	jobs, err := store.JobsClaim([]string{"parse"}, 100, 1000, 1, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)

	held, err := store.JobRetry(jobs[0], 500, 200, 1, "boom")
	require.NoError(t, err)
	require.True(t, held)
	none, err := store.JobsClaim([]string{"parse"}, 400, 1000, 1, false)
	require.NoError(t, err)
	assert.Empty(t, none, "not before its retry")
	jobs, err = store.JobsClaim([]string{"parse"}, 500, 1000, 1, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, 2, jobs[0].Attempts)
	assert.Equal(t, 1, jobs[0].Failures, "kept as the retry wrote it")
	assert.Equal(t, "boom", jobs[0].Error)

	held, err = store.JobFail(jobs[0], 600, 2, "given up")
	require.NoError(t, err)
	require.True(t, held)
	none, err = store.JobsClaim([]string{"parse"}, 10000, 20000, 1, false)
	require.NoError(t, err)
	assert.Empty(t, none, "a failed job is not run")

	// queued again: runs anew, with the new payload, its failures counted
	// anew and its attempts not, the fencing token only growing
	requeued := newJob("parse", "k", 700)
	requeued.Payload = []byte(`{"n":2}`)
	created, err := store.JobEnqueue(requeued)
	require.NoError(t, err)
	assert.True(t, created)
	jobs, err = store.JobsClaim([]string{"parse"}, 700, 1000, 1, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, 3, jobs[0].Attempts)
	assert.Zero(t, jobs[0].Failures)
	assert.JSONEq(t, `{"n":2}`, string(jobs[0].Payload))
	assert.Empty(t, jobs[0].Error)
	held, err = store.JobFail(jobs[0], 800, 1, "again")
	require.NoError(t, err)
	require.True(t, held)

	n, err := store.JobsPurge(800, 10)
	require.NoError(t, err)
	assert.Zero(t, n, "kept until before")
	n, err = store.JobsPurge(801, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
}

// Two servers claiming at once never take the same job: on MariaDB and
// Postgres by skipping the rows the other locked, on SQLite one write at
// a time.
func TestJobsClaimConcurrent(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()
	if store.engine.Dialect().URI().DBType != schemas.SQLITE {
		store.engine.SetMaxOpenConns(8)
	}

	const total = 200
	for i := range total {
		_, err := store.JobEnqueue(newJob("parse", fmt.Sprint("k", i), int64(i)))
		require.NoError(t, err)
	}

	var mu sync.Mutex
	taken := make(map[int64]int)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for {
				jobs, err := store.JobsClaim([]string{"parse"}, 1000, 5000, 7, false)
				if !assert.NoError(t, err) {
					return
				}
				if len(jobs) == 0 {
					return
				}
				mu.Lock()
				for _, job := range jobs {
					taken[job.ID]++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	assert.Len(t, taken, total, "every job taken")
	for id, n := range taken {
		assert.Equal(t, 1, n, "job %d taken once", id)
	}
}

// Pending jobs come before running ones whose lease expired, each the
// earliest first.
func TestJobsClaimPendingFirst(t *testing.T) {
	store, closer := newTestStore(t, new(model.Job))
	defer closer()

	_, err := store.JobEnqueue(newJob("parse", "old", 10))
	require.NoError(t, err)
	leased, err := store.JobsClaim([]string{"parse"}, 10, 20, 1, false)
	require.NoError(t, err)
	require.Len(t, leased, 1)
	for _, key := range []string{"p2", "p1"} {
		runAt := int64(200)
		if key == "p1" {
			runAt = 100
		}
		_, err := store.JobEnqueue(newJob("parse", key, runAt))
		require.NoError(t, err)
	}

	jobs, err := store.JobsClaim([]string{"parse"}, 500, 1000, 2, false)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	assert.Equal(t, []string{"p1", "p2"}, []string{jobs[0].Key, jobs[1].Key})
	jobs, err = store.JobsClaim([]string{"parse"}, 500, 1000, 2, false)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, "old", jobs[0].Key)
	assert.Equal(t, 2, jobs[0].Attempts)
}

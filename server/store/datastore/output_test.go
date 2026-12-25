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
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// outputEnv is a store with a step of repo 1 that declares outputs.
type outputEnv struct {
	*storage
	t    *testing.T
	step *model.Step
}

func newOutputEnv(t *testing.T) *outputEnv {
	s, closer := newTestStore(t, new(model.Step), new(model.Workflow), new(model.Pipeline), new(model.PipelineConfig), new(model.Config), new(model.LogEntry),
		new(model.ForgeStatus), new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult),
		new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.Blob), new(model.FileSet), new(model.FileEntry), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.Repo))
	t.Cleanup(closer)
	_, err := s.engine.Insert(&model.Repo{ID: 1, FullName: "o/r", ForgeRemoteID: "1"})
	require.NoError(t, err)
	env := &outputEnv{storage: s, t: t}
	pipeline := &model.Pipeline{RepoID: 1, Number: 1}
	_, err = s.engine.Insert(pipeline)
	require.NoError(t, err)
	require.NoError(t, s.wfAdd(&model.Workflow{PipelineID: pipeline.ID, PID: 1, State: model.StatusRunning}))
	env.step = env.addStep(pipeline.ID, 2)
	return env
}

func (s storage) wfAdd(w *model.Workflow) error {
	_, err := s.engine.Insert(w)
	return err
}

func (env *outputEnv) addStep(pipelineID int64, pid int) *model.Step {
	step := &model.Step{PipelineID: pipelineID, PID: pid, PPID: 1, UUID: fmt.Sprint("step-", pid), State: model.StatusRunning}
	_, err := env.engine.Insert(step)
	require.NoError(env.t, err)
	return step
}

func (env *outputEnv) declare(step *model.Step, names ...string) {
	var rows []*model.StepOutput
	for _, name := range names {
		rows = append(rows, &model.StepOutput{PipelineID: step.PipelineID, StepID: step.ID, Attempt: 1, Name: name, State: model.OutputPending, Keep: 100, Created: 1000})
	}
	require.NoError(env.t, env.OutputsDeclare(rows))
}

// blob keeps a blob of repo 1 with a content named as its SHA-256.
func (env *outputEnv) blob(sum string, state model.BlobState, created int64) *model.Blob {
	b := &model.Blob{Key: fmt.Sprint("k-", sum, state, created), SHA256: sum, Size: 10, RepoID: 1, StoreID: "s", StepID: env.step.ID, Attempt: 1, State: state, Created: created}
	require.NoError(env.t, env.BlobsCreate([]*model.Blob{b}, model.BlobLimit{Files: 1000, Size: 10000}))
	return b
}

func (env *outputEnv) state(b *model.Blob) model.BlobState {
	got, err := env.BlobGet(b.ID)
	require.NoError(env.t, err)
	return got.State
}

func kept(name string, files ...string) *model.OutputResult {
	r := &model.OutputResult{Name: name, State: model.OutputKept, Digest: strings.Join(files, "+")}
	for _, sum := range files {
		r.Files = append(r.Files, model.OutputFile{Path: "dir/" + sum, SHA256: sum, Size: 10, Mode: 0o644})
	}
	return r
}

func (env *outputEnv) publish(step *model.Step, repo int64, results ...*model.OutputResult) ([]string, error) {
	return env.OutputsPublish(env.t.Context(), model.BlobScope{StoreID: "s", RepoID: repo, StepID: step.ID}, step.ID, 1, results, 2000)
}

func TestOutputsPublish(t *testing.T) {
	env := newOutputEnv(t)
	env.declare(env.step, "packages", "logs", "cores")
	env.declare(env.step, "packages") // again, as a workflow handed out again
	a, b := env.blob("aa", model.BlobStored, 1), env.blob("bb", model.BlobStored, 1)

	missing, err := env.publish(env.step, 1, kept("packages", "aa", "bb", "cc"), &model.OutputResult{Name: "logs", State: model.OutputEmpty})
	require.NoError(t, err)
	assert.Equal(t, []string{"cc"}, missing)
	rows, err := env.OutputsOfStep(env.step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	for _, o := range rows {
		assert.Equal(t, model.OutputPending, o.State, "all or none")
	}
	assert.Equal(t, model.BlobStored, env.state(a))

	publish := func() ([]string, error) {
		return env.publish(env.step, 1, kept("packages", "aa", "bb"), &model.OutputResult{Name: "logs", State: model.OutputEmpty})
	}
	for range 2 { // the answer of the first lost
		missing, err = publish()
		require.NoError(t, err)
		assert.Empty(t, missing)
	}
	assert.Equal(t, model.BlobReady, env.state(a))
	assert.Equal(t, model.BlobReady, env.state(b))
	rows, err = env.OutputsOfPipeline(env.step.PipelineID)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.Equal(t, model.OutputEmpty, rows[1].State, "logs")
	assert.Equal(t, model.OutputPending, rows[2].State, "cores")
	got := rows[0] // as declared, not by name
	assert.Empty(t, got.Path, "it has two files")
	assert.Equal(t, model.OutputKept, got.State)
	assert.Equal(t, 2, got.Files)
	assert.EqualValues(t, 20, got.Size)
	assert.EqualValues(t, 2100, got.Expires)
	count, err := env.engine.Count(new(model.FileSet))
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "one set")

	files, err := env.FileSetFiles(got.SetID, 0, 1)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "dir/aa", files[0].Path)
	assert.Equal(t, a.Key, files[0].Key)
	files, err = env.FileSetFiles(got.SetID, files[0].ID, 10)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "dir/bb", files[0].Path)
	file, err := env.FileSetFile(got.SetID, "dir/bb")
	require.NoError(t, err)
	assert.Equal(t, "bb", file.SHA256)
	_, err = env.FileSetFile(got.SetID, "dir/BB")
	require.ErrorIs(t, err, types.ErrRecordNotExist)

	_, err = env.publish(env.step, 1, kept("packages", "aa"))
	require.ErrorIs(t, err, types.ErrOutputSettled)
	_, err = env.publish(env.step, 1, kept("other", "aa"))
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	_, err = env.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 1}, env.step.ID, 2, []*model.OutputResult{kept("cores", "aa")}, 2000)
	require.ErrorIs(t, err, types.ErrStepAttemptOver, "of another attempt")
	_, err = env.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 1}, env.step.ID+100, 1, []*model.OutputResult{kept("cores", "aa")}, 2000)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
}

// An output of one file has its path, and what it is kept after is as it was
// declared.
func TestOutputsPath(t *testing.T) {
	env := newOutputEnv(t)
	long := strings.Repeat("я", 500)
	require.NoError(t, env.OutputsDeclare([]*model.StepOutput{
		{PipelineID: env.step.PipelineID, StepID: env.step.ID, Attempt: 1, Name: "cores", When: "failure", State: model.OutputPending, Keep: 100},
		{PipelineID: env.step.PipelineID, StepID: env.step.ID, Attempt: 1, Name: "logs", When: "always", State: model.OutputPending, Keep: 100},
	}))
	env.blob("aa", model.BlobStored, 1)
	core := kept("cores", "aa")
	core.Files[0].Path = long
	missing, err := env.publish(env.step, 1, core, &model.OutputResult{Name: "logs", State: model.OutputEmpty})
	require.NoError(t, err)
	require.Empty(t, missing)
	rows, err := env.OutputsOfStep(env.step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, long, rows[0].Path)
	assert.Equal(t, "failure", rows[0].When)
	assert.Empty(t, rows[1].Path)
	assert.Equal(t, "always", rows[1].When)
}

// By attempt, then in the order of the config, in whatever order they came.
func TestOutputsOfStepOrder(t *testing.T) {
	env := newOutputEnv(t)
	other := env.addStep(env.step.PipelineID, 9)
	for _, o := range []*model.StepOutput{
		{StepID: env.step.ID, Attempt: 2, Name: "b"},
		{StepID: other.ID, Attempt: 1, Name: "x"},
		{StepID: env.step.ID, Attempt: 1, Name: "z"},
		{StepID: env.step.ID, Attempt: 2, Name: "a"},
		{StepID: env.step.ID, Attempt: 1, Name: "c"},
	} {
		o.PipelineID, o.State = env.step.PipelineID, model.OutputPending
		_, err := env.engine.Insert(o)
		require.NoError(t, err)
	}
	rows, err := env.OutputsOfStep(env.step.ID)
	require.NoError(t, err)
	var got []string
	for _, o := range rows {
		got = append(got, fmt.Sprint(o.Attempt, o.Name))
	}
	assert.Equal(t, []string{"1z", "1c", "2b", "2a"}, got)
}

func TestOutputsOfWorkflows(t *testing.T) {
	env := newOutputEnv(t)
	other := &model.Pipeline{RepoID: 1, Number: 2}
	_, err := env.engine.Insert(other)
	require.NoError(t, err)
	var workflows []*model.Workflow
	for _, w := range []*model.Workflow{{PipelineID: env.step.PipelineID, PID: 5}, {PipelineID: other.ID, PID: 1}} {
		require.NoError(t, env.wfAdd(w))
		workflows = append(workflows, w)
	}
	first := &model.Workflow{}
	_, err = env.engine.Where("pipeline_id = ? AND pid = 1", env.step.PipelineID).Get(first)
	require.NoError(t, err)
	env.blob("aa", model.BlobStored, 1)
	env.blob("bb", model.BlobStored, 1)
	second := env.addStep(env.step.PipelineID, 3)
	env.declare(env.step, "packages", "logs", "none")
	env.declare(second, "packages")
	for _, publish := range []func() ([]string, error){
		func() ([]string, error) {
			return env.publish(env.step, 1, kept("packages", "aa", "bb"), kept("logs", "aa"), &model.OutputResult{Name: "none", State: model.OutputFailed})
		},
		func() ([]string, error) { return env.publish(second, 1, kept("packages", "bb")) },
	} {
		missing, err := publish()
		require.NoError(t, err)
		require.Empty(t, missing)
	}

	// of the workflows of another number in the pipeline, and of the number in
	// another pipeline, there are none
	ids := []int64{workflows[0].ID, workflows[1].ID, first.ID, 9999}
	counts, err := env.OutputsOfWorkflows(ids, 2099)
	require.NoError(t, err)
	assert.Equal(t, []*model.WorkflowFiles{{WorkflowID: first.ID, Files: 4, Size: 40}}, counts)
	// a workflow has those of the steps it took over too
	restarted := &model.Workflow{PipelineID: other.ID, PID: 2, ReusedSteps: []*model.ReusedStep{{StepID: second.ID}, {StepID: env.step.ID}, {StepID: 999}}}
	require.NoError(t, env.wfAdd(restarted))
	counts, err = env.OutputsOfWorkflows([]int64{restarted.ID, first.ID}, 2099)
	require.NoError(t, err)
	assert.Equal(t, []*model.WorkflowFiles{{WorkflowID: first.ID, Files: 4, Size: 40}, {WorkflowID: restarted.ID, Files: 4, Size: 40}}, counts)
	of, err := env.OutputsOfSteps([]int64{second.ID, 999, env.step.ID})
	require.NoError(t, err)
	names := []string{}
	for _, o := range of {
		names = append(names, fmt.Sprint(o.StepID == second.ID, " ", o.Name))
	}
	assert.Equal(t, []string{"true packages", "false packages", "false logs", "false none"}, names, "as asked")
	counts, err = env.OutputsOfWorkflows(append(ids, restarted.ID), 2100)
	require.NoError(t, err)
	assert.Empty(t, counts, "expired")
	counts, err = env.OutputsOfWorkflows(nil, 0)
	require.NoError(t, err)
	assert.Empty(t, counts)
}

func TestBlobsFindInScope(t *testing.T) {
	env := newOutputEnv(t)
	env.declare(env.step, "a")
	a := env.blob("aa", model.BlobStored, 1)
	_, err := env.publish(env.step, 1, kept("a", "aa"))
	require.NoError(t, err)
	waiting := env.blob("bb", model.BlobPending, 50)
	env.blob("cc", model.BlobDead, 50)

	find := func(scope model.BlobScope, since int64) (ids []int64) {
		found, err := env.BlobsFind(scope, []string{"aa", "bb", "cc"}, since)
		require.NoError(t, err)
		for _, b := range found {
			ids = append(ids, b.ID)
		}
		return ids
	}
	assert.Equal(t, []int64{a.ID, waiting.ID}, find(model.BlobScope{StoreID: "s", RepoID: 1, StepID: env.step.ID, Attempt: 1}, 50))
	assert.Equal(t, []int64{a.ID}, find(model.BlobScope{StoreID: "s", RepoID: 1, StepID: env.step.ID, Attempt: 2}, 50), "another run's to write")
	assert.Equal(t, []int64{a.ID}, find(model.BlobScope{StoreID: "s", RepoID: 1, StepID: env.step.ID + 1, Attempt: 1}, 50), "another step's to write")
	assert.Empty(t, find(model.BlobScope{StoreID: "other", RepoID: 1, StepID: env.step.ID, AnyRepo: true}, 0), "another store")
	assert.Equal(t, []int64{a.ID}, find(model.BlobScope{StoreID: "s", RepoID: 1}, 51))
	assert.Empty(t, find(model.BlobScope{StoreID: "s", RepoID: 2}, 0))
	assert.Equal(t, []int64{a.ID}, find(model.BlobScope{StoreID: "s", RepoID: 2, AnyRepo: true}, 0))

	// a set of the other repo has it: then it may
	other := env.addStep(env.step.PipelineID, 3)
	env.declare(other, "a")
	missing, err := env.publish(other, 2, kept("a", "aa"))
	require.NoError(t, err)
	assert.Equal(t, []string{"aa"}, missing)
	_, err = env.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 2, AnyRepo: true}, other.ID, 1, []*model.OutputResult{kept("a", "aa")}, 2000)
	require.NoError(t, err)
	assert.Equal(t, []int64{a.ID}, find(model.BlobScope{StoreID: "s", RepoID: 2}, 0))
}

// What reads before it writes does not fail as another server writes in between:
// SQLite would refuse it at once, and each time it is tried again.
func TestOutputsTxWhileAnotherWrites(t *testing.T) {
	servers := statsServers(t, new(model.Blob))
	_, err := servers[0].engine.Insert([]*model.Blob{{Key: "a", StoreID: "s", State: model.BlobDead}, {Key: "b", StoreID: "s", State: model.BlobPending}})
	require.NoError(t, err)
	group := new(errgroup.Group)
	require.NoError(t, servers[0].outputsTx(t.Context(), func(sess *xorm.Session) error {
		states, err := servers[0].lockStates(sess, "blobs", []int64{1})
		if err != nil {
			return err
		}
		assert.Equal(t, string(model.BlobDead), states[1])
		wrote := make(chan struct{})
		group.Go(func() error {
			defer close(wrote)
			_, err := servers[1].engine.Exec("UPDATE blobs SET created = created + 1 WHERE id = 2")
			return err
		})
		select {
		case <-wrote:
		case <-time.After(200 * time.Millisecond): // it waits for this one
		}
		return setStates(sess, "blobs", []int64{1}, string(model.BlobDeleted))
	}))
	require.NoError(t, group.Wait())
	left, err := servers[0].BlobsDead("s", 10)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// attemptOutput has a step of a workflow given to an agent declare an output,
// with a blob written for it and one that is not.
func attemptOutput(t *testing.T, s *storage) (*model.Workflow, *model.Step, []*model.Blob) {
	t.Helper()
	workflow := attemptGiven(t, s, 2)
	step := workflow.Children[0]
	require.NoError(t, s.OutputsDeclare([]*model.StepOutput{attemptDeclared(step, step.Attempt)}))
	blobs := []*model.Blob{attemptBlob(step, "own", model.BlobStored), attemptBlob(step, "late", model.BlobPending)}
	require.NoError(t, s.BlobsCreate(blobs, model.BlobLimit{Files: 2, Size: 20}))
	return workflow, step, blobs
}

func attemptDeclared(step *model.Step, attempt int) *model.StepOutput {
	return &model.StepOutput{PipelineID: step.PipelineID, StepID: step.ID, Attempt: attempt, Name: "a", State: model.OutputPending, Keep: 100, Created: 1}
}

func attemptBlob(step *model.Step, sum string, state model.BlobState) *model.Blob {
	return &model.Blob{Key: rand.Text(), SHA256: fmt.Sprint(sum, step.ID), Size: 10, RepoID: 1, StoreID: "s", StepID: step.ID, Attempt: step.Attempt, State: state, Created: 100}
}

func attemptPublish(t *testing.T, s *storage, step *model.Step) error {
	missing, err := s.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 1, StepID: step.ID, Attempt: step.Attempt}, step.ID, step.Attempt,
		[]*model.OutputResult{kept("a", fmt.Sprint("own", step.ID))}, 2000)
	assert.Empty(t, missing)
	return err
}

// What an attempt did not tell of failed with it, and nothing is written of it
// after; the next one starts anew, with as much to write.
func TestOutputsOfAnAttemptThatEnded(t *testing.T) {
	s := attemptServers(t)[0]
	workflow, step, blobs := attemptOutput(t, s)
	_, err := s.WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
	require.NoError(t, err)
	rows, err := s.OutputsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, model.OutputFailed, rows[0].State)
	assert.Equal(t, model.OutputAttemptOver, rows[0].Reason)

	require.ErrorIs(t, attemptPublish(t, s, step), types.ErrStepAttemptOver)
	limit := model.BlobLimit{Files: 2, Size: 20}
	require.ErrorIs(t, s.BlobsCreate([]*model.Blob{attemptBlob(step, "x", model.BlobPending)}, limit), types.ErrStepAttemptOver)
	other := attemptDeclared(step, 1)
	other.Name = "b"
	require.NoError(t, s.OutputsDeclare([]*model.StepOutput{other, attemptDeclared(step, 2)}))
	rows, err = s.OutputsOfStep(step.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2, "none of the one that ended")
	assert.Equal(t, 2, rows[1].Attempt)
	assert.Equal(t, model.OutputPending, rows[1].State)

	n, err := s.BlobsAbandon(0, 0, 100)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "its workflow runs still")
	late, err := s.BlobGet(blobs[1].ID)
	require.NoError(t, err)
	assert.Equal(t, model.BlobDead, late.State)

	next := attemptStored(t, s, workflow.ID).Children[0]
	mine := []*model.Blob{attemptBlob(next, "own", model.BlobStored), attemptBlob(next, "y", model.BlobPending)}
	require.NoError(t, s.BlobsCreate(mine, limit))
	n, err = s.BlobsAbandon(0, 0, 100)
	require.NoError(t, err)
	assert.Zero(t, n)
	require.NoError(t, attemptPublish(t, s, next))

	require.NoError(t, s.DeletePipeline(&model.Pipeline{ID: workflow.PipelineID, RepoID: 1}))
	for _, bean := range []any{new(model.StepOutput), new(model.WorkflowAttempt)} {
		n, err := s.engine.Count(bean)
		require.NoError(t, err)
		assert.Zero(t, n, "%T", bean)
	}
}

// An attempt that ends as its agent tells of its outputs: they are told of
// before it, or not at all.
func TestAttemptEndsAsItIsPublished(t *testing.T) {
	servers := attemptServers(t)
	before := 0
	for round := range 40 {
		workflow, step, _ := attemptOutput(t, servers[0])
		var published, created error
		atOnce(func() {
			_, err := servers[0].WorkflowAttemptEnd(workflow.ID, 1, model.AttemptAgentLost)
			assert.NoError(t, err)
		}, func() {
			time.Sleep(time.Duration(round%8) * 300 * time.Microsecond) // the end takes longer
			published = attemptPublish(t, servers[1], step)
		}, func() {
			created = servers[1].BlobsCreate([]*model.Blob{attemptBlob(step, "x", model.BlobPending)}, model.BlobLimit{Files: 9, Size: 90})
		})
		if created != nil {
			require.ErrorIs(t, created, types.ErrStepAttemptOver)
		}
		rows, err := servers[0].OutputsOfStep(step.ID)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		if published == nil {
			before++
			assert.Equal(t, model.OutputKept, rows[0].State)
			continue
		}
		require.ErrorIs(t, published, types.ErrStepAttemptOver)
		assert.Equal(t, model.OutputFailed, rows[0].State)
		ready, err := servers[0].engine.Where("step_id = ? AND state = ?", step.ID, model.BlobReady).Count(new(model.Blob))
		require.NoError(t, err)
		assert.Zero(t, ready)
	}
	t.Logf("%d of 40 were told of before the end", before)
}

func TestFileSetsExpire(t *testing.T) {
	env := newOutputEnv(t)
	other := env.addStep(env.step.PipelineID, 3)
	env.declare(env.step, "a")
	env.declare(other, "a")
	shared, own := env.blob("aa", model.BlobStored, 1), env.blob("bb", model.BlobStored, 1)
	_, err := env.publish(env.step, 1, kept("a", "aa", "bb"))
	require.NoError(t, err)
	_, err = env.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 1}, other.ID, 1, []*model.OutputResult{kept("a", "aa")}, 3000)
	require.NoError(t, err)

	expire := func(now int64) (rounds int) {
		for {
			more, err := env.FileSetsExpire(t.Context(), now, 1)
			require.NoError(t, err)
			if !more {
				return rounds
			}
			rounds++
		}
	}
	assert.Zero(t, expire(2099))
	assert.Equal(t, 3, expire(2100), "a file at a time, then the set")
	assert.Equal(t, model.BlobReady, env.state(shared))
	assert.Equal(t, model.BlobDead, env.state(own))
	size := func() int64 {
		size, _, err := env.BlobsSize(t.Context(), "s")
		require.NoError(t, err)
		return size
	}
	assert.EqualValues(t, 20, size(), "until it is deleted")

	dead, err := env.BlobsDead("other", 10)
	require.NoError(t, err)
	assert.Empty(t, dead)
	dead, err = env.BlobsDead("s", 10)
	require.NoError(t, err)
	require.Len(t, dead, 1)
	require.NoError(t, env.BlobForget(own.ID), "not before its object is deleted")
	require.NoError(t, env.BlobDeleted(own.ID))
	require.NoError(t, env.BlobDeleted(shared.ID), "not one in use")
	assert.Equal(t, model.BlobDeleted, env.state(own))
	assert.EqualValues(t, 10, size())
	deleted, err := env.BlobsDeleted("s", 1, 10)
	require.NoError(t, err)
	assert.Empty(t, deleted)
	deleted, err = env.BlobsDeleted("other", 2, 10)
	require.NoError(t, err)
	assert.Empty(t, deleted)
	deleted, err = env.BlobsDeleted("s", 2, 10)
	require.NoError(t, err)
	assert.Len(t, deleted, 1)
	require.NoError(t, env.BlobForget(dead[0].ID))
	require.NoError(t, env.BlobForget(dead[0].ID))
	require.NoError(t, env.BlobForget(shared.ID), "not one in use")
	assert.Equal(t, model.BlobReady, env.state(shared))
}

func TestBlobsAbandon(t *testing.T) {
	env := newOutputEnv(t)
	pending, stored := env.blob("aa", model.BlobPending, 10), env.blob("bb", model.BlobStored, 10)
	ready, recent := env.blob("cc", model.BlobReady, 10), env.blob("dd", model.BlobPending, 20)
	n, err := env.BlobsAbandon(20, 0, 100)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	assert.Equal(t, []model.BlobState{model.BlobDead, model.BlobDead, model.BlobReady, model.BlobPending},
		[]model.BlobState{env.state(pending), env.state(stored), env.state(ready), env.state(recent)})
	changed, err := env.BlobsStored([]int64{recent.ID, pending.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{recent.ID}, changed)
	assert.Equal(t, model.BlobStored, env.state(recent))
	assert.Equal(t, model.BlobDead, env.state(pending), "it does not come back")
}

func TestBlobsAbandonOfWorkflowsThatEnded(t *testing.T) {
	env := newOutputEnv(t)
	pending, stored := env.blob("aa", model.BlobPending, 10), env.blob("bb", model.BlobStored, 10)
	_, err := env.engine.Exec("UPDATE workflows SET finished = 100")
	require.NoError(t, err)
	n, err := env.BlobsAbandon(0, 100, 100)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = env.BlobsAbandon(0, 101, 100)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Equal(t, model.BlobDead, env.state(pending))
	assert.Equal(t, model.BlobStored, env.state(stored))

	of := env.blob("cc", model.BlobPending, 10)
	_, err = env.engine.ID(env.step.ID).Delete(new(model.Step))
	require.NoError(t, err)
	_, err = env.BlobsAbandon(0, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, model.BlobDead, env.state(of), "its step is gone")
}

func TestBlobsCreateLimit(t *testing.T) {
	env := newOutputEnv(t)
	limit := model.BlobLimit{Since: 10, Files: 3, Size: 40}
	give := func(step *model.Step, attempt int, created int64, sizes ...int64) error {
		var blobs []*model.Blob
		for _, size := range sizes {
			blobs = append(blobs, &model.Blob{
				Key: rand.Text(), SHA256: "aa", Size: size, RepoID: 1, StoreID: "s", StepID: step.ID, Attempt: attempt,
				State: model.BlobPending, Created: created,
			})
		}
		return env.BlobsCreate(blobs, limit)
	}
	require.ErrorIs(t, give(env.step, 1, 10, 20, 21), types.ErrBlobLimit)
	require.ErrorIs(t, give(env.step, 1, 10, 0, 0, 0, 0), types.ErrBlobLimit)
	require.NoError(t, give(env.step, 1, 10, 20, 20))
	require.ErrorIs(t, give(env.step, 1, 10, 1), types.ErrBlobLimit, "with those of the call before")
	require.NoError(t, give(env.step, 1, 10, 0))
	require.ErrorIs(t, give(env.step, 1, 10, 0), types.ErrBlobLimit)
	_, err := env.engine.Exec("UPDATE steps SET attempt = 2 WHERE id = ?", env.step.ID)
	require.NoError(t, err)
	require.NoError(t, give(env.step, 2, 10, 40), "another attempt")
	_, err = env.engine.Exec("UPDATE steps SET attempt = 1 WHERE id = ?", env.step.ID)
	require.NoError(t, err)
	require.NoError(t, give(env.addStep(env.step.PipelineID, 3), 1, 10, 40), "another step")
	require.ErrorIs(t, give(&model.Step{ID: 999}, 1, 10, 1), types.ErrRecordNotExist)
	limit.Since = 11
	require.NoError(t, give(env.step, 1, 11, 40), "those before are given up")
	total, pending, err := env.BlobsSize(t.Context(), "s")
	require.NoError(t, err)
	assert.EqualValues(t, 160, total)
	assert.EqualValues(t, 160, pending)
	total, _, err = env.BlobsSize(t.Context(), "other")
	require.NoError(t, err)
	assert.Zero(t, total)

	// two calls at once are counted both
	env.engine.SetMaxOpenConns(8)
	step := env.addStep(env.step.PipelineID, 4)
	if env.lockRows() == "" {
		return // one write at a time
	}
	results := make(chan error, 8)
	for range cap(results) {
		go func() { results <- give(step, 1, 11, 20) }()
	}
	given := 0
	for range cap(results) {
		if err := <-results; err == nil {
			given++
		} else {
			require.ErrorIs(t, err, types.ErrBlobLimit)
		}
	}
	assert.Equal(t, 2, given)
}

func TestOutputsDeclareAgain(t *testing.T) {
	env := newOutputEnv(t)
	declare := func(state model.OutputState, reason string, names ...string) {
		var rows []*model.StepOutput
		for _, name := range names {
			rows = append(rows, &model.StepOutput{PipelineID: 1, StepID: env.step.ID, Attempt: 1, Name: name, State: state, Reason: reason, Created: 1, Updated: 1})
		}
		require.NoError(t, env.OutputsDeclare(rows))
	}
	states := func() (states []model.OutputState) {
		rows, err := env.OutputsOfStep(env.step.ID)
		require.NoError(t, err)
		for _, o := range rows {
			states = append(states, o.State)
			assert.Equal(t, o.State == model.OutputFailed, o.Reason != "", "%s: %s", o.State, o.Reason)
		}
		return states
	}
	declare(model.OutputPending, "", "a")
	declare(model.OutputFailed, model.OutputAgentTooOld, "a", "b")
	assert.Equal(t, []model.OutputState{model.OutputFailed, model.OutputFailed}, states(), "to an agent that is not able to")
	declare(model.OutputPending, "", "a", "b", "c")
	assert.Equal(t, []model.OutputState{model.OutputPending, model.OutputPending, model.OutputPending}, states(), "to one that is")

	_, err := env.publish(env.step, 1, &model.OutputResult{Name: "a", State: model.OutputEmpty}, &model.OutputResult{Name: "b", State: model.OutputFailed, Reason: "no space"})
	require.NoError(t, err)
	told := []model.OutputState{model.OutputEmpty, model.OutputFailed, model.OutputPending}
	declare(model.OutputPending, "", "a", "b", "c")
	assert.Equal(t, told, states(), "what was told stays")

	// all or none
	rows := []*model.StepOutput{
		{PipelineID: 1, StepID: env.step.ID, Attempt: 1, Name: "d", State: model.OutputPending},
		{PipelineID: 1, StepID: env.step.ID, Attempt: 1, Name: "e", State: model.OutputPending},
		{PipelineID: 1, StepID: env.step.ID, Attempt: 1, Name: "e", State: model.OutputPending},
	}
	require.Error(t, env.OutputsDeclare(rows))
	assert.Equal(t, told, states())
}

// A step that tells of many files there already, and of a few new ones, does not
// wait for the blobs of others: were the new ones looked for by their state too,
// MariaDB would lock those of everybody.
func TestPublishLocksItsOwnBlobs(t *testing.T) {
	env := newOutputEnv(t)
	if env.lockRows() == "" {
		t.Skip("one write at a time")
	}
	const had, own = 900, 2
	var blobs []*model.Blob
	blob := func(sum string, state model.BlobState) string {
		blobs = append(blobs, &model.Blob{Key: sum, SHA256: sum, Size: 10, RepoID: 1, StoreID: "s", StepID: env.step.ID, State: state, Created: 1})
		return sum
	}
	var sums []string
	for i := range had {
		sums = append(sums, blob(fmt.Sprint("had", i), model.BlobReady))
	}
	for i := range 20000 { // so that the plans are those of a real table
		blob(fmt.Sprint("other", i), model.BlobReady)
	}
	for i := range own {
		sums = append(sums, blob(fmt.Sprint("own", i), model.BlobStored))
	}
	for i := range 100 {
		blob(fmt.Sprint("foreign", i), model.BlobStored)
	}
	for chunk := range slices.Chunk(blobs, 500) {
		_, err := env.engine.Insert(chunk)
		require.NoError(t, err)
	}
	if env.engine.Dialect().URI().DBType == schemas.MYSQL {
		_, err := env.engine.Exec("ANALYZE TABLE blobs PERSISTENT FOR ALL")
		require.NoError(t, err)
	}
	env.engine.SetMaxOpenConns(4)

	other := env.engine.NewSession()
	defer other.Close()
	require.NoError(t, other.Begin())
	var locked []int64
	require.NoError(t, other.SQL("SELECT id FROM blobs WHERE sha256 IN ('foreign7', 'foreign70') FOR UPDATE").Find(&locked))
	require.Len(t, locked, 2)

	env.declare(env.step, "a")
	result := kept("a", sums...)
	result.Digest = "d"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	missing, err := env.OutputsPublish(ctx, model.BlobScope{StoreID: "s", RepoID: 1}, env.step.ID, 1, []*model.OutputResult{result}, 2000)
	require.NoError(t, err)
	assert.Empty(t, missing)
	require.NoError(t, other.Rollback())
}

func TestOutputsPending(t *testing.T) {
	env := newOutputEnv(t)
	env.declare(env.step, "a", "b", "c")
	rows, err := env.OutputsPending(0, 2)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, model.StatusRunning, rows[0].StepState)
	more, err := env.OutputsPending(rows[1].ID, 2)
	require.NoError(t, err)
	require.Len(t, more, 1)

	require.NoError(t, env.OutputsFail([]int64{rows[0].ID}, "lost", 7))
	_, err = env.publish(env.step, 1, &model.OutputResult{Name: "a", State: model.OutputEmpty})
	require.ErrorIs(t, err, types.ErrOutputSettled)

	_, err = env.engine.ID(env.step.ID).Delete(new(model.Step))
	require.NoError(t, err)
	rows, err = env.OutputsPending(0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Empty(t, rows[0].StepState)
	require.NoError(t, env.OutputsForget([]int64{rows[0].ID, rows[1].ID}))
	left, err := env.OutputsOfStep(env.step.ID)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, "lost", left[0].Reason)
}

func TestDeletePipelineExpiresItsOutputs(t *testing.T) {
	env := newOutputEnv(t)
	env.declare(env.step, "a", "b")
	b := env.blob("aa", model.BlobStored, 1)
	_, err := env.publish(env.step, 1, kept("a", "aa"))
	require.NoError(t, err)
	require.NoError(t, env.DeletePipeline(&model.Pipeline{ID: env.step.PipelineID}))
	left, err := env.OutputsOfPipeline(env.step.PipelineID)
	require.NoError(t, err)
	assert.Empty(t, left)
	for range 2 {
		found, err := env.FileSetsExpire(t.Context(), 1, 10)
		require.NoError(t, err)
		assert.True(t, found)
	}
	assert.Equal(t, model.BlobDead, env.state(b))
}

// A set that expires and one that gets the same blob at once: either the blob
// stays, or the one that comes late is told that it is gone.
func TestPublishMeetsExpiry(t *testing.T) {
	env := newOutputEnv(t)
	if env.lockRows() == "" {
		t.Skip("one write at a time")
	}
	env.engine.SetMaxOpenConns(4)
	other := env.addStep(env.step.PipelineID, 3)
	for round := range 15 {
		sums := []string{fmt.Sprint("x", round), fmt.Sprint("y", round)}
		var blobs []*model.Blob
		for _, sum := range slices.Backward(sums) {
			blobs = append(blobs, env.blob(sum, model.BlobStored, 1))
		}
		name := fmt.Sprint("o", round)
		env.declare(env.step, name)
		env.declare(other, name)
		_, err := env.publish(env.step, 1, kept(name, sums...))
		require.NoError(t, err)

		expired := make(chan error, 1)
		go func() {
			var err error
			for more := true; more && err == nil; {
				more, err = env.FileSetsExpire(t.Context(), 2100, 100)
			}
			expired <- err
		}()
		missing, err := env.OutputsPublish(t.Context(), model.BlobScope{StoreID: "s", RepoID: 1}, other.ID, 1, []*model.OutputResult{kept(name, sums...)}, 5000)
		require.NoError(t, err)
		require.NoError(t, <-expired)
		for _, b := range blobs {
			if len(missing) == 0 {
				assert.Equal(t, model.BlobReady, env.state(b))
			} else {
				assert.Equal(t, model.BlobDead, env.state(b))
			}
		}
	}
}

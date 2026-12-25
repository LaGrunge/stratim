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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// A restart is made with all it takes of others, or not at all.
func TestCreateRestart(t *testing.T) {
	env := newOutputEnv(t)
	env.declare(env.step, "packages", "short")
	env.blob("aa", model.BlobStored, 1)
	_, err := env.publish(env.step, 1, kept("packages", "aa"), kept("short", "aa"))
	require.NoError(t, err)
	outputs, err := env.OutputsOfStep(env.step.ID) // expire at 2100
	require.NoError(t, err)
	require.Len(t, outputs, 2)
	packages, short := outputs[0].ID, outputs[1].ID
	failed, running := &model.Workflow{PipelineID: 1, PID: 10, State: model.StatusFailure}, &model.Workflow{PipelineID: 1, PID: 20, State: model.StatusFailure}
	require.NoError(t, env.WorkflowsCreate([]*model.Workflow{failed, running}))

	superseded := func() [2]int64 {
		t.Helper()
		byID, err := env.WorkflowsByID(failed.ID, running.ID, 999)
		require.NoError(t, err)
		require.Len(t, byID, 2)
		return [2]int64{byID[failed.ID].SupersededBy, byID[running.ID].SupersededBy}
	}
	expires := func(id int64) [2]int64 {
		t.Helper()
		var output model.StepOutput
		_, err := env.engine.ID(id).Get(&output)
		require.NoError(t, err)
		var set model.FileSet
		_, err = env.engine.ID(output.SetID).Get(&set)
		require.NoError(t, err)
		return [2]int64{output.Expires, set.Expires}
	}
	refused := func(want error, p *model.Pipeline, claim *model.RestartClaim) {
		t.Helper()
		was := superseded()
		kept := expires(packages)
		require.ErrorIs(t, env.CreateRestart(p, claim), want)
		assert.Equal(t, was, superseded())
		assert.Equal(t, kept, expires(packages))
		count, err := env.engine.Count(new(model.Pipeline))
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
	}
	at := func(unix int64) func() time.Time { return func() time.Time { return time.Unix(unix, 0) } }
	both := map[int64]int64{failed.ID: 0, running.ID: 0}
	next := func() *model.Pipeline { return &model.Pipeline{RepoID: 1, Number: 2, Created: 2050} }

	refused(ErrorRepoNotExist{RepoID: 9}, &model.Pipeline{RepoID: 9, Number: 2, Created: 2050}, &model.RestartClaim{Superseded: both})
	refused(types.ErrRestarted, next(), &model.RestartClaim{Superseded: map[int64]int64{failed.ID: 0, 999: 0}})
	refused(types.ErrRestarted, next(), &model.RestartClaim{
		Superseded: map[int64]int64{failed.ID: 0, running.ID: 5}, Outputs: []int64{packages}, Clock: at(2050), KeepUntil: 9000,
	})
	refused(types.ErrOutputGone, next(), &model.RestartClaim{Superseded: both, Outputs: []int64{packages, 999}, Clock: at(2050), KeepUntil: 9000})
	refused(types.ErrOutputGone, next(), &model.RestartClaim{Superseded: both, Clock: at(2100), Outputs: []int64{packages}, KeepUntil: 9000})

	config, err := env.ConfigPersist(&model.Config{RepoID: 1, Name: "pkg", Data: []byte("steps")})
	require.NoError(t, err)
	made := next()
	// with the ids of a try that failed
	made.Workflows = []*model.Workflow{{ID: 77, PID: 1, Name: "pkg", Children: []*model.Step{{ID: 78, UUID: "made", PID: 2, PPID: 1}, {UUID: "more", PID: 3, PPID: 1}}}}
	require.NoError(t, env.CreateRestart(made, &model.RestartClaim{Configs: []*model.Config{config}, Superseded: both, Outputs: []int64{packages, packages}, KeepUntil: 9000, Clock: at(2099)}))
	stored, err := env.GetPipeline(made.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 2, stored.Number)
	assert.EqualValues(t, 2050, stored.Created, "as it was planned with")
	tree, err := env.WorkflowGetTree(stored)
	require.NoError(t, err)
	require.Len(t, tree, 1)
	assert.NotEqualValues(t, 77, tree[0].ID)
	assert.Equal(t, made.Workflows[0].ID, tree[0].ID)
	require.Len(t, tree[0].Children, 2)
	for i, step := range tree[0].Children {
		assert.Equal(t, made.ID, step.PipelineID)
		assert.Equal(t, 1, step.Attempt)
		assert.NotZero(t, step.ID)
		assert.Equal(t, step.ID, made.Workflows[0].Children[i].ID)
	}
	configs, err := env.ConfigsForPipeline(made.ID)
	require.NoError(t, err)
	assert.Len(t, configs, 1)
	assert.Equal(t, [2]int64{2, 2}, superseded())
	assert.Equal(t, [2]int64{9000, 9000}, expires(packages))
	assert.Equal(t, [2]int64{2100, 2100}, expires(short), "nobody needs it")

	// what expires later already is left
	again := &model.Pipeline{RepoID: 1, Number: 3, Created: 2060}
	require.NoError(t, env.CreateRestart(again, &model.RestartClaim{Superseded: map[int64]int64{failed.ID: 2}, Outputs: []int64{packages}, Clock: at(2050), KeepUntil: 5000}))
	assert.Equal(t, [2]int64{9000, 9000}, expires(packages))
	assert.Equal(t, [2]int64{3, 2}, superseded())

	failed.Error = "written by a copy read before"
	require.NoError(t, env.WorkflowUpdate(failed))
	assert.Equal(t, [2]int64{3, 2}, superseded(), "written by its own writers only")
	require.NoError(t, env.WorkflowsSupersedeUndo(map[int64]int64{failed.ID: 5}, 6), "not its own")
	require.NoError(t, env.WorkflowsSupersedeUndo(map[int64]int64{failed.ID: 2}, 3))
	assert.Equal(t, [2]int64{2, 2}, superseded())
}

// The request that makes a restart is stored with it, and makes none twice.
func TestCreateRestartOfARequest(t *testing.T) {
	env := newOutputEnv(t)
	request := func() *model.RequestKey { return &model.RequestKey{Hash: "a", Fingerprint: "f", Created: 5} }
	made := &model.Pipeline{RepoID: 1, Number: 2, Request: request()}
	require.NoError(t, env.CreateRestart(made, new(model.RestartClaim)))
	stored, err := env.RequestKeyFind("a")
	require.NoError(t, err)
	assert.Equal(t, made.ID, stored.PipelineID)
	require.ErrorIs(t, env.CreateRestart(&model.Pipeline{RepoID: 1, Number: 3, Request: request()}, new(model.RestartClaim)), types.ErrRequestMade)
	count, err := env.engine.Count(new(model.Pipeline))
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

// atOnce has the store ask the database over several connections, but for the one in
// memory, which has one.
func (env *outputEnv) atOnce() {
	if env.lockRows() != "" {
		env.engine.SetMaxOpenConns(8)
	}
}

// A number is given once, to whoever asks at the same time, and not again though its
// pipeline is deleted. A restart may be claimed by the number a deleted one had.
func TestPipelineNumbers(t *testing.T) {
	env := newOutputEnv(t)
	env.atOnce()
	var mu sync.Mutex
	got := make(map[int64]int)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			var number int64
			var err error
			if i%2 == 0 {
				number, err = env.NextPipelineNumber(1)
			} else {
				p := &model.Pipeline{RepoID: 1}
				err = env.CreatePipeline(p)
				number = p.Number
			}
			assert.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			got[number]++
		})
	}
	wg.Wait()
	for number := int64(2); number <= 13; number++ {
		assert.Equal(t, 1, got[number], number)
	}

	last := &model.Pipeline{RepoID: 1}
	require.NoError(t, env.CreatePipeline(last))
	require.EqualValues(t, 14, last.Number)
	require.NoError(t, env.DeletePipeline(last))
	next, err := env.NextPipelineNumber(1)
	require.NoError(t, err)
	assert.EqualValues(t, 15, next)

	failed := &model.Workflow{PipelineID: 1, PID: 10, State: model.StatusFailure, SupersededBy: 15}
	require.NoError(t, env.WorkflowsCreate([]*model.Workflow{failed}))
	require.NoError(t, env.CreateRestart(&model.Pipeline{RepoID: 1, Number: 15}, &model.RestartClaim{Superseded: map[int64]int64{failed.ID: 15}}))
}

// A restart has its number before pushes that are stored before it: none is left out or
// told twice where pipelines are read by the one order or the other.
func TestRestartStoredAfterLaterPushes(t *testing.T) {
	store, repo := newOutputEnv(t), &model.Repo{ID: 1, Branch: "main"}
	_, err := store.engine.Cols("event", "branch").Where("number = 1").Update(&model.Pipeline{Event: model.EventPush, Branch: "main"})
	require.NoError(t, err)
	push := func() *model.Pipeline {
		p := &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Status: model.StatusSuccess}
		require.NoError(t, store.CreatePipeline(p))
		return p
	}
	var numbers []int64
	for range 2 {
		push()
	}
	number, err := store.NextPipelineNumber(repo.ID)
	require.NoError(t, err)
	fifth, sixth := push(), push()
	restart := &model.Pipeline{RepoID: repo.ID, Event: model.EventPush, Branch: "main", Number: number, Parent: 1, PartialRestart: true, Status: model.StatusSuccess}
	require.NoError(t, store.CreateRestart(restart, new(model.RestartClaim)))
	require.Greater(t, restart.ID, sixth.ID)

	for _, contains := range []string{"", "ai"} {
		for _, after := range []int{0, 1} {
			for range after {
				push()
			}
			numbers = nil
			for before := int64(0); ; {
				page, err := store.PipelineFind(repo.ID, &model.PipelineQuery{BranchContains: contains, Before: before, Limit: 1})
				require.NoError(t, err)
				if len(page) == 0 {
					break
				}
				before = page[0].ID
				numbers = append(numbers, page[0].Number)
			}
			assert.Equal(t, []int64{4, 6, 5, 3, 2, 1}, numbers[len(numbers)-6:], "%q", contains)
		}
	}

	told := func(p *model.Pipeline) (numbers []int64) {
		before, err := store.PushesBefore(repo, p, 10)
		require.NoError(t, err)
		for _, p := range before {
			numbers = append(numbers, p.Number)
		}
		return numbers
	}
	assert.Equal(t, []int64{5, 3, 2, 1}, told(sixth), "it was not there yet")
	assert.Equal(t, []int64{3, 2, 1}, told(restart), "these are newer code")
	assert.Equal(t, []int64{6, 5, 4, 3, 2, 1}, told(push())[2:])

	// the pushes since one that was deleted are those after the last before it
	require.NoError(t, store.DeletePipeline(fifth))
	id, err := store.originID(repo.ID, &model.Pipeline{ID: 99, Parent: 5}, map[int64]int64{99: 5})
	require.NoError(t, err)
	assert.Less(t, id, fifth.ID)
}

// No number is given of a repo that is gone, and nothing is left of those it had.
func TestPipelineNumbersOfADeletedRepo(t *testing.T) {
	store, closer := newTestStore(t, new(model.Step), new(model.Workflow), new(model.PipelineConfig), new(model.LogEntry), new(model.ForgeStatus),
		new(model.StepCause), new(model.StepGroups), new(model.StepTests), new(model.TestResult), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.Blob), new(model.FileSet),
		new(model.FileEntry), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.Org), new(model.Repo), new(model.Secret), new(model.Config),
		new(model.Perm), new(model.Cron), new(model.Registry), new(model.Redirection), new(model.UnrunPush), new(model.Pipeline), new(model.Pull), new(model.PullSync),
		new(model.PullAsk), new(model.PullLimit), new(model.PullThread), new(model.PullReviewSync), new(model.MainBreak), new(model.PullPerson), new(model.PullHistorySync),
		new(model.StatsPipeline), new(model.StatsDay), new(model.FlakeWorkflow), new(model.FlakeSeries), new(model.FlakeStep), new(model.FlakeFailure),
		new(model.FlakeDay), new(model.FlakeRepoDay), new(model.FlakeCode), new(model.FlakeLeft))
	t.Cleanup(closer)
	repo := newPullRepo(t, store, "a", true)
	require.NoError(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID}))
	require.NoError(t, store.DeleteRepo(repo))
	_, err := store.NextPipelineNumber(repo.ID)
	require.ErrorIs(t, err, types.ErrRecordNotExist)
	require.ErrorIs(t, store.CreatePipeline(&model.Pipeline{RepoID: repo.ID}), types.ErrRecordNotExist)
	left, err := store.engine.Where("repo_id = ?", repo.ID).Count(new(model.PipelineNumber))
	require.NoError(t, err)
	assert.Zero(t, left)
}

// Of restarts of one workflow made at once one is made.
func TestCreateRestartAtOnce(t *testing.T) {
	env := newOutputEnv(t)
	env.atOnce()
	failed := &model.Workflow{PipelineID: 1, PID: 10, State: model.StatusFailure}
	require.NoError(t, env.WorkflowsCreate([]*model.Workflow{failed}))
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			errs[i] = env.CreateRestart(&model.Pipeline{RepoID: 1, Number: int64(i) + 2, Created: 5}, &model.RestartClaim{Superseded: map[int64]int64{failed.ID: 0}})
		})
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		if err == nil {
			made++
			continue
		}
		assert.ErrorIs(t, err, types.ErrRestarted)
	}
	assert.Equal(t, 1, made)
}

// Files that were begun to be deleted while the restart waited are not taken: the time
// is read once their set is held.
func TestCreateRestartHoldsFilesFirst(t *testing.T) {
	env := newOutputEnv(t)
	env.atOnce()
	env.declare(env.step, "packages")
	env.blob("aa", model.BlobStored, 1)
	_, err := env.publish(env.step, 1, kept("packages", "aa"))
	require.NoError(t, err)
	outputs, err := env.OutputsOfStep(env.step.ID) // expire at 2100
	require.NoError(t, err)
	claim := &model.RestartClaim{Outputs: []int64{outputs[0].ID}, KeepUntil: 9000, Clock: func() time.Time {
		if env.lockRows() != "" {
			var free []int64
			assert.NoError(t, env.engine.SQL("SELECT id FROM file_sets WHERE id = ? FOR UPDATE SKIP LOCKED", outputs[0].SetID).Find(&free))
			assert.Empty(t, free, "held as the time is read")
		}
		return time.Unix(2101, 0)
	}}
	begun, err := env.FileSetsExpire(t.Context(), 2101, 1)
	require.NoError(t, err)
	require.True(t, begun)
	require.ErrorIs(t, env.CreateRestart(&model.Pipeline{RepoID: 1, Number: 2}, claim), types.ErrOutputGone)
}

func TestStepsByID(t *testing.T) {
	env := newOutputEnv(t)
	steps, err := env.StepsByID(env.step.ID, 999)
	require.NoError(t, err)
	require.Len(t, steps, 1)
	assert.Equal(t, env.step.UUID, steps[env.step.ID].UUID)
	steps, err = env.StepsByID()
	require.NoError(t, err)
	assert.Empty(t, steps)
}

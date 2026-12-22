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

package flakes

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/backfill"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/transient"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	created = int64(20000*model.DaySeconds + 100)
	plugin  = "docker.io/woodpeckerci/plugin-git:2.8.1"
	plain   = "steps:\n  - name: test\n    image: golang\n    commands: go test\n"
)

var (
	head  = strings.Repeat("ab", 20)
	built = strings.Repeat("cd", 20)
)

// ran is a workflow of a clone and a test that ended so.
func ran(id int64, state model.StatusValue) *model.Workflow {
	return &model.Workflow{
		ID: id, Name: "build", State: state, Started: created + 10, Finished: created + 100, BuiltCommit: built,
		Children: []*model.Step{
			{ID: id*10 + 1, Name: "clone", Type: model.StepTypeClone, State: model.StatusSuccess, Started: created + 10, Finished: created + 20},
			{ID: id*10 + 2, Name: "test", Type: model.StepTypeCommands, State: state, Started: created + 20, Finished: created + 100},
		},
	}
}

func pushed() *model.Pipeline {
	return &model.Pipeline{ID: 5, RepoID: 3, Number: 7, Event: model.EventPush, Branch: "main", Commit: head, Created: created, Status: model.StatusSuccess}
}

// of is what is read of a pipeline whose configs are these, by name.
func of(p *model.Pipeline, files map[string]string) *told {
	read := new(configs)
	for name, data := range files {
		read.stored = append(read.stored, &model.Config{Name: name, Data: []byte(data)})
	}
	return &told{pipeline: p, read: read}
}

// Which steps say something of the code, and what.
func TestVerdicts(t *testing.T) {
	const own = "uuid=x: step timed out after 1m0s"
	ended := func(state model.StatusValue, s model.Step) model.Step {
		s.State = state
		return s
	}
	for name, tt := range map[string]struct {
		workflow   model.Workflow
		step       model.Step
		failed, ok bool
	}{
		"passed":             {step: model.Step{State: model.StatusSuccess}, ok: true},
		"failed":             {step: model.Step{State: model.StatusFailure}, failed: true, ok: true},
		"could not run":      {step: model.Step{State: model.StatusError}, failed: true, ok: true},
		"killed":             {step: model.Step{State: model.StatusKilled}},
		"canceled":           {step: model.Step{State: model.StatusCanceled}},
		"skipped":            {step: model.Step{State: model.StatusSkipped}},
		"never ended":        {step: model.Step{State: model.StatusRunning}},
		"failure ignored":    {step: model.Step{State: model.StatusFailure, Failure: model.FailureIgnore}},
		"pass, ignored":      {step: model.Step{State: model.StatusSuccess, Failure: model.FailureIgnore}},
		"a service":          {step: model.Step{State: model.StatusFailure, Type: model.StepTypeService}},
		"detached":           {step: model.Step{State: model.StatusFailure, StallAfter: model.StallNever}},
		"its own timeout":    {step: ended(model.StatusTimeout, model.Step{ExitCode: 124, Error: own}), failed: true, ok: true},
		"that of all":        {step: ended(model.StatusTimeout, model.Step{ExitCode: 137, Error: "Canceled"})},
		"a timeout, unsaid":  {step: ended(model.StatusTimeout, model.Step{})},
		"that of the finish": {step: ended(model.StatusTimeout, model.Step{ExitCode: 124, Error: own, Finalizer: true})},

		"passed as all were killed":     {model.Workflow{State: model.StatusKilled, Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 9}), false, false},
		"passed as all timed out":       {model.Workflow{State: model.StatusTimeout, Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 9}), false, false},
		"passed as all broke":           {model.Workflow{State: model.StatusFailure, Error: "x", Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 9}), false, false},
		"passed as all erred":           {model.Workflow{State: model.StatusError, Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 9}), false, false},
		"passed before all were killed": {model.Workflow{State: model.StatusKilled, Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 8}), false, true},
		"passed last":                   {model.Workflow{State: model.StatusFailure, Finished: 9}, ended(model.StatusSuccess, model.Step{Finished: 9}), false, true},
	} {
		failed, ok := verdictOf(&tt.workflow, &tt.step)
		assert.Equal(t, [2]bool{tt.failed, tt.ok}, [2]bool{failed, ok}, name)
	}
}

func TestRunOf(t *testing.T) {
	k := &keeper{clonePlugin: func() string { return plugin }}
	p, w := pushed(), ran(4, model.StatusFailure)
	p.Event, p.Ref, p.Branch = model.EventPull, "refs/pull/12/head", strings.Repeat("é", 300)
	w.Environ = map[string]string{"os": "x"}
	w.Children[1].Started, w.Children[1].Finished = 0, 0
	w.Children = append(w.Children, &model.Step{ID: 43, Name: "twice", State: model.StatusFailure}, &model.Step{ID: 44, Name: "twice", State: model.StatusSuccess})
	run, err := k.runOf(of(p, map[string]string{"build": plain}), w)
	require.NoError(t, err)
	code, _ := model.BuiltCode(p, w)
	assert.Equal(t, &model.FlakeWorkflow{
		WorkflowID: 4, RepoID: 3, Day: created - 100, NameHash: model.FlakeNameHash("build"), KeyHash: run.Workflow.KeyHash,
		Verdicts: 2, Known: true, Code: code, PipelineID: 5, Number: 7, Event: model.EventPull, PullRequest: "12",
		Branch: strings.Repeat("é", 255), Commit: head, Started: created + 10, Finished: created + 100,
	}, run.Workflow)
	require.Len(t, run.Steps, 2, "two of one name are not told apart")
	step := run.Steps[1]
	assert.Equal(t, w.Finished, step.Finished, "when its workflow did")
	assert.Zero(t, step.DurationS)
	assert.True(t, step.Failed && step.Known)
	assert.Equal(t, int64(10), run.Steps[0].DurationS)
	assert.Equal(t, "test", step.Series.Step)
	assert.NotEqual(t, run.Steps[0].Series.KeyHash, step.Series.KeyHash)

	p.Event = model.EventManual
	w.BuiltCommit = model.BuiltCommitUnknown
	run, err = k.runOf(of(p, map[string]string{"build": plain}), w)
	require.NoError(t, err)
	assert.True(t, run.Workflow.Manual && run.Steps[0].Manual)
	assert.False(t, run.Steps[0].Known)
}

// Runs are compared only if nobody changed what they were asked to do: a
// restart changes nothing of it by itself, neither its number nor its time.
func TestConditions(t *testing.T) {
	key := func(change func(p *model.Pipeline, w *model.Workflow, files map[string]string)) (key string, known bool) {
		p, w := pushed(), ran(4, model.StatusSuccess)
		p.AdditionalVariables, p.DeployTo, p.DeployTask = map[string]string{"SUITE": "all", "SEED": "1"}, "production", "deploy"
		files := map[string]string{"build": plain, "docs": "steps: []\n", "lib.libsonnet": "{}"}
		if change != nil {
			change(p, w, files)
		}
		run, err := (&keeper{store: noPipelines(t), clonePlugin: func() string { return plugin }}).runOf(&told{store: noPipelines(t), pipeline: p, read: of(p, files).read}, w)
		require.NoError(t, err)
		return run.Workflow.KeyHash, run.Workflow.Known
	}
	first, known := key(nil)
	require.True(t, known)
	for range 5 {
		again, known := key(func(p *model.Pipeline, w *model.Workflow, _ map[string]string) {
			p.ID, p.Number, p.Parent, p.RerunCount, p.Version = 6, 8, 7, 1, "later"
			p.Created, p.Started, p.Updated = p.Created+3*model.DaySeconds, p.Created+9, p.Created+10
			p.Event, p.Branch, p.Title = model.EventPull, "other", "another"
			w.ID, w.Started, w.Finished, w.AgentID, w.Platform = 9, w.Started+1000, w.Finished+2000, 3, "linux/arm64"
		})
		assert.True(t, known)
		assert.Equal(t, first, again, "a restart nobody changed")
	}
	seen := []string{first}
	for name, change := range map[string]func(p *model.Pipeline, w *model.Workflow, files map[string]string){
		"another config":     func(_ *model.Pipeline, _ *model.Workflow, files map[string]string) { files["build"] += "      - x\n" },
		"another library":    func(_ *model.Pipeline, _ *model.Workflow, files map[string]string) { files["lib.libsonnet"] = "{a:1}" },
		"another variable":   func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.AdditionalVariables["SEED"] = "2" },
		"one variable more":  func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.AdditionalVariables["X"] = "" },
		"no variables":       func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.AdditionalVariables = nil },
		"deployed elsewhere": func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.DeployTo = "staging" },
		"another task":       func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.DeployTask = "check" },
		"another matrix": func(_ *model.Pipeline, w *model.Workflow, _ map[string]string) {
			w.Environ = map[string]string{"a": "1"}
		},
	} {
		got, known := key(change)
		assert.True(t, known, name)
		assert.NotContains(t, seen, got, name)
		seen = append(seen, got)
	}
	none, _ := key(func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) { p.AdditionalVariables = nil })
	empty, _ := key(func(p *model.Pipeline, _ *model.Workflow, _ map[string]string) {
		p.AdditionalVariables = map[string]string{}
	})
	assert.Equal(t, none, empty)
	_, known = key(func(_ *model.Pipeline, _ *model.Workflow, files map[string]string) { clear(files) })
	assert.False(t, known, "no config is stored")
}

// noPipelines is a store without any.
func noPipelines(t *testing.T) *store_mocks.MockStore {
	s := store_mocks.NewMockStore(t)
	s.EXPECT().GetPipelineNumber(mock.Anything, mock.Anything).Return(nil, types.ErrRecordNotExist).Maybe()
	return s
}

// The run a restart is of is that of the pipeline restarted, or of the one that
// took it over from.
func TestRestarted(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	p := pushed()
	p.Parent = 6
	s.EXPECT().GetPipelineNumber(&model.Repo{ID: 3}, int64(6)).Return(&model.Pipeline{Number: 6, ReusedWorkflows: []*model.ReusedWorkflow{
		{Name: "lint", PipelineNumber: 4}, {Name: "build", Environ: map[string]string{"os": "x"}, PipelineNumber: 5}, {Name: "new"},
	}}, nil).Once()
	pipeline := &told{store: s, pipeline: p}
	for _, tt := range []struct {
		w    model.Workflow
		want int64
	}{
		{model.Workflow{Name: "lint"}, 4}, {model.Workflow{Name: "build", Environ: map[string]string{"os": "x"}}, 5},
		{model.Workflow{Name: "build"}, 6}, {model.Workflow{Name: "new"}, 6},
	} {
		got, err := pipeline.restarted(&tt.w)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, tt.w.Name)
	}
	got, err := (&told{store: s, pipeline: pushed()}).restarted(&model.Workflow{Name: "lint"})
	require.NoError(t, err)
	assert.Zero(t, got)
	away := store_mocks.NewMockStore(t)
	away.EXPECT().GetPipelineNumber(mock.Anything, mock.Anything).Return(nil, errors.New("away"))
	_, err = (&told{store: away, pipeline: p}).restarted(&model.Workflow{})
	assert.Error(t, err)
}

// A step of before the server stored which are detached is one if its config
// says so, and is not counted if that is not known.
func TestDetachedOfOld(t *testing.T) {
	const detached = "steps:\n  - name: test\n    image: x\n    detach: true\n"
	k := &keeper{clonePlugin: func() string { return plugin }}
	for name, tt := range map[string]struct {
		built, config string
		steps         int
	}{
		"not detached":           {"", plain, 2},
		"detached":               {"", detached, 1},
		"not of the config":      {"", "steps:\n  - name: other\n    image: x\n", 1},
		"does not parse":         {"", "local x = 1; {}", 1},
		"stored whether it is":   {built, detached, 2},
		"stored, does not parse": {built, "local x = 1; {}", 2},
	} {
		w := ran(4, model.StatusFailure)
		w.BuiltCommit = tt.built
		run, err := k.runOf(of(pushed(), map[string]string{"build": tt.config}), w)
		require.NoError(t, err)
		assert.Len(t, run.Steps, tt.steps, name)
	}
}

// Whose code is known: the commit told, or without one that of the pipeline,
// only if the config leaves the clone to the server.
func TestCodeOf(t *testing.T) {
	code := func(commit string, checkout ...*model.CheckoutRepo) string {
		key, known := model.BuiltCode(&model.Pipeline{Checkout: checkout}, &model.Workflow{BuiltCommit: commit})
		require.True(t, known)
		return key
	}
	pinned := &model.CheckoutRepo{Repo: "o/lib", Ref: "main", SHA: built}
	const checkouts = plain + "checkout:\n  - repo: o/lib\n    ref: main\n"
	for name, tt := range map[string]struct {
		is     func(p *model.Pipeline, w *model.Workflow)
		config string
		plugin string
		want   string
	}{
		"told":                  {func(_ *model.Pipeline, w *model.Workflow) { w.BuiltCommit = built }, "clone:\n  git:\n    image: x\n" + plain, plugin, code(built)},
		"told not to be known":  {func(_ *model.Pipeline, w *model.Workflow) { w.BuiltCommit = model.BuiltCommitUnknown }, plain, plugin, ""},
		"the server's clone":    {nil, plain, plugin, code(head)},
		"of a pull request":     {func(p *model.Pipeline, _ *model.Workflow) { p.Event = model.EventPull }, plain, plugin, code(head)},
		"a clone of its own":    {nil, "clone:\n  git:\n    image: x\n" + plain, plugin, ""},
		"no clone":              {nil, "skip_clone: true\n" + plain, plugin, ""},
		"does not parse":        {nil, "steps: [", plugin, ""},
		"another plugin":        {nil, plain, "example.com/clone", ""},
		"no plugin":             {nil, plain, "", ""},
		"the config is gone":    {func(_ *model.Pipeline, w *model.Workflow) { w.Name = "other" }, plain, plugin, ""},
		"its clone failed":      {func(_ *model.Pipeline, w *model.Workflow) { w.Children[0].State = model.StatusFailure }, plain, plugin, ""},
		"without a clone step":  {func(_ *model.Pipeline, w *model.Workflow) { w.Children = w.Children[1:] }, plain, plugin, ""},
		"two clones":            {func(_ *model.Pipeline, w *model.Workflow) { w.Children = append(w.Children, w.Children[0]) }, plain, plugin, ""},
		"no commit":             {func(p *model.Pipeline, _ *model.Workflow) { p.Commit = "main" }, plain, plugin, ""},
		"checkouts pinned":      {func(p *model.Pipeline, _ *model.Workflow) { p.Checkout = []*model.CheckoutRepo{pinned} }, checkouts, plugin, code(head, pinned)},
		"checkouts not told of": {nil, checkouts, plugin, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p, w := pushed(), ran(4, model.StatusSuccess)
			w.BuiltCommit = ""
			if tt.is != nil {
				tt.is(p, w)
			}
			k := &keeper{clonePlugin: func() string { return tt.plugin }}
			got, known := k.codeOf(p, w, of(p, map[string]string{"build": tt.config}).read)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != "", known)
		})
	}

	// what cannot be read is no unknown code
	s := store_mocks.NewMockStore(t)
	s.EXPECT().ConfigsForPipeline(int64(5)).Return(nil, errors.New("away"))
	_, err := new(keeper).runOf(&told{store: s, pipeline: pushed()}, ran(4, model.StatusSuccess))
	assert.Error(t, err)
}

func newKeeper(t *testing.T, workflows ...*model.Workflow) (*keeper, *store_mocks.MockStore, *time.Time) {
	t.Helper()
	s := store_mocks.NewMockStore(t)
	s.EXPECT().GetPipeline(int64(5)).Return(pushed(), nil).Maybe()
	s.EXPECT().WorkflowGetTree(mock.Anything).Return(workflows, nil).Maybe()
	s.EXPECT().ConfigsForPipeline(int64(5)).Return([]*model.Config{{Name: "build", Data: []byte(plain)}}, nil).Maybe()
	now := time.Unix(created+101, 0)
	return &keeper{store: s, now: func() time.Time { return now }, clonePlugin: func() string { return plugin }}, s, &now
}

func keeps(s *store_mocks.MockStore, id int64, err error) {
	s.EXPECT().FlakesAdd(mock.Anything, mock.MatchedBy(func(r *model.FlakeRun) bool { return r.Workflow.WorkflowID == id })).Return(err == nil, err).Once()
}

// A workflow is kept as it ends, whatever the others do; one that never ran is
// not kept.
func TestKeepOne(t *testing.T) {
	running, never := ran(2, model.StatusRunning), ran(3, model.StatusSkipped)
	running.Finished, never.Started, never.Finished = 0, 0, 0
	k, s, _ := newKeeper(t, ran(1, model.StatusSuccess), running, never, ran(4, model.StatusFailure))
	keeps(s, 1, nil)
	require.NoError(t, k.keep(t.Context(), 5, 1))
	assert.True(t, jobs.IsNotYet(k.keep(t.Context(), 5, 2)))
	require.NoError(t, k.keep(t.Context(), 5, 3))

	// all of the pipeline: those that ended, and it is asked for again
	keeps(s, 1, nil)
	keeps(s, 4, nil)
	assert.True(t, jobs.IsNotYet(k.keep(t.Context(), 5, 0)))

	gone := store_mocks.NewMockStore(t)
	gone.EXPECT().GetPipeline(int64(6)).Return(nil, types.ErrRecordNotExist)
	require.NoError(t, (&keeper{store: gone}).keep(t.Context(), 6, 1))
}

// The steps are waited for, but not for ever: the agent may be gone.
func TestKeepWaitsForSteps(t *testing.T) {
	w := ran(1, model.StatusFailure)
	w.Children[1].State, w.Children[1].Finished = model.StatusRunning, 0
	k, s, now := newKeeper(t, w)
	*now = time.Unix(w.Finished, 0).Add(backfill.Grace - time.Second)
	assert.True(t, jobs.IsNotYet(k.keep(t.Context(), 5, 1)))
	keeps(s, 1, nil)
	*now = now.Add(time.Second)
	require.NoError(t, k.keep(t.Context(), 5, 1))
}

// A workflow the store refuses keeps none of the others, and is told, though
// another still runs; a store that is away stops at once.
func TestKeepRefused(t *testing.T) {
	running := ran(3, model.StatusRunning)
	k, s, _ := newKeeper(t, ran(1, model.StatusSuccess), ran(2, model.StatusSuccess), running)
	refused := &mysql.MySQLError{Number: 1406, SQLState: [5]byte{'2', '2', '0', '0', '1'}, Message: "a value is too long"}
	keeps(s, 1, refused)
	keeps(s, 2, nil)
	err := k.keep(t.Context(), 5, 0)
	require.ErrorIs(t, err, refused)
	assert.False(t, jobs.IsNotYet(err))

	k, s, _ = newKeeper(t, ran(1, model.StatusSuccess), ran(2, model.StatusSuccess))
	full := errors.New("no room") // as no value is told to be refused
	keeps(s, 1, full)
	err = k.keep(t.Context(), 5, 0)
	require.ErrorIs(t, err, full)
	assert.True(t, transient.IsStoreFailure(err), "the history waits for it")
}

// The missed are those that ended within days, but not just now.
func TestMissed(t *testing.T) {
	k, s, now := newKeeper(t, ran(1, model.StatusSuccess))
	s.EXPECT().BackfillGet(model.FlakesHistory).Return(model.Backfill{}, nil).Maybe()
	s.EXPECT().FlakesMissed(mock.Anything, now.Unix()-3*model.DaySeconds, now.Unix()-600, missedBatch).Return([]*model.Pipeline{{ID: 5}}, nil)
	keeps(s, 1, nil)
	require.NoError(t, k.missed(t.Context(), jobs.Job{}))
}

// queue records the kinds of the jobs queued.
type queue struct {
	sync.Mutex
	kinds map[string]int
}

func (q *queue) Enqueue(kind, _ string, _ any, _ time.Duration) (bool, error) {
	q.Lock()
	defer q.Unlock()
	q.kinds[kind]++
	return true, nil
}

func (q *queue) queued(kind string) int {
	q.Lock()
	defer q.Unlock()
	return q.kinds[kind]
}

func TestRunQueues(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	s.EXPECT().BackfillGet(model.FlakesHistory).Return(model.Backfill{}, nil).Times(2)
	s.EXPECT().BackfillGet(model.FlakesHistory).Return(model.Backfill{Done: true}, nil)
	q := &queue{kinds: make(map[string]int)}
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { runEvery(ctx, q, s, time.Millisecond) })
	require.Eventually(t, func() bool { return q.queued(KindMissed) > 5 }, 5*time.Second, time.Millisecond)
	stop(nil)
	wg.Wait()
	assert.Equal(t, 2, q.queued(KindHistory), "until it is done")
}

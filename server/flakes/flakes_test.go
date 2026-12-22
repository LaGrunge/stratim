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

// Which steps say something of the code, and what.
func TestVerdicts(t *testing.T) {
	for name, tt := range map[string]struct {
		step       model.Step
		failed, ok bool
	}{
		"passed":          {model.Step{State: model.StatusSuccess}, false, true},
		"failed":          {model.Step{State: model.StatusFailure}, true, true},
		"timed out":       {model.Step{State: model.StatusTimeout}, true, true},
		"could not run":   {model.Step{State: model.StatusError}, true, true},
		"killed":          {model.Step{State: model.StatusKilled}, false, false},
		"canceled":        {model.Step{State: model.StatusCanceled}, false, false},
		"skipped":         {model.Step{State: model.StatusSkipped}, false, false},
		"never ended":     {model.Step{State: model.StatusRunning}, false, false},
		"failure ignored": {model.Step{State: model.StatusFailure, Failure: model.FailureIgnore}, false, false},
		"pass, ignored":   {model.Step{State: model.StatusSuccess, Failure: model.FailureIgnore}, false, false},
		"a service":       {model.Step{State: model.StatusFailure, Type: model.StepTypeService}, false, false},
		"detached":        {model.Step{State: model.StatusFailure, StallAfter: model.StallNever}, false, false},
	} {
		failed, ok := verdictOf(&tt.step)
		assert.Equal(t, [2]bool{tt.failed, tt.ok}, [2]bool{failed, ok}, name)
	}
}

func TestRunOf(t *testing.T) {
	p, w := pushed(), ran(4, model.StatusFailure)
	p.Event, p.Ref, p.Parent, p.Branch = model.EventPull, "refs/pull/12/head", 6, strings.Repeat("é", 300)
	w.Environ = map[string]string{"os": "x"}
	w.Children[1].Started, w.Children[1].Finished = 0, 0
	w.Children = append(w.Children, &model.Step{ID: 43, Name: "twice", State: model.StatusFailure}, &model.Step{ID: 44, Name: "twice", State: model.StatusSuccess})
	run := runOf(p, w, "code", true)
	assert.Equal(t, &model.FlakeWorkflow{
		WorkflowID: 4, RepoID: 3, Day: created - 100, NameHash: model.FlakeNameHash("build"), KeyHash: model.FlakeKeyHash("build", w.Environ),
		Verdicts: 2, Known: true, Code: "code", PipelineID: 5, Number: 7, Parent: 6, Event: model.EventPull, PullRequest: "12",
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
	run = runOf(p, w, "", false)
	assert.True(t, run.Workflow.Manual && run.Steps[0].Manual)
	assert.False(t, run.Steps[0].Known)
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
			s := store_mocks.NewMockStore(t)
			s.EXPECT().ConfigsForPipeline(p.ID).Return([]*model.Config{{Name: "build", Data: []byte(tt.config)}}, nil).Maybe()
			k := &keeper{store: s, clonePlugin: func() string { return tt.plugin }}
			got, known, err := k.codeOf(p, w, &configs{store: s, pipelineID: p.ID})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != "", known)
		})
	}

	// what cannot be read is no unknown code
	s := store_mocks.NewMockStore(t)
	s.EXPECT().ConfigsForPipeline(int64(5)).Return(nil, errors.New("away"))
	w := ran(4, model.StatusSuccess)
	w.BuiltCommit = ""
	_, _, err := (&keeper{clonePlugin: func() string { return plugin }}).codeOf(pushed(), w, &configs{store: s, pipelineID: 5})
	assert.Error(t, err)
}

func newKeeper(t *testing.T, workflows ...*model.Workflow) (*keeper, *store_mocks.MockStore, *time.Time) {
	t.Helper()
	s := store_mocks.NewMockStore(t)
	s.EXPECT().GetPipeline(int64(5)).Return(pushed(), nil).Maybe()
	s.EXPECT().WorkflowGetTree(mock.Anything).Return(workflows, nil).Maybe()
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

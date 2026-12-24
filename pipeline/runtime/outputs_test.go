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
//go:build test

package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
	tracer_mocks "go.woodpecker-ci.org/woodpecker/v3/pipeline/tracing/mocks"
)

// told is what happened to the steps, in order.
type told struct {
	mu   sync.Mutex
	what []string
}

func (o *told) add(what string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.what = append(o.what, what)
}

// filesBackend tells how its steps are ended.
type filesBackend struct {
	types.Backend
	files          snapshot.Backend
	told           *told
	fail, stopFail error
}

func newFilesBackend(o *told) *filesBackend {
	backend := dummy.New()
	files, _ := backend.(snapshot.Backend)
	return &filesBackend{Backend: backend, told: o, files: files}
}

func (b *filesBackend) StopStep(_ context.Context, step *types.Step, _ string) error {
	b.told.add("stop " + step.Name)
	return b.stopFail
}

func (b *filesBackend) Snapshot(ctx context.Context, step *types.Step, taskUUID string, req snapshot.Request) (snapshot.Snapshot, error) {
	return b.files.Snapshot(ctx, step, taskUUID, req)
}

func (b *filesBackend) DestroyStep(ctx context.Context, step *types.Step, taskUUID string) error {
	b.told.add("destroy " + step.Name)
	if b.fail != nil {
		return b.fail
	}
	return b.Backend.DestroyStep(ctx, step, taskUUID)
}

// slowKeeper takes its time to keep outputs.
type slowKeeper struct {
	told *told
	time time.Duration
}

func (k slowKeeper) Keep(ctx context.Context, step *types.Step, files snapshot.Backend, succeeded bool) {
	select {
	case <-time.After(k.time):
	case <-ctx.Done():
	}
	outcome := "failed"
	if succeeded {
		outcome = "succeeded"
	}
	if ctx.Err() != nil {
		outcome += ", too late"
	}
	if files == nil {
		outcome += ", without files"
	}
	k.told.add("keep " + step.Name + " " + outcome)
}

func (k slowKeeper) Lost(step *types.Step, err error) {
	k.told.add("lost " + step.Name + ": " + err.Error())
}

func withOutput(step *types.Step) {
	step.Outputs = []*types.Output{{Name: "logs", Paths: []string{"logs"}}}
}

// tellingTracer tells how steps end.
func tellingTracer(t *testing.T, o *told, finished map[string]int64) *tracer_mocks.MockTracer {
	tracer := tracer_mocks.NewMockTracer(t)
	tracer.On("Trace", mock.Anything).Run(func(args mock.Arguments) {
		s, _ := args.Get(0).(*state.State)
		if s.CurrStep != nil && s.CurrStepState.Exited {
			o.add("told " + s.CurrStep.Name)
			o.mu.Lock()
			finished[s.CurrStep.Name] = s.CurrStepState.Finished - s.CurrStepState.Started
			o.mu.Unlock()
		}
	}).Return(nil)
	return tracer
}

// TestStepOutputs: a step with outputs is stopped and told of before its files
// are taken, is destroyed after, and the next step starts then.
func TestStepOutputs(t *testing.T) {
	t.Parallel()
	o, finished := new(told), make(map[string]int64)
	fails := func(step *types.Step) { step.Environment[dummy.EnvKeyStepExitCode] = "3" }
	r := New(&types.Config{Stages: []*types.Stage{
		{Steps: []*types.Step{cmdStep("build", withOutput)}},
		{Steps: []*types.Step{cmdStep("plain")}},
		{Steps: []*types.Step{cmdStep("test", withOutput, fails)}},
		{Steps: []*types.Step{cmdStep("never", withOutput)}},
	}}, newFilesBackend(o), WithTracer(tellingTracer(t, o, finished)), WithLogger(newTestLogger(t)),
		WithOutputs(slowKeeper{o, 2100 * time.Millisecond}))

	require.NoError(t, r.Run(t.Context()))
	assert.Error(t, r.Err())
	assert.Equal(t, []string{
		"stop build", "told build", "keep build succeeded", "destroy build",
		"destroy plain", "told plain",
		"stop test", "told test", "keep test failed", "destroy test",
	}, o.what[:10])
	assert.NotContains(t, o.what, "keep never succeeded")
	assert.LessOrEqual(t, finished["test"], int64(1), "without the time its files took")
	assert.GreaterOrEqual(t, finished["test"], int64(0), "its end is told")
}

// TestStepOutputsChangeNothing: a step does not fail for what follows its end.
func TestStepOutputsChangeNothing(t *testing.T) {
	t.Parallel()
	o := new(told)
	backend := newFilesBackend(o)
	backend.fail = errors.New("the daemon is gone")
	r := New(&types.Config{Stages: []*types.Stage{{Steps: []*types.Step{cmdStep("build", withOutput)}}}},
		backend, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithOutputs(slowKeeper{told: o}))
	require.NoError(t, r.Run(t.Context()))
	assert.NoError(t, r.Err())
}

// TestStepOutputsOfCanceled: the files of a step that a cancel or its timeout
// ended are taken too.
func TestStepOutputsOfCanceled(t *testing.T) {
	t.Parallel()
	hangs := func(step *types.Step) { step.Environment[dummy.EnvKeyStepSleep] = "1m" }
	for name, timeout := range map[string]time.Duration{"cancel": 0, "timeout": 100 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := new(told)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			if timeout == 0 {
				time.AfterFunc(100*time.Millisecond, func() { cancel(nil) })
			}
			step := cmdStep("build", withOutput, hangs)
			step.Timeout = timeout
			r := New(&types.Config{Stages: []*types.Stage{{Steps: []*types.Step{step}}}}, newFilesBackend(o),
				WithContext(ctx), WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithOutputs(slowKeeper{told: o}))
			_ = r.Run(t.Context())
			assert.Equal(t, []string{"stop build", "keep build failed", "destroy build"}, o.what)
		})
	}
}

// TestStepOutputsLost: of a step that ran and could not be ended it is told
// that its files are lost, and of one that did not start too: others may wait for them.
func TestStepOutputsLost(t *testing.T) {
	t.Parallel()
	o := new(told)
	backend := newFilesBackend(o)
	backend.stopFail = errors.New("the daemon is gone")
	failsToStart := func(step *types.Step) { step.Environment[dummy.EnvKeyStepStartFail] = "true" }
	failsToTail := func(step *types.Step) { step.Environment[dummy.EnvKeyStepTailFail] = "true" }
	for name, tt := range map[string]struct {
		step *types.Step
		want []string
	}{
		"stop":  {cmdStep("a", withOutput), []string{"stop a", "lost a: the step could not be ended: the daemon is gone"}},
		"start": {cmdStep("b", withOutput, failsToStart), []string{"lost b: the step did not start: "}},
		"tail":  {cmdStep("c", withOutput, failsToTail), []string{"lost c: the step could not be ended: expected fail to read"}},
	} {
		o.what = nil
		r := New(&types.Config{Stages: []*types.Stage{{Steps: []*types.Step{tt.step}}}},
			backend, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithOutputs(slowKeeper{told: o}))
		_ = r.Run(t.Context())
		assert.Error(t, r.Err(), name)
		require.Len(t, o.what, len(tt.want), name)
		for i, want := range tt.want {
			assert.Contains(t, o.what[i], want, name)
		}
	}
}

// A finalizer may have the files of a step that did not start as an optional input: it is
// told there are none before the finalizer asks.
func TestOutputsBeforeFinalizer(t *testing.T) {
	t.Parallel()
	o := new(told)
	build := cmdStep("build", withOutput, func(step *types.Step) { step.Environment[dummy.EnvKeyStepStartFail] = "true" })
	r := New(&types.Config{Stages: []*types.Stage{
		{Steps: []*types.Step{build}},
		{Finalizer: true, Steps: []*types.Step{cmdStep("logs", withInput(""), func(step *types.Step) { step.OnFailure = true })}},
	}}, placing{dummy.New(), o}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
		WithOutputs(slowKeeper{told: o}), WithInputs(bringer{told: o}))
	assert.Error(t, r.Run(t.Context()))
	require.NotEmpty(t, o.what)
	at := slices.IndexFunc(o.what, func(what string) bool { return strings.HasPrefix(what, "lost build: the step did not start") })
	assert.GreaterOrEqual(t, at, 0, o.what)
	assert.Less(t, at, slices.Index(o.what, "bring logs"), o.what)
}

// plainBackend gives no files.
type plainBackend struct {
	types.Backend
	told *told
}

func (b plainBackend) DestroyStep(ctx context.Context, step *types.Step, taskUUID string) error {
	b.told.add("destroy " + step.Name)
	return b.Backend.DestroyStep(ctx, step, taskUUID)
}

func TestStepOutputsWithoutFiles(t *testing.T) {
	t.Parallel()
	o := new(told)
	r := New(&types.Config{Stages: []*types.Stage{{Steps: []*types.Step{cmdStep("a", withOutput)}}}},
		plainBackend{dummy.New(), o}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithOutputs(slowKeeper{told: o}))
	require.NoError(t, r.Run(t.Context()))
	assert.Equal(t, []string{"destroy a", "keep a succeeded, without files"}, o.what)
}

// TestFinalizersOutputs: the time the outputs of a finalizer take is not that
// of the finalizers after it.
func TestFinalizersOutputs(t *testing.T) {
	t.Parallel()
	o := new(told)
	r := New(&types.Config{
		FinalizeTimeout: time.Second,
		Stages: []*types.Stage{
			{Steps: []*types.Step{cmdStep("build")}},
			{Finalizer: true, Steps: []*types.Step{cmdStep("first", withOutput)}},
			{Finalizer: true, Steps: []*types.Step{cmdStep("second")}},
		},
	}, newFilesBackend(o), WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
		WithOutputs(slowKeeper{o, 2 * time.Second}))
	r.finalizeGrace = 200 * time.Millisecond
	began := time.Now()
	require.NoError(t, r.Run(t.Context()))
	assert.NoError(t, r.Err())
	assert.Contains(t, o.what, "destroy second", "it ran")
	assert.GreaterOrEqual(t, r.FinalizeDeadline().Sub(began), 3200*time.Millisecond, "the lease is held as much longer")

	r.keeping.past = time.Hour
	assert.Equal(t, maxKeepingTime, r.keeping.total())
}

// TestStepOutputsKilled: a second cancel ends the taking of files.
func TestStepOutputsKilled(t *testing.T) {
	t.Parallel()
	o := new(told)
	kill, killed := context.WithCancelCause(t.Context())
	time.AfterFunc(200*time.Millisecond, func() { killed(errors.New("canceled again")) })
	r := New(&types.Config{Stages: []*types.Stage{{Steps: []*types.Step{cmdStep("a", withOutput)}}}}, newFilesBackend(o),
		WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithKillSignal(kill), WithOutputs(slowKeeper{o, time.Minute}))
	require.NoError(t, r.Run(t.Context()))
	assert.Equal(t, []string{"stop a", "keep a succeeded, too late", "destroy a"}, o.what)
}

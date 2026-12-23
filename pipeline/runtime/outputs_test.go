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
	files snapshot.Backend
	told  *told
	fail  error
}

func newFilesBackend(o *told) *filesBackend {
	backend := dummy.New()
	files, _ := backend.(snapshot.Backend)
	return &filesBackend{Backend: backend, told: o, files: files}
}

func (b *filesBackend) StopStep(_ context.Context, step *types.Step, _ string) error {
	b.told.add("stop " + step.Name)
	return nil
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

func (k slowKeeper) Keep(ctx context.Context, step *types.Step, succeeded bool) {
	time.Sleep(k.time)
	outcome := "failed"
	if succeeded {
		outcome = "succeeded"
	}
	if ctx.Err() != nil {
		outcome += ", too late"
	}
	k.told.add("keep " + step.Name + " " + outcome)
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
		WithOutputs(slowKeeper{o, 1100 * time.Millisecond}))

	require.NoError(t, r.Run(t.Context()))
	assert.Error(t, r.Err())
	assert.Equal(t, []string{
		"stop build", "told build", "keep build succeeded", "destroy build",
		"destroy plain", "told plain",
		"stop test", "told test", "keep test failed", "destroy test",
	}, o.what[:10])
	assert.NotContains(t, o.what, "keep never succeeded")
	assert.LessOrEqual(t, finished["test"], int64(1), "without the time its files took")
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

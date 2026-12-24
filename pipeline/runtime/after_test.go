// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build test

package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/logging"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
)

const afterEcho = dummy.EnvKeyAfterPrefix + dummy.EnvKeyStepEchoEnv

// withAfter gives the step an after of the timeout, with the environment that controls it.
func withAfter(timeout time.Duration, env ...string) func(*backend_types.Step) {
	return func(s *backend_types.Step) {
		s.After = &backend_types.After{Commands: []string{"collect"}, Timeout: timeout}
		s.Environment[afterEcho] = "STRATIM_STEP_STATUS,STRATIM_STEP_EXIT_CODE"
		for i := 0; i < len(env); i += 2 {
			s.Environment[dummy.EnvKeyAfterPrefix+env[i]] = env[i+1]
		}
	}
}

// logsOf gathers the logs of steps by their name.
func logsOf() (logging.Logger, func(string) string) {
	var mu sync.Mutex
	logs := make(map[string]*bytes.Buffer)
	return func(step *backend_types.Step, rc io.ReadCloser) error {
			text, err := io.ReadAll(rc)
			mu.Lock()
			defer mu.Unlock()
			if logs[step.Name] == nil {
				logs[step.Name] = &bytes.Buffer{}
			}
			logs[step.Name].Write(text)
			return err
		}, func(name string) string {
			mu.Lock()
			defer mu.Unlock()
			if logs[name] == nil {
				return ""
			}
			return logs[name].String()
		}
}

// onAfter is a tracer that calls do as the after of the step named name begins.
func onAfter(name string, do func()) *recorder {
	return &recorder{onTrace: func(s *state.State) {
		if s.CurrStep.Name == name && s.CurrStepAfter != nil && s.CurrStepAfter.Status == state.AfterRunning {
			do()
		}
	}}
}

func TestAfter(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		step                    []func(*backend_types.Step)
		commands, after, status string // status is that of the workflow, as a finalizer sees it
		tells                   string // of what the after is told
		says                    string // the error of the step
	}{
		"both pass": {
			step:     []func(*backend_types.Step){withAfter(time.Minute)},
			commands: "success", after: "success", status: "success", tells: "STRATIM_STEP_STATUS=success\nSTRATIM_STEP_EXIT_CODE=0\n",
		},
		"the commands fail": {
			step:     []func(*backend_types.Step){withExitCode(3), withAfter(time.Minute)},
			commands: "failure", after: "success", status: "failure", tells: "STRATIM_STEP_STATUS=failure\nSTRATIM_STEP_EXIT_CODE=3\n",
			says: "exit code 3",
		},
		"the commands time out": {
			step:     []func(*backend_types.Step){withSleep("30s"), withTimeout(50 * time.Millisecond), withAfter(time.Minute)},
			commands: "timeout", after: "success", status: "timeout", tells: "STRATIM_STEP_STATUS=timeout\nSTRATIM_STEP_EXIT_CODE=124\n",
			says: "50ms",
		},
		"the after fails": {
			step:     []func(*backend_types.Step){withAfter(time.Minute, dummy.EnvKeyStepExitCode, "7")},
			commands: "success", after: "failure", status: "failure", says: "after: exit code 7",
		},
		"the after times out": {
			step:     []func(*backend_types.Step){withAfter(50*time.Millisecond, dummy.EnvKeyStepSleep, "30s")},
			commands: "success", after: "timeout", status: "failure", says: "after ran longer than 50ms",
		},
		"the after does not start": {
			step:     []func(*backend_types.Step){withAfter(time.Minute, dummy.EnvKeyStepStartFail, "true")},
			commands: "success", after: "failure", status: "failure", says: "after: it could not start",
		},
		"the after runs out of memory": {
			step:     []func(*backend_types.Step){withAfter(time.Minute, dummy.EnvKeyStepOOMKilled, "true")},
			commands: "success", after: "failure", status: "failure", says: "after: out of memory",
		},
		"both fail, the step as its commands did": {
			step:     []func(*backend_types.Step){withExitCode(3), withAfter(time.Minute, dummy.EnvKeyStepExitCode, "7")},
			commands: "failure", after: "failure", status: "failure", says: "exit code 3",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tracer := &recorder{}
			logger, logs := logsOf()
			r := New(stages(cmdStep("test", test.step...), finalizer("last")), dummy.New(), WithTracer(tracer), WithLogger(logger))
			require.NoError(t, r.Run(t.Context()))

			traces := tracer.states()
			last := findLastTraceByName(traces, "test")
			require.NotNil(t, last.CurrStepAfter)
			assert.True(t, last.CurrStepState.Exited)
			assert.Equal(t, "test-uuid", last.CurrStep.UUID)
			assert.Equal(t, test.commands, last.CurrStepAfter.CommandsStatus)
			assert.Equal(t, test.after, last.CurrStepAfter.Status)
			assert.Equal(t, test.status, statusSeen(t, traces, "last"))
			switch test.says {
			case "":
				assert.NoError(t, last.CurrStepState.Error)
			case "exit code 3":
				assert.Equal(t, 3, last.CurrStepState.ExitCode)
			default:
				assert.ErrorContains(t, last.CurrStepState.Error, test.says)
				assert.NotZero(t, last.CurrStepState.ExitCode, "it failed")
			}
			assert.Contains(t, logs("test"), test.tells)

			var told []string // each once: that it began, then that it ended
			for _, s := range traces {
				if s.CurrStep.Name == "test" && s.CurrStepAfter != nil {
					told = append(told, s.CurrStepAfter.Status)
					assert.Equal(t, s.CurrStepAfter.Status != state.AfterRunning, s.CurrStepState.Exited, "the step runs until its after ended")
				}
			}
			assert.Equal(t, []string{state.AfterRunning, test.after}, told)
		})
	}
}

// The first cancel stops the commands, not the after.
func TestAfterOfACanceledStep(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	tracer := cancelOnStart("slow", cancel)
	logger, logs := logsOf()
	config := stages(cmdStep("slow", withSleep("30s"), withAfter(time.Minute, dummy.EnvKeyStepSleep, "50ms")), finalizer("last"))
	config.AfterTimeout, config.FinalizeTimeout = time.Minute, 2*time.Minute
	r := New(config, dummy.New(), WithTracer(tracer), WithLogger(logger), WithContext(ctx), WithCancelSignal(ctx))
	require.ErrorIs(t, r.Run(t.Context()), pipeline_errors.ErrCancel)

	last := findLastTraceByName(tracer.states(), "slow")
	assert.Equal(t, "killed", last.CurrStepAfter.CommandsStatus)
	assert.Equal(t, "success", last.CurrStepAfter.Status)
	require.ErrorIs(t, last.CurrStepState.Error, pipeline_errors.ErrCancel)
	assert.Contains(t, logs("slow"), "STRATIM_STEP_STATUS=killed\n")
	assert.True(t, ran(tracer.states(), "last"), "the finalizers run after it")
}

// A cancel while the after of a step that passed runs lets it end.
func TestAfterGoesOnWhenCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	tracer := onAfter("test", func() { cancel(pipeline_errors.ErrCancel) })
	r := New(stages(cmdStep("test", withAfter(time.Minute, dummy.EnvKeyStepSleep, "50ms"))), dummy.New(),
		WithTracer(tracer), WithLogger(newTestLogger(t)), WithContext(ctx))
	require.ErrorIs(t, r.Run(t.Context()), pipeline_errors.ErrCancel)

	last := findLastTraceByName(tracer.states(), "test")
	assert.Equal(t, "success", last.CurrStepAfter.CommandsStatus)
	assert.Equal(t, "success", last.CurrStepAfter.Status)
	assert.NoError(t, last.CurrStepState.Error)
}

// What stops the after of a step that passed leaves the step killed: nothing tells that all
// of it was done.
func TestAfterInterrupted(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]string{"a second cancel": "killed", "the agent stops": "killed", "the time after a cancel is up": "timeout"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			kill, signalKill := context.WithCancelCause(t.Context())
			defer signalKill(nil)
			canceled, signalCancel := context.WithCancelCause(t.Context())
			defer signalCancel(nil)
			runner, stopRunner := context.WithCancelCause(t.Context())
			defer stopRunner(nil)
			tracer := onAfter("test", func() {
				cancel(pipeline_errors.ErrCancel)
				switch name {
				case "a second cancel":
					signalCancel(pipeline_errors.ErrCancel)
					signalKill(pipeline_errors.ErrCancel)
				case "the agent stops":
					stopRunner(pipeline_errors.ErrCancel)
				}
			})
			config := stages(cmdStep("test", withAfter(time.Minute, dummy.EnvKeyStepSleep, "30s")))
			if status == "timeout" {
				config.AfterTimeout, config.FinalizeTimeout = 50*time.Millisecond, 50*time.Millisecond
			}
			r := New(config, dummy.New(), WithTracer(tracer), WithLogger(newTestLogger(t)), WithContext(ctx), WithCancelSignal(canceled), WithKillSignal(kill))

			start := time.Now()
			require.Error(t, r.Run(runner))
			assert.Less(t, time.Since(start), 10*time.Second)
			last := findLastTraceByName(tracer.states(), "test")
			assert.Equal(t, "success", last.CurrStepAfter.CommandsStatus)
			assert.Equal(t, status, last.CurrStepAfter.Status)
			require.Error(t, last.CurrStepState.Error, "never a success")
			if status == "killed" {
				assert.ErrorIs(t, last.CurrStepState.Error, pipeline_errors.ErrCancel)
			}
			switch name {
			case "a second cancel":
				assert.Equal(t, "after was canceled", last.CurrStepAfter.Error)
			case "the agent stops":
				assert.Equal(t, "after was stopped", last.CurrStepAfter.Error)
			}
		})
	}
}

// A kill signal before the commands ended leaves no after to start.
func TestAfterNotStartedOnceKilled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	tracer := cancelOnStart("slow", cancel)
	logger, logs := logsOf()
	r := New(stages(cmdStep("slow", withSleep("30s"), withAfter(time.Minute))), dummy.New(),
		WithTracer(tracer), WithLogger(logger), WithContext(ctx), WithKillSignal(ctx))
	require.ErrorIs(t, r.Run(t.Context()), pipeline_errors.ErrCancel)

	last := findLastTraceByName(tracer.states(), "slow")
	assert.Equal(t, "killed", last.CurrStepAfter.Status)
	assert.Zero(t, last.CurrStepAfter.Started)
	assert.NotContains(t, logs("slow"), "STRATIM_STEP_STATUS")
}

// The outputs are read once the after ended, and the step's folder is there for it.
func TestAfterBeforeOutputs(t *testing.T) {
	t.Parallel()
	for _, outputs := range []bool{true, false} {
		what := &told{}
		backend := newFilesBackend(what)
		step := cmdStep("test", withAfter(time.Minute))
		want := []string{"stop test", "destroy test"}
		if outputs {
			withOutput(step)
			want = []string{"stop test", "destroy test", "keep test succeeded", "destroy test"}
		} else {
			want = append(want, "destroy test")
		}
		r := New(stages(step), backend, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithOutputs(slowKeeper{told: what}))
		require.NoError(t, r.Run(t.Context()))
		assert.Equal(t, want, what.what)
	}
}

// afterBackend is a backend as Docker's: of a step whose context ended it tells nothing.
type afterBackend struct {
	backend_types.Backend
	told *told
	lost string // the UUID of a step whose container cannot be waited for
}

func (b *afterBackend) StartStep(ctx context.Context, step *backend_types.Step, taskUUID string) error {
	b.told.add("start " + step.UUID)
	return b.Backend.StartStep(ctx, step, taskUUID)
}

func (b *afterBackend) WaitStep(ctx context.Context, step *backend_types.Step, taskUUID string) (*backend_types.State, error) {
	if step.UUID == b.lost {
		return nil, errors.New("connection reset")
	}
	ended, err := b.Backend.WaitStep(ctx, step, taskUUID)
	b.told.add("ended " + step.UUID)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return ended, err
}

func (b *afterBackend) DestroyStep(ctx context.Context, step *backend_types.Step, taskUUID string) error {
	b.told.add("destroy " + step.UUID)
	return b.Backend.DestroyStep(ctx, step, taskUUID)
}

// Services run until the after of the steps ended, also with no finalizer, and the after is
// told that the commands did not end by themselves.
func TestAfterWithAService(t *testing.T) {
	t.Parallel()
	for status, code := range map[string]string{"killed": "130", "timeout": "124"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			tracer := cancelOnStart("test", func(cause error) {
				if status == "timeout" {
					cause = context.DeadlineExceeded
				}
				cancel(cause)
			})
			what := &told{}
			logger, logs := logsOf()
			config := stages(cmdStep("db", withUnboundedService()), cmdStep("test", withSleep("30s"), withAfter(time.Minute, dummy.EnvKeyStepSleep, "100ms")))
			config.AfterTimeout, config.FinalizeTimeout = time.Minute, time.Minute
			r := New(config, &afterBackend{Backend: dummy.New(), told: what}, WithTracer(tracer), WithLogger(logger), WithContext(ctx))
			require.ErrorIs(t, r.Run(t.Context()), pipeline_errors.ErrCancel)

			last := findLastTraceByName(tracer.states(), "test")
			assert.Equal(t, status, last.CurrStepAfter.CommandsStatus)
			assert.Equal(t, code, strconv.Itoa(last.CurrStepAfter.CommandsExitCode))
			assert.Equal(t, "success", last.CurrStepAfter.Status)
			assert.Contains(t, logs("test"), "STRATIM_STEP_STATUS="+status+"\nSTRATIM_STEP_EXIT_CODE="+code+"\n")
			what.mu.Lock()
			defer what.mu.Unlock()
			db, after := slices.Index(what.what, "ended db-uuid"), slices.Index(what.what, "ended test-uuid-after")
			assert.GreaterOrEqual(t, after, 0)
			assert.True(t, db < 0 || db > after, "the service is there for the after: %v", what.what)
		})
	}
}

// The time of an after does not pass while the server is away, and it is told anew when
// it began.
func TestAfterWhileTheServerIsAway(t *testing.T) {
	t.Parallel()
	const timeout = 500 * time.Millisecond
	var once sync.Once
	tracer := onAfter("test", func() { once.Do(func() { time.Sleep(2100 * time.Millisecond) }) })
	r := New(stages(cmdStep("test", withAfter(timeout))), dummy.New(), WithTracer(tracer), WithLogger(newTestLogger(t)))
	r.finalizeGrace = time.Millisecond
	require.NoError(t, r.Run(t.Context()))
	var began []int64
	for _, s := range tracer.states() {
		if s.CurrStepAfter != nil {
			began = append(began, s.CurrStepAfter.Started)
		}
	}
	assert.Equal(t, "success", findLastTraceByName(tracer.states(), "test").CurrStepAfter.Status)
	require.Len(t, began, 3)
	assert.Greater(t, began[1], began[0]+1)
	assert.Equal(t, began[1], began[2])
}

// The container of an after that was lost is removed before the next step runs.
func TestAfterLost(t *testing.T) {
	t.Parallel()
	what := &told{}
	r := New(stages(cmdStep("test", withAfter(time.Minute)), cmdStep("next", func(s *backend_types.Step) { s.OnFailure = true })),
		&afterBackend{Backend: dummy.New(), told: what, lost: "test-uuid-after"}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)))
	require.NoError(t, r.Run(t.Context()))
	gone, next := slices.Index(what.what, "destroy test-uuid-after"), slices.Index(what.what, "start next-uuid")
	assert.GreaterOrEqual(t, gone, 0)
	assert.Less(t, gone, next, "%v", what.what)
}

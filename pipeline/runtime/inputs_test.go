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
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
)

// bringer brings files after a while, or fails.
type bringer struct {
	told  *told
	time  time.Duration
	err   error
	files []delivery.File
}

func (b bringer) Bring(ctx context.Context, step *types.Step, start func([]delivery.File, func()) error) error {
	b.told.add("bring " + step.Name)
	select {
	case <-time.After(b.time):
	case <-ctx.Done():
		return ctx.Err()
	}
	if b.err != nil {
		return b.err
	}
	return start(b.files, func() {})
}

// placing tells which files its steps start with.
type placing struct {
	types.Backend
	told *told
}

func (p placing) StartStep(ctx context.Context, step *types.Step, taskUUID string) error {
	p.told.add("start " + step.Name)
	return p.Backend.StartStep(ctx, step, taskUUID)
}

func (b bringer) Tell(step *types.Step, text string) { b.told.add("tell " + step.Name + ": " + text) }

func (placing) Folders(context.Context) error { return nil }

func (p placing) StartStepWith(ctx context.Context, step *types.Step, taskUUID string, files []delivery.File, placed func()) error {
	for _, f := range files {
		p.told.add("place " + f.Path)
	}
	placed()
	return p.StartStep(ctx, step, taskUUID)
}

func withInput(workflow string) func(*types.Step) {
	return func(step *types.Step) {
		step.Inputs, step.InputsDeclared = []*types.Input{{Step: "build", Output: "packages", Workflow: workflow}}, true
	}
}

// inFolder is what the step a, which names inputs, tells first.
const inFolder = "tell a: " + ownFolder

func onlyCheckout(step *types.Step) { step.InputsDeclared = true }

func oneStep(step *types.Step) *types.Config {
	return &types.Config{Stages: []*types.Stage{{Steps: []*types.Step{step}}}}
}

var oneFile = []delivery.File{{Path: "a.deb", Size: 1, Open: func() io.Reader { return strings.NewReader("a") }}}

func TestStepInputs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		step    *types.Step
		bring   bringer
		without bool // nobody brings them
		want    []string
		fails   string
	}{
		"of another workflow": {step: cmdStep("a", withInput("pkg")), bring: bringer{files: oneFile}, want: []string{inFolder, "bring a", "place a.deb", "start a"}},
		"of the same one":     {step: cmdStep("a", withInput("")), bring: bringer{files: oneFile}, want: []string{inFolder, "bring a", "place a.deb", "start a"}},
		"only the checkout":   {step: cmdStep("a", onlyCheckout), want: []string{inFolder, "start a"}},
		"and nobody to tell":  {step: cmdStep("a", onlyCheckout), without: true, want: []string{"start a"}},
		"no inputs":           {step: cmdStep("a"), want: []string{"start a"}},
		"not got":             {step: cmdStep("a", withInput("pkg")), bring: bringer{err: errors.New("its files expired")}, want: []string{inFolder, "bring a"}, fails: "its files expired"},
		"nobody brings them":  {step: cmdStep("a", withInput("pkg")), without: true, fails: "nothing here brings their files"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := new(told)
			c.bring.told = o
			tracer := newTestTracer(t)
			options := []Option{WithTracer(tracer), WithLogger(newTestLogger(t))}
			if !c.without {
				options = append(options, WithInputs(c.bring))
			}
			err := New(oneStep(c.step), placing{dummy.New(), o}, options...).Run(t.Context())
			assert.Equal(t, c.want, o.what)
			if c.fails == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, c.fails)
			at := indexOfTrace(getTracerStates(tracer), func(s state.State) bool {
				return s.CurrStepState.Exited && s.CurrStepState.Error != nil && strings.Contains(s.CurrStepState.Error.Error(), c.fails)
			})
			assert.GreaterOrEqual(t, at, 0, "the step tells why")
		})
	}
}

// A step that cannot start fails, for whatever reason; if its failure is ignored the
// next ones run and the workflow is a success.
func TestIgnoredStepThatCannotStart(t *testing.T) {
	t.Parallel()
	ignored := func(step *types.Step) { step.Failure = string(metadata.FailureIgnore) }
	for name, change := range map[string]func(*types.Step){
		"its inputs":  withInput("pkg"),
		"the backend": func(step *types.Step) { step.Environment[dummy.EnvKeyStepStartFail] = "true" },
		"detached": func(step *types.Step) {
			step.Environment[dummy.EnvKeyStepStartFail] = "true"
			step.Detached = true
		},
	} {
		for _, ignores := range []bool{true, false} {
			t.Run(fmt.Sprint(name, " ", ignores), func(t *testing.T) {
				t.Parallel()
				o, tracer := new(told), newTestTracer(t)
				step := cmdStep("a", change)
				if ignores {
					ignored(step)
				}
				config := &types.Config{Stages: []*types.Stage{{Steps: []*types.Step{step}}, {Steps: []*types.Step{cmdStep("b")}}}}
				err := New(config, placing{dummy.New(), o}, WithTracer(tracer), WithLogger(newTestLogger(t)),
					WithInputs(bringer{told: o, err: errors.New("its files expired")})).Run(t.Context())
				at := indexOfTrace(getTracerStates(tracer), func(s state.State) bool {
					return s.CurrStep.Name == "a" && s.CurrStepState.Exited && s.CurrStepState.Error != nil
				})
				assert.GreaterOrEqual(t, at, 0, "the step tells why")
				if ignores {
					require.NoError(t, err)
					assert.Contains(t, o.what, "start b")
				} else {
					require.Error(t, err)
					assert.NotContains(t, o.what, "start b")
				}
			})
		}
	}
}

// A backend that has no folders does not start such a step.
func TestStepInputsWithoutPlaces(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*types.Step){"files": withInput("pkg"), "none": onlyCheckout} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := new(told)
			err := New(oneStep(cmdStep("a", change)), plainBackend{dummy.New(), o}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
				WithInputs(bringer{told: o})).Run(t.Context())
			assert.ErrorContains(t, err, "the dummy backend cannot give it a folder of its own yet")
			assert.Empty(t, o.what, "nothing is brought or told")
		})
	}
}

// tellingBackend tells of the folder of the step at each call.
type tellingBackend struct{ *filesBackend }

func (b tellingBackend) StartStep(ctx context.Context, step *types.Step, taskUUID string) error {
	delivery.Tell(ctx, "at the start")
	return b.filesBackend.StartStep(ctx, step, taskUUID)
}

func (b tellingBackend) StopStep(ctx context.Context, step *types.Step, taskUUID string) error {
	delivery.Tell(ctx, "at the stop")
	return b.filesBackend.StopStep(ctx, step, taskUUID)
}

func (b tellingBackend) DestroyStep(ctx context.Context, step *types.Step, taskUUID string) error {
	delivery.Tell(ctx, "at the end")
	return b.filesBackend.DestroyStep(ctx, step, taskUUID)
}

// What a backend tells of the folder of a step is in the log of the step, whenever it is.
func TestBackendTellsOfTheFolder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		step *types.Step
		want []string
	}{
		"plain":        {cmdStep("a"), []string{"tell a: at the start", "tell a: at the end", "destroy a"}},
		"with outputs": {cmdStep("a", withOutput), []string{"tell a: at the start", "tell a: at the stop", "stop a", "keep a succeeded", "tell a: at the end", "destroy a"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := new(told)
			require.NoError(t, New(oneStep(c.step), tellingBackend{newFilesBackend(o)}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
				WithInputs(bringer{told: o}), WithOutputs(slowKeeper{told: o})).Run(t.Context()))
			assert.Equal(t, c.want, o.what)
		})
	}
}

// A cancel ends the wait for files, and the step is a canceled one.
func TestStepInputsCanceled(t *testing.T) {
	t.Parallel()
	o := new(told)
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(pipeline_errors.ErrCancel) })
	began := time.Now()
	err := New(oneStep(cmdStep("a", withInput("pkg"))), placing{dummy.New(), o}, WithContext(ctx), WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
		WithInputs(bringer{told: o, time: time.Minute})).Run(t.Context())
	assert.ErrorIs(t, err, pipeline_errors.ErrCancel)
	assert.Less(t, time.Since(began), 10*time.Second)
	assert.Equal(t, []string{inFolder, "bring a"}, o.what)
}

// The time the inputs of a finalizer take is not that of the finalizers.
func TestFinalizersInputs(t *testing.T) {
	t.Parallel()
	o := new(told)
	r := New(&types.Config{
		FinalizeTimeout: time.Second,
		Stages: []*types.Stage{
			{Steps: []*types.Step{cmdStep("build")}},
			{Finalizer: true, Steps: []*types.Step{cmdStep("first", withInput("pkg"))}},
			{Finalizer: true, Steps: []*types.Step{cmdStep("second")}},
		},
	}, placing{dummy.New(), o}, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)),
		WithInputs(bringer{told: o, time: 2 * time.Second, files: oneFile}))
	r.finalizeGrace = 200 * time.Millisecond
	require.NoError(t, r.Run(t.Context()))
	assert.NoError(t, r.Err())
	assert.Equal(t, []string{"start build", "tell first: " + ownFolder, "bring first", "place a.deb", "start first", "start second"}, o.what)
	assert.InDelta(t, 2, r.keeping.total().Seconds(), 0.5)
}

// Copyright 2023 Woodpecker Authors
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

package runtime

import (
	"context"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/logging"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/tracing"
)

// Option configures a Runtime.
type Option func(*Runtime)

// WithLogger sets the function used to stream step logs.
func WithLogger(logger logging.Logger) Option {
	return func(r *Runtime) {
		r.logger = logger
	}
}

// WithTracer sets the tracer used to report step state changes.
func WithTracer(tracer tracing.Tracer) Option {
	return func(r *Runtime) {
		r.tracer = tracer
	}
}

// OutputKeeper keeps the outputs of steps.
type OutputKeeper interface {
	// Keep takes the files of a step that ended, was stopped and told of, and
	// returns once the steps after it may start. What becomes of the files
	// changes nothing for the step. files is nil with a backend that has none
	// to give.
	Keep(ctx context.Context, step *backend_types.Step, files snapshot.Backend, succeeded bool)
	// Lost is told of a step whose files cannot be taken, and why: it did not start, or
	// could not be ended.
	Lost(step *backend_types.Step, err error)
}

// WithOutputs sets who keeps the outputs of steps.
func WithOutputs(outputs OutputKeeper) Option {
	return func(r *Runtime) {
		r.outputs = outputs
	}
}

// InputBringer brings the files of the inputs of steps.
type InputBringer interface {
	// Bring calls start once it has all files of the inputs of the step, checked; start
	// calls placed once they are in its workspace. It gives the error of start. If it
	// cannot get them it gives an error that tells the user why, without a start.
	Bring(ctx context.Context, step *backend_types.Step, start func(files []delivery.File, placed func()) error) error
	// Tell writes in the log of a step what is to be told of its folder.
	Tell(step *backend_types.Step, text string)
}

// WithInputs sets who brings the inputs of steps. Without, a step with files to be
// brought does not start.
func WithInputs(inputs InputBringer) Option {
	return func(r *Runtime) {
		r.inputs = inputs
	}
}

// WithContext sets the workflow execution context.
func WithContext(ctx context.Context) Option {
	return func(r *Runtime) {
		r.ctx = ctx
	}
}

// WithCancelSignal sets a context that ends when the workflow is canceled,
// heard also after the workflow's context ended: a cancel then stops the
// finalizers, unless it came before they started.
func WithCancelSignal(ctx context.Context) Option {
	return func(r *Runtime) {
		r.cancelSignal = ctx
	}
}

// WithKillSignal sets a context that ends when the finalizers are to be
// stopped too, by a second cancel: whenever it comes, the finalizer running
// is stopped and the ones left do not start.
func WithKillSignal(ctx context.Context) Option {
	return func(r *Runtime) {
		r.killSignal = ctx
	}
}

// WithDescription sets the descriptive key-value pairs attached to every log line.
func WithDescription(desc map[string]string) Option {
	return func(r *Runtime) {
		r.description = desc
	}
}

// WithTaskUUID sets a specific task UUID instead of the auto-generated one.
func WithTaskUUID(uuid string) Option {
	return func(r *Runtime) {
		r.taskUUID = uuid
	}
}

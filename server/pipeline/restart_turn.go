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

package pipeline

import (
	"context"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// Turn waits until the config of a plan may be built, which keeps a processor busy,
// and gives what ends that; its error is the one of the plan.
type Turn func(ctx context.Context) (done func(), err error)

// errNoTurn is a config that was not built as its turn did not come.
type errNoTurn struct{ cause error }

func (e *errNoTurn) Error() string { return e.cause.Error() }

func (e *errNoTurn) Unwrap() error { return e.cause }

// buildTurn is the turn of one build. It is left while the forge is asked for the
// revisions of checkouts: a forge that does not answer holds up its own plan only.
type buildTurn struct {
	ctx      context.Context //nolint:containedctx // of the build, as the resolver's
	take     Turn
	done     func()
	checkout builder.CheckoutResolver
}

// begin is an option of parsePipeline, which has all it asks services for by then.
func (t *buildTurn) begin(b *builder.PipelineBuilder) error {
	if b.Checkout != nil {
		t.checkout, b.Checkout = b.Checkout, t
	}
	return t.enter()
}

func (t *buildTurn) enter() error {
	done, err := t.take(t.ctx)
	if err != nil {
		return &errNoTurn{err}
	}
	t.done = done
	return nil
}

func (t *buildTurn) leave() {
	if t.done != nil {
		t.done()
		t.done = nil
	}
}

func (t *buildTurn) Resolve(checkouts []yaml_types.Checkout) ([]builder.ResolvedCheckout, error) {
	t.leave()
	resolved, err := t.checkout.Resolve(checkouts)
	if err != nil {
		return nil, err
	}
	return resolved, t.enter()
}

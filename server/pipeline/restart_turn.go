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
	"errors"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Turn waits until the config of a plan or a preview may be built, which keeps a
// processor busy, and gives what ends that; its error is the one of the plan.
type Turn func(ctx context.Context) (done func(), err error)

// errNoTurn is a config that was not built as its turn did not come.
type errNoTurn struct{ cause error }

func (e *errNoTurn) Error() string { return e.cause.Error() }

func (e *errNoTurn) Unwrap() error { return e.cause }

// parseInTurn is parsePipeline whose build waits for its turn, unless that is nil.
func parseInTurn(ctx context.Context, take Turn, forge forge.Forge, store store.Store, pipeline *model.Pipeline, user *model.User, repo *model.Repo, is model.SettingsInForce, files []*forge_types.FileMeta, envs map[string]string, opts ...func(*builder.PipelineBuilder) error) ([]*builder.Item, error) {
	if take != nil {
		turn := &buildTurn{ctx: ctx, take: take}
		defer turn.leave()
		// first: the others may read the config too
		opts = append([]func(*builder.PipelineBuilder) error{turn.begin}, opts...)
	}
	return parsePipeline(ctx, forge, store, pipeline, user, repo, is, files, envs, opts...)
}

// notBuilt is why a request gets no answer about the config, from what parseInTurn
// gives; nil if it has one, be it that the config is wrong. An *ErrUnavailable may
// be another time.
func notBuilt(ctx context.Context, repo *model.Repo, parseErr error) error {
	if out := ctx.Err(); out != nil {
		// first: a service may go on without what it did not get in time, and the
		// config is not to be blamed for that
		return out
	}
	if waited, ok := errors.AsType[*errNoTurn](parseErr); ok {
		return waited.cause
	}
	if out, ok := errors.AsType[*errUnavailable](parseErr); ok {
		log.Error().Err(out).Str("repo", repo.FullName).Msg("cannot build the config for a request")
		return out.toRequest()
	}
	return nil
}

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

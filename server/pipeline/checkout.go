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

package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// CheckoutBaseBudget is the time checkoutParallel repositories are
	// resolved in.
	checkoutBaseBudget = 10 * time.Second
	// CheckoutParallel is the repositories resolved at once.
	checkoutParallel = 4
)

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// checkoutResolver resolves the checkouts of a pipeline's workflows on
// the forge, each repository, ref and fallback once: the revisions it
// resolved are the pipeline's Checkout, which a later build of the
// pipeline (an approval, a restart) takes again without asking the forge.
type checkoutResolver struct {
	ctx      context.Context
	forge    forge.Forge
	store    store.Store
	user     *model.User
	pipeline *model.Pipeline

	// added tells that the pipeline's Checkout has revisions to store
	added bool
	// baseline is the previous pipeline of the line, once read
	baseline     *model.Pipeline
	baselineRead bool
}

func newCheckoutResolver(ctx context.Context, forge forge.Forge, store store.Store, user *model.User, pipeline *model.Pipeline) *checkoutResolver {
	return &checkoutResolver{ctx: ctx, forge: forge, store: store, user: user, pipeline: pipeline}
}

// Resolve gives the revisions of the checkouts, resolving on the forge
// those the pipeline has none of yet. The builder asks for one workflow
// at a time. Those resolved are the pipeline's even if another failed: a
// restart asks for the others only.
func (r *checkoutResolver) Resolve(checkouts []yaml_types.Checkout) ([]builder.ResolvedCheckout, error) {
	var missing []*model.CheckoutRepo
	for _, c := range checkouts {
		if findCheckout(r.pipeline.Checkout, c) == nil && findCheckout(missing, c) == nil {
			missing = append(missing, &model.CheckoutRepo{Name: c.EnvName(), Repo: c.Repo, Ref: c.Ref, Fallback: c.Fallback})
		}
	}
	if len(missing) > 0 {
		ctx, cancel := context.WithTimeout(r.ctx, checkoutBudget(len(missing)))
		defer cancel()
		g, ctx := errgroup.WithContext(ctx)
		g.SetLimit(checkoutParallel)
		for _, m := range missing {
			g.Go(func() error { return r.resolve(ctx, m) })
		}
		err := g.Wait()
		baseline := r.readBaseline()
		// a restart copies the pipeline: its slice is the old one's
		checkout := slices.Clone(r.pipeline.Checkout)
		for _, m := range missing {
			if m.SHA != "" {
				compareCheckout(baseline, m)
				checkout = append(checkout, m)
				r.added = true
			}
		}
		r.pipeline.Checkout = checkout
		if err != nil {
			return nil, err
		}
	}

	resolved := make([]builder.ResolvedCheckout, 0, len(checkouts))
	for _, c := range checkouts {
		got := findCheckout(r.pipeline.Checkout, c)
		ref := got.Branch
		if ref == "" {
			ref = got.SHA
		}
		resolved = append(resolved, builder.ResolvedCheckout{Name: c.EnvName(), Repo: got.Repo, Ref: ref, SHA: got.SHA, Remote: got.Remote})
	}
	return resolved, nil
}

// checkoutBudget is the time n repositories are resolved in: up to 5 calls
// of the forge each, checkoutParallel at once.
func checkoutBudget(n int) time.Duration {
	return checkoutBaseBudget * time.Duration((n+checkoutParallel-1)/checkoutParallel)
}

func findCheckout(list []*model.CheckoutRepo, c yaml_types.Checkout) *model.CheckoutRepo {
	i := slices.IndexFunc(list, func(got *model.CheckoutRepo) bool { return got.SameAsk(c.Repo, c.Ref, c.Fallback) })
	if i < 0 {
		return nil
	}
	return list[i]
}

// resolve sets the revision of c: the commit asked for; else the branch
// asked for; else the first branch the repository has of the pipeline's
// (for a pull request its source, then its target), the fallback, and
// its default branch.
func (r *checkoutResolver) resolve(ctx context.Context, c *model.CheckoutRepo) error {
	owner, name, _ := strings.Cut(c.Repo, "/")
	repo, err := retryForge(ctx, func() (*model.Repo, error) {
		return r.forge.Repo(ctx, r.user, "", owner, name)
	})
	// public repositories only, as the steps get no credentials of them:
	// a private one is told as one not found
	if errors.Is(err, forge_types.ErrRepoNotFound) || (err == nil && private(repo)) {
		return fmt.Errorf("%s is not found, or is private: a private repository can not be checked out yet", c.Repo)
	}
	if err != nil {
		return &errUnavailable{cause: &forgeAway{repo: c.Repo, cause: err}}
	}
	c.Remote = repo.Clone

	// a commit is taken as named: the forge is not asked whether it has it
	if commitSHA.MatchString(strings.ToLower(c.Ref)) {
		c.SHA, c.Rule = strings.ToLower(c.Ref), model.CheckoutRuleCommit
		return nil
	}

	type candidate struct{ branch, rule string }
	candidates := []candidate{{c.Ref, model.CheckoutRuleRef}}
	if c.Ref == "" {
		candidates = []candidate{
			{r.pipeline.SourceBranch, model.CheckoutRuleSameBranch},
			{r.pipeline.Branch, model.CheckoutRuleSameBranch},
			{c.Fallback, model.CheckoutRuleFallback},
			{repo.Branch, model.CheckoutRuleDefault},
		}
	}
	var tried []string
	for _, next := range candidates {
		if next.branch == "" || slices.Contains(tried, next.branch) {
			continue
		}
		tried = append(tried, next.branch)
		commit, err := retryForge(ctx, func() (*model.Commit, error) {
			return r.forge.BranchHead(ctx, r.user, repo, next.branch)
		})
		if errors.Is(err, forge_types.ErrBranchNotFound) {
			continue
		}
		if err != nil {
			return &errUnavailable{cause: &forgeAway{repo: c.Repo, cause: err}}
		}
		c.SHA, c.Branch, c.Rule = commit.SHA, next.branch, next.rule
		return nil
	}
	return fmt.Errorf("%s has no branch %s", c.Repo, strings.Join(tried, ", "))
}

// private tells a repository the steps could not clone without
// credentials: a forge sets IsSCMPrivate; ForgeVisibility only some do.
func private(repo *model.Repo) bool {
	return repo.IsSCMPrivate || (repo.ForgeVisibility != "" && repo.ForgeVisibility != model.VisibilityPublic)
}

// retryForge calls the forge again once if it fails other than with an
// answer: not for a missing repository or branch, nor when it limits the
// calls.
func retryForge[T any](ctx context.Context, call func() (T, error)) (T, error) {
	got, err := call()
	if err == nil || errors.Is(err, forge_types.ErrRepoNotFound) || errors.Is(err, forge_types.ErrBranchNotFound) ||
		errors.Is(err, forge_types.ErrRateLimited) || ctx.Err() != nil {
		return got, err
	}
	return call()
}

// forgeAway is the error of the forge about the repository: a pipeline is told it as
// forgeError tells it.
type forgeAway struct {
	repo  string
	cause error
}

func (e *forgeAway) Error() string { return forgeError(e.repo, e.cause).Error() }

// toRequest is what a request is told, which made no pipeline to run again.
func (e *forgeAway) toRequest() string {
	limited, ok := errors.AsType[*forge_types.RateLimitError](e.cause)
	switch {
	case ok && !limited.Reset.IsZero():
		return fmt.Sprintf("%s: the forge limits the calls until %s: ask again after it", e.repo, limited.Reset.UTC().Format(time.RFC3339))
	case errors.Is(e.cause, forge_types.ErrRateLimited):
		return e.repo + ": the forge limits the calls: ask again later"
	}
	return e.Error()
}

func (e *forgeAway) Unwrap() error { return e.cause }

func forgeError(repo string, err error) error {
	switch {
	case errors.Is(err, forge_types.ErrRateLimited):
		if limited, ok := errors.AsType[*forge_types.RateLimitError](err); ok && !limited.Reset.IsZero() {
			return fmt.Errorf("%s: the forge limits the calls of the repository's user until %s: run the pipeline again after it",
				repo, limited.Reset.UTC().Format(time.RFC3339))
		}
		return fmt.Errorf("%s: the forge limits the calls of the repository's user: run the pipeline again later", repo)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: the forge did not answer in time", repo)
	}
	return fmt.Errorf("%s: %w", repo, err)
}

// readBaseline is the previous pipeline of the line, read once; none if
// there is none, or it can not be read, or the number of this one is not known yet.
func (r *checkoutResolver) readBaseline() *model.Pipeline {
	if r.baselineRead || r.pipeline.Number == 0 {
		return r.baseline
	}
	r.baselineRead = true
	prev, err := r.store.PipelineCheckoutBaseline(r.pipeline)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Error().Err(err).Int64("pipeline", r.pipeline.Number).Msg("could not read the checkout of the previous pipeline")
		}
		return nil
	}
	r.baseline = prev
	return prev
}

// compareCheckout tells whether c moved since the previous pipeline of the
// line: against its revision of the same ask, else of the same repository.
func compareCheckout(baseline *model.Pipeline, c *model.CheckoutRepo) {
	if baseline == nil {
		return
	}
	i := slices.IndexFunc(baseline.Checkout, func(p *model.CheckoutRepo) bool { return p != nil && p.SameAsk(c.Repo, c.Ref, c.Fallback) })
	if i < 0 {
		i = slices.IndexFunc(baseline.Checkout, func(p *model.CheckoutRepo) bool { return p != nil && p.Repo == c.Repo })
	}
	if i < 0 {
		return
	}
	prev := baseline.Checkout[i]
	c.PrevSHA, c.PrevNumber, c.Moved = prev.SHA, baseline.Number, prev.SHA != c.SHA
}

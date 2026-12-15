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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// checkoutForge is a forge of repositories with branches at commits, that
// counts the calls and fails those it is told to.
type checkoutForge struct {
	forge.Forge
	mu       sync.Mutex
	branches map[string]map[string]string // repo → branch → sha
	defaults map[string]string
	private  map[string]bool
	fail     map[string][]error // repo or repo@branch → errors of the next calls
	calls    []string
}

func (f *checkoutForge) next(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, key)
	if errs := f.fail[key]; len(errs) > 0 {
		f.fail[key] = errs[1:]
		return errs[0]
	}
	return nil
}

func (f *checkoutForge) Repo(_ context.Context, _ *model.User, _ model.ForgeRemoteID, owner, name string) (*model.Repo, error) {
	full := owner + "/" + name
	if err := f.next(full); err != nil {
		return nil, err
	}
	if _, ok := f.branches[full]; !ok {
		return nil, errors.Join(errors.New("404"), forge_types.ErrRepoNotFound)
	}
	// as GitHub's: no Visibility, IsSCMPrivate only
	return &model.Repo{
		Owner: owner, Name: name, FullName: full, Branch: f.defaults[full], Clone: "https://forge/" + full + ".git",
		IsSCMPrivate: f.private[full],
	}, nil
}

func (f *checkoutForge) BranchHead(_ context.Context, _ *model.User, r *model.Repo, branch string) (*model.Commit, error) {
	if err := f.next(r.FullName + "@" + branch); err != nil {
		return nil, err
	}
	sha, ok := f.branches[r.FullName][branch]
	if !ok {
		return nil, errors.Join(errors.New("404"), forge_types.ErrBranchNotFound)
	}
	return &model.Commit{SHA: sha}, nil
}

func newCheckoutForge() *checkoutForge {
	return &checkoutForge{
		branches: map[string]map[string]string{
			"MariaDB/server": {"main": "srv-main", "11.8": "srv-118", "feat": "srv-feat"},
			"o/tools":        {"trunk": "tools-trunk"},
			"o/docs":         {"main": "docs-main", "dev": "docs-dev"},
			"o/secret":       {"main": "secret-main"},
		},
		private:  map[string]bool{"o/secret": true},
		defaults: map[string]string{"MariaDB/server": "main", "o/tools": "trunk", "o/docs": "main"},
		fail:     make(map[string][]error),
	}
}

func resolveCheckout(t *testing.T, f *checkoutForge, s *store_mocks.MockStore, p *model.Pipeline, checkouts ...yaml_types.Checkout) (map[string]string, error) {
	t.Helper()
	if s == nil {
		s = store_mocks.NewMockStore(t)
		s.On("PipelineCheckoutBaseline", mock.Anything).Return(nil, store_types.ErrRecordNotExist).Maybe()
	}
	r := newCheckoutResolver(t.Context(), f, s, &model.User{ID: 1}, p)
	resolved, err := r.Resolve(checkouts)
	if err != nil {
		return nil, err
	}
	got := make(map[string]string)
	for _, c := range resolved {
		got[c.Name] = c.Ref + " " + c.SHA
	}
	return got, nil
}

// TestCheckoutRule: the pipeline's branch, a pull request's source first;
// else the fallback; else the default branch; a ref or a commit asked for
// in place of it.
func TestCheckoutRule(t *testing.T) {
	f := newCheckoutForge()
	p := &model.Pipeline{ID: 1, Event: model.EventPull, Branch: "dev", SourceBranch: "feat"}
	got, err := resolveCheckout(t, f, nil, p,
		yaml_types.Checkout{Repo: "MariaDB/server", Fallback: "11.8"},
		yaml_types.Checkout{Repo: "o/docs", Fallback: "11.8"},
		yaml_types.Checkout{Repo: "o/tools", Fallback: "11.8"},
		yaml_types.Checkout{Repo: "MariaDB/server", Name: "old", Ref: "11.8"},
		yaml_types.Checkout{Repo: "MariaDB/server", Name: "pinned", Ref: "0123456789abcdef0123456789abcdef01234567"},
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"SERVER": "feat srv-feat",     // the source branch
		"DOCS":   "dev docs-dev",      // the target branch
		"TOOLS":  "trunk tools-trunk", // no 11.8: the default branch
		"OLD":    "11.8 srv-118",
		"PINNED": "0123456789abcdef0123456789abcdef01234567 0123456789abcdef0123456789abcdef01234567",
	}, got)
	rules := make(map[string]string)
	for _, c := range p.Checkout {
		rules[c.Name] = c.Rule
		assert.Equal(t, "https://forge/"+c.Repo+".git", c.Remote)
	}
	assert.Equal(t, map[string]string{
		"SERVER": model.CheckoutRuleSameBranch, "DOCS": model.CheckoutRuleSameBranch, "TOOLS": model.CheckoutRuleDefault,
		"OLD": model.CheckoutRuleRef, "PINNED": model.CheckoutRuleCommit,
	}, rules)
	assert.NotContains(t, f.calls, "MariaDB/server@0123456789abcdef0123456789abcdef01234567", "a commit is not looked up")

	f2 := newCheckoutForge()
	got, err = resolveCheckout(t, f2, nil, &model.Pipeline{ID: 2, Event: model.EventPush, Branch: "topic"},
		yaml_types.Checkout{Repo: "MariaDB/server", Fallback: "11.8"})
	require.NoError(t, err)
	assert.Equal(t, "11.8 srv-118", got["SERVER"], "no branch of the push: the fallback")
	for _, c := range []string{"MariaDB/server@topic", "MariaDB/server@11.8"} {
		assert.Contains(t, f2.calls, c)
	}
	assert.NotContains(t, f2.calls, "MariaDB/server@main")
}

// TestCheckoutOnce: the revisions are the pipeline's: other workflows, and
// a restart that copies the pipeline, get them without asking the forge,
// even if the branch moved.
func TestCheckoutOnce(t *testing.T) {
	f := newCheckoutForge()
	p := &model.Pipeline{ID: 1, Event: model.EventPush, Branch: "main"}
	server := yaml_types.Checkout{Repo: "MariaDB/server"}
	_, err := resolveCheckout(t, f, nil, p, server, server)
	require.NoError(t, err)
	assert.Equal(t, []string{"MariaDB/server", "MariaDB/server@main"}, f.calls, "asked once for the two")

	f.branches["MariaDB/server"]["main"] = "srv-main-2"
	f.calls = nil
	got, err := resolveCheckout(t, f, nil, p, server, yaml_types.Checkout{Repo: "MariaDB/server", Name: "again"})
	require.NoError(t, err)
	assert.Empty(t, f.calls, "another workflow")
	assert.Equal(t, "main srv-main", got["AGAIN"], "the same ask under another name")

	restart := createNewOutOfOld(p)
	got, err = resolveCheckout(t, f, nil, restart, server)
	require.NoError(t, err)
	assert.Empty(t, f.calls, "a restart")
	assert.Equal(t, "main srv-main", got["SERVER"])

	got, err = resolveCheckout(t, f, nil, restart, yaml_types.Checkout{Repo: "MariaDB/server", Ref: "11.8"})
	require.NoError(t, err)
	assert.Equal(t, "11.8 srv-118", got["SERVER"], "an ask the pipeline had not is resolved")
	assert.Len(t, restart.Checkout, 2)
	assert.Len(t, p.Checkout, 1, "the old pipeline is not changed")
}

func TestCheckoutFails(t *testing.T) {
	p := func() *model.Pipeline { return &model.Pipeline{ID: 1, Event: model.EventPush, Branch: "main"} }

	_, err := resolveCheckout(t, newCheckoutForge(), nil, p(), yaml_types.Checkout{Repo: "MariaDB/server", Ref: "12.0"})
	assert.EqualError(t, err, "MariaDB/server has no branch 12.0", "a ref asked for is not replaced")

	_, err = resolveCheckout(t, newCheckoutForge(), nil, p(), yaml_types.Checkout{Repo: "o/private"})
	assert.EqualError(t, err, "o/private is not found, or is private: a private repository can not be checked out yet")
	f0 := newCheckoutForge()
	_, err = resolveCheckout(t, f0, nil, p(), yaml_types.Checkout{Repo: "o/secret"})
	assert.EqualError(t, err, "o/secret is not found, or is private: a private repository can not be checked out yet", "as one not found")
	assert.Equal(t, []string{"o/secret"}, f0.calls, "no branch of it is read")

	f := newCheckoutForge()
	f.fail["MariaDB/server@main"] = []error{errors.Join(forge_types.ErrRateLimited, errors.New("403"))}
	_, err = resolveCheckout(t, f, nil, p(), yaml_types.Checkout{Repo: "MariaDB/server"})
	assert.ErrorContains(t, err, "MariaDB/server: the forge limits the calls")
	assert.Equal(t, []string{"MariaDB/server", "MariaDB/server@main"}, f.calls, "no retry when limited")

	f = newCheckoutForge()
	f.fail["MariaDB/server@main"] = []error{&forge_types.RateLimitError{Reset: time.Date(2026, 12, 15, 10, 30, 0, 0, time.FixedZone("", 3600)), Err: errors.New("403")}}
	_, err = resolveCheckout(t, f, nil, p(), yaml_types.Checkout{Repo: "MariaDB/server"})
	assert.EqualError(t, err, "MariaDB/server: the forge limits the calls of the repository's user until 2026-12-15T09:30:00Z: run the pipeline again after it", "the reset in UTC")
	assert.Equal(t, []string{"MariaDB/server", "MariaDB/server@main"}, f.calls, "no retry when limited")

	f = newCheckoutForge()
	f.fail["MariaDB/server@main"] = []error{&forge_types.RateLimitError{Err: errors.New("429")}}
	_, err = resolveCheckout(t, f, nil, p(), yaml_types.Checkout{Repo: "MariaDB/server"})
	assert.EqualError(t, err, "MariaDB/server: the forge limits the calls of the repository's user: run the pipeline again later", "no reset told")

	f = newCheckoutForge()
	f.fail["MariaDB/server"] = []error{errors.New("502")}
	f.fail["MariaDB/server@main"] = []error{errors.New("502")}
	got, err := resolveCheckout(t, f, nil, p(), yaml_types.Checkout{Repo: "MariaDB/server"})
	require.NoError(t, err, "one retry")
	assert.Equal(t, "main srv-main", got["SERVER"])

	f = newCheckoutForge()
	f.fail["MariaDB/server@main"] = []error{errors.New("502"), errors.New("503")}
	failed := p()
	_, err = resolveCheckout(t, f, nil, failed, yaml_types.Checkout{Repo: "MariaDB/server"})
	assert.EqualError(t, err, "MariaDB/server: 503")
	assert.Empty(t, failed.Checkout, "nothing kept of a failure")
}

// TestCheckoutMoved: against the previous pipeline of the line, by
// repository and branch.
func TestCheckoutMoved(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	s.On("PipelineCheckoutBaseline", mock.Anything).Return(&model.Pipeline{Number: 41, Checkout: []*model.CheckoutRepo{
		{Repo: "MariaDB/server", Branch: "main", SHA: "srv-old", Rule: model.CheckoutRuleSameBranch},
		{Repo: "o/docs", Branch: "main", SHA: "docs-main", Rule: model.CheckoutRuleSameBranch},
	}}, nil).Once()
	p := &model.Pipeline{ID: 2, Number: 42, Event: model.EventPush, Branch: "main"}
	_, err := resolveCheckout(t, newCheckoutForge(), s, p,
		yaml_types.Checkout{Repo: "MariaDB/server"}, yaml_types.Checkout{Repo: "o/docs"}, yaml_types.Checkout{Repo: "o/tools"})
	require.NoError(t, err)
	byRepo := make(map[string]*model.CheckoutRepo)
	for _, c := range p.Checkout {
		byRepo[c.Repo] = c
	}
	assert.True(t, byRepo["MariaDB/server"].Moved)
	assert.Equal(t, "srv-old", byRepo["MariaDB/server"].PrevSHA)
	assert.EqualValues(t, 41, byRepo["MariaDB/server"].PrevNumber)
	assert.False(t, byRepo["o/docs"].Moved)
	assert.EqualValues(t, 41, byRepo["o/docs"].PrevNumber)
	assert.False(t, byRepo["o/tools"].Moved, "new, not moved")
	assert.Empty(t, byRepo["o/tools"].PrevSHA)
}

// TestCheckoutEvents: a tag or a cron has no branch of a pull request; a
// tag none at all, a cron its own.
func TestCheckoutEvents(t *testing.T) {
	got, err := resolveCheckout(t, newCheckoutForge(), nil, &model.Pipeline{ID: 1, Event: model.EventTag, Ref: "refs/tags/v1"},
		yaml_types.Checkout{Repo: "MariaDB/server", Fallback: "11.8"}, yaml_types.Checkout{Repo: "o/docs"})
	require.NoError(t, err)
	assert.Equal(t, "11.8 srv-118", got["SERVER"], "a tag: the fallback")
	assert.Equal(t, "main docs-main", got["DOCS"], "a tag: the default branch")

	got, err = resolveCheckout(t, newCheckoutForge(), nil, &model.Pipeline{ID: 1, Event: model.EventCron, Cron: "nightly", Branch: "dev"},
		yaml_types.Checkout{Repo: "o/docs"})
	require.NoError(t, err)
	assert.Equal(t, "dev docs-dev", got["DOCS"], "a cron: its branch")
}

func TestCheckoutCommitUpperCase(t *testing.T) {
	f := newCheckoutForge()
	got, err := resolveCheckout(t, f, nil, &model.Pipeline{ID: 1, Event: model.EventPush, Branch: "main"},
		yaml_types.Checkout{Repo: "MariaDB/server", Ref: "0123456789ABCDEF0123456789ABCDEF01234567"})
	require.NoError(t, err)
	assert.Equal(t, "0123456789abcdef0123456789abcdef01234567 0123456789abcdef0123456789abcdef01234567", got["SERVER"])
	assert.Equal(t, []string{"MariaDB/server"}, f.calls, "a commit, not a branch")
}

// TestCheckoutRestartsApart: two restarts of a pipeline that each add an
// ask do not write into the old pipeline's slice, nor each other's.
func TestCheckoutRestartsApart(t *testing.T) {
	f := newCheckoutForge()
	old := &model.Pipeline{ID: 1, Event: model.EventPush, Branch: "main"}
	_, err := resolveCheckout(t, f, nil, old, yaml_types.Checkout{Repo: "MariaDB/server"})
	require.NoError(t, err)
	// as read from the store, with room to append
	old.Checkout = append(make([]*model.CheckoutRepo, 0, 4), old.Checkout...)

	a, b := createNewOutOfOld(old), createNewOutOfOld(old)
	_, err = resolveCheckout(t, f, nil, a, yaml_types.Checkout{Repo: "o/docs"})
	require.NoError(t, err)
	_, err = resolveCheckout(t, f, nil, b, yaml_types.Checkout{Repo: "o/tools"})
	require.NoError(t, err)
	require.Len(t, old.Checkout, 1)
	require.Len(t, a.Checkout, 2)
	require.Len(t, b.Checkout, 2)
	assert.Equal(t, "o/docs", a.Checkout[1].Repo)
	assert.Equal(t, "o/tools", b.Checkout[1].Repo)
	assert.Nil(t, old.Checkout[:2][1], "the old pipeline's array is not written")
}

// TestCheckoutKeepsResolved: of a workflow whose one checkout fails, the
// others resolved are the pipeline's, and not asked again.
func TestCheckoutKeepsResolved(t *testing.T) {
	f := newCheckoutForge()
	p := &model.Pipeline{ID: 1, Event: model.EventPush, Branch: "main"}
	_, err := resolveCheckout(t, f, nil, p, yaml_types.Checkout{Repo: "MariaDB/server"}, yaml_types.Checkout{Repo: "o/docs", Ref: "nope"})
	require.Error(t, err)
	require.Len(t, p.Checkout, 1)
	assert.Equal(t, "MariaDB/server", p.Checkout[0].Repo)
}

// TestCheckoutMovedBranch: a repository the previous pipeline took from
// another branch is compared all the same.
func TestCheckoutMovedBranch(t *testing.T) {
	s := store_mocks.NewMockStore(t)
	s.On("PipelineCheckoutBaseline", mock.Anything).Return(&model.Pipeline{Number: 7, Checkout: []*model.CheckoutRepo{
		{Repo: "MariaDB/server", Fallback: "11.8", Branch: "feat", SHA: "srv-feat", Rule: model.CheckoutRuleSameBranch},
	}}, nil).Once()
	p := &model.Pipeline{ID: 2, Number: 8, Event: model.EventPull, PullRequest: "3", Branch: "main", SourceBranch: "gone"}
	_, err := resolveCheckout(t, newCheckoutForge(), s, p, yaml_types.Checkout{Repo: "MariaDB/server", Fallback: "11.8"})
	require.NoError(t, err)
	c := p.Checkout[0]
	assert.Equal(t, "main", c.Branch, "the branch went: the target")
	assert.True(t, c.Moved)
	assert.Equal(t, "srv-feat", c.PrevSHA)
}

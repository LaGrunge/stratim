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

package forge

import (
	"context"
	"net/http"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Capabilities are what a forge can do beyond what every Forge does. The
// server asks a forge what it can do, never which forge it is: a feature a
// forge cannot carry is left out for that forge, and the server says so.
//
// The zero value is a forge that can do nothing more, as one that is not a
// Describer. A field is added with the first feature that reads it.
type Capabilities struct {
	// StatusDescriptionMax is how many characters of a workflow's status
	// note (model.Workflow.StatusNote) the forge shows with its status; 0
	// when it shows none, and its statuses carry the usual description.
	StatusDescriptionMax int
}

// Describer is a forge that tells what it can do.
type Describer interface {
	Capabilities() Capabilities
}

// CapabilitiesOf returns what f can do: none beyond a Forge if f does not
// tell.
func CapabilitiesOf(f Forge) Capabilities {
	if d, ok := f.(Describer); ok {
		return d.Capabilities()
	}
	return Capabilities{}
}

// Linker is a forge that tells the links of what it keeps, for the server to
// hand out ready: a client never builds a link of a forge itself.
type Linker interface {
	// CommitURL is the page of a commit of the repo.
	CommitURL(repo *model.Repo, sha string) string
}

// Comparer is a forge that has a page of what changed between two commits.
type Comparer interface {
	// CompareURL is the page of the commits of the repo after from up to to, each a
	// branch or a commit: what to has since it left from.
	CompareURL(repo *model.Repo, from, to string) string
}

// PullLinker is a forge that has a page of a pull request, with all it changes.
type PullLinker interface {
	// PullURL is the page of the pull request of the repo with the number.
	PullURL(repo *model.Repo, number int64) string
}

// PullRequestLister is a forge that tells with a page of the open pull
// requests whether there are more, and all there is of each. Of a forge
// without it Forge.PullRequests is asked until a page tells none new, and
// what is empty may be not told.
type PullRequestLister interface {
	// PullRequestPage is the page of the open pull requests of the repo, and
	// whether another follows.
	PullRequestPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) (pulls []*types.PullRequest, more bool, err error)
}

// PullRequestClosedLister is a forge that lists the pull requests that ended.
// Of a forge without it only those the server saw open are known.
type PullRequestClosedLister interface {
	// PullRequestClosedPage is the page of the closed and merged pull requests
	// of the repo, the last updated first, and whether another follows. Each is
	// told whole, with its State, UpdatedAt, and ClosedAt or MergedAt: a page with
	// one without is not taken. The budget is of the calls of Forge.
	PullRequestClosedPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) (pulls []*types.PullRequest, more bool, budget types.CallBudget, err error)
}

// BranchDeletedHooker is a forge whose webhooks tell of deleted branches.
type BranchDeletedHooker interface {
	// BranchDeletedHook is the branch the webhook tells was deleted, and the repo it
	// was of; empty when it tells of none. It asks the forge nothing.
	BranchDeletedHook(r *http.Request) (of model.ForgeRemoteID, branch string, err error)
}

// PullRequestHooker is a forge whose webhooks tell what changed of a pull
// request, those that make no pipeline too. The pull requests of a forge
// without it are read again after each webhook of one, and more often.
type PullRequestHooker interface {
	// PullRequestHook is what the webhook tells of a pull request, nil when it
	// is of none. It asks the forge nothing.
	PullRequestHook(r *http.Request) (*types.PullRequestHook, error)
}

// PullRequestReader is a forge that tells of one pull request, open or not:
// how one it no longer lists open ended. The pull requests of a forge without
// it are forgotten once they are no longer open.
type PullRequestReader interface {
	// PullRequest is the pull request of the repo with the number:
	// types.ErrPullRequestNotFound (in the chain) when the forge answers
	// there is none. A token the forge limits is types.ErrRateLimited.
	PullRequest(ctx context.Context, u *model.User, r *model.Repo, number int64) (*types.PullRequest, error)
}

// PullHeader is a forge that tells the newest commit of one pull request, as a
// PullRequestReader does with all else.
type PullHeader interface {
	// PullHead is the sha of the newest commit of the pull request of the repo with
	// the number: types.ErrPullRequestNotFound (in the chain) when the forge answers
	// there is none, types.ErrPullHeadUntold when it has no answer to give. The commit
	// is that of the pipelines of the event: after a merge some forges run
	// pull_request_closed on the commit the merge made.
	PullHead(ctx context.Context, u *model.User, r *model.Repo, number int64, event model.WebhookEvent) (string, error)
}

// PullHead asks the forge for the sha of the newest commit of a pull request, as a
// PullHeader does: types.ErrPullHeadUntold of a forge that does not tell it.
func PullHead(ctx context.Context, f Forge, u *model.User, r *model.Repo, number int64, event model.WebhookEvent) (string, error) {
	switch f := f.(type) {
	case PullHeader:
		return f.PullHead(ctx, u, r, number, event)
	case PullRequestReader:
		pull, err := f.PullRequest(ctx, u, r, number)
		if err != nil {
			return "", err
		}
		return pull.HeadSHA, nil
	}
	return "", types.ErrPullHeadUntold
}

// PullSnapshotter is a forge that tells the reviews of pull requests, and
// whether they merge into their bases. Of the pull requests of a forge without
// it only CI is told.
//
// Its calls may have a limit of their own, that Forge's do not count for: the
// budget tells of that one, as does types.ErrRateLimited.
type PullSnapshotter interface {
	// PullSnapshots are the pull requests of the repo with the numbers. A
	// failure to tell of one is in the answer. The error is of the calls: the
	// token, its limit, the repo, no answer; what was told before it comes with
	// it, those in none of the answer's fields were not asked for.
	PullSnapshots(ctx context.Context, u *model.User, r *model.Repo, numbers []int64) (*types.PullSnapshots, types.CallBudget, error)
	// PullMerges tells of each open pull request of the repo whether it
	// merges, but for one the forge fails to tell that of. Asking has the forge
	// compute what is unknown. The error is of the calls, too.
	PullMerges(ctx context.Context, u *model.User, r *model.Repo) ([]types.PullMergeOf, types.CallBudget, error)
}

// HookUpdater is a forge whose webhooks have to ask for each event they are
// to tell of.
type HookUpdater interface {
	// HookEvents names all those events, of any repo: another text once the
	// server takes others.
	HookEvents() string
	// EnsureHookEvents has the webhook of the repo to link, the server's
	// webhook URL as Activate took it, tell of all events the server takes,
	// and changes nothing else of it: nothing at all if it does already.
	// types.ErrHookNotFound when the repo has no such webhook,
	// types.ErrHookForbidden when the user may not change it.
	EnsureHookEvents(ctx context.Context, u *model.User, r *model.Repo, link string) (added []string, err error)
}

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

// PullRequestLister is a forge that tells with a page of the open pull
// requests whether there are more, and all there is of each. Of a forge
// without it Forge.PullRequests is asked until a page tells none new, and
// what is empty may be not told.
type PullRequestLister interface {
	// PullRequestPage is the page of the open pull requests of the repo, and
	// whether another follows.
	PullRequestPage(ctx context.Context, u *model.User, r *model.Repo, p *model.ListOptions) (pulls []*types.PullRequest, more bool, err error)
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

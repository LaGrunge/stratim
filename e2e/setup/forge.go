// Copyright 2026 Woodpecker Authors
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

package setup

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Files are the config files the mock forge serves; a test changes them
// between pushes with Set.
type Files struct {
	mu    sync.Mutex
	files []*forge_types.FileMeta
}

// Set makes files the config the next pushes fetch; none is no config.
func (f *Files) Set(files []*forge_types.FileMeta) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = files
}

func (f *Files) get() []*forge_types.FileMeta {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files
}

// newMockForge builds a MockForge that serves the given files for any
// config-fetch call, records status reporting, and stubs all other methods safely.
func newMockForge(t *testing.T, files *Files, statuses *Statuses, pulls *OpenPulls, remotes *Remotes) *forge_mocks.MockForge {
	t.Helper()
	m := forge_mocks.NewMockForge(t)

	// Identity.
	m.On("Name").Return("mock").Maybe()
	m.On("URL").Return("https://forge.example.test").Maybe()

	// we just use multi workflows
	m.On(
		"File",
		mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything,
	).Return(nil, nil).Maybe()

	m.EXPECT().Dir(mock.Anything, mock.Anything, mock.Anything, mock.Anything, ".woodpecker").
		RunAndReturn(func(context.Context, *model.User, *model.Repo, *model.Pipeline, string) ([]*forge_types.FileMeta, error) {
			return files.get(), nil
		}).Maybe()

	// Status reporting back to forge, recorded.
	m.On(
		"Status",
		mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything,
	).Return(statuses.status).Maybe()

	// Netrc for clone steps.
	m.On(
		"Netrc",
		mock.Anything, mock.Anything,
	).Return(&model.Netrc{}, nil).Maybe()

	// The open pull requests of a repo, one page of them.
	m.EXPECT().PullRequests(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.User, r *model.Repo, p *model.ListOptions) ([]*model.PullRequest, error) {
			return pulls.page(r.ID, p.Page, p.PerPage), nil
		}).Maybe()

	// The head of a branch: of a repository the test set in remotes, else
	// deadbeef, for crons.
	m.EXPECT().BranchHead(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.User, r *model.Repo, branch string) (*model.Commit, error) {
			if sha, err, ok := remotes.head(r.FullName, branch); ok {
				return &model.Commit{SHA: sha}, err
			}
			return &model.Commit{SHA: "deadbeef"}, nil
		}).Maybe()

	// The repositories a workflow checks out, as the test set them.
	m.EXPECT().Repo(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.User, _ model.ForgeRemoteID, owner, name string) (*model.Repo, error) {
			return remotes.repo(owner, name)
		}).Maybe()

	return m
}

// OpenPulls are the open pull requests the mock forge lists, by repo.
type OpenPulls struct {
	mu    sync.Mutex
	pulls map[int64][]*model.PullRequest
}

// Set makes pulls the open pull requests of the repo.
func (o *OpenPulls) Set(repoID int64, pulls []*model.PullRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pulls == nil {
		o.pulls = make(map[int64][]*model.PullRequest)
	}
	o.pulls[repoID] = pulls
}

// page is a page of the open pull requests of a repo, as a forge gives it.
func (o *OpenPulls) page(repoID int64, page, perPage int) []*model.PullRequest {
	o.mu.Lock()
	defer o.mu.Unlock()
	all := o.pulls[repoID]
	if perPage <= 0 {
		perPage = len(all)
	}
	from := max(page-1, 0) * perPage
	if from >= len(all) {
		return nil
	}
	return all[from:min(from+perPage, len(all))]
}

// Remotes are other repositories of the mock forge, which workflows check
// out: their default branch and the heads of their branches. A test moves
// a branch with Set; Calls counts what the server asked.
type Remotes struct {
	mu       sync.Mutex
	defaults map[string]string
	heads    map[string]map[string]string
	calls    int
}

// Set makes the repository full name, of the default branch def, have the
// branches heads (branch → sha).
func (r *Remotes) Set(full, def string, heads map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.heads == nil {
		r.defaults, r.heads = make(map[string]string), make(map[string]map[string]string)
	}
	r.defaults[full], r.heads[full] = def, heads
}

// Calls are the calls the server made of the forge for the repositories.
func (r *Remotes) Calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func (r *Remotes) repo(owner, name string) (*model.Repo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	full := owner + "/" + name
	r.calls++
	if _, ok := r.heads[full]; !ok {
		return nil, forge_types.ErrRepoNotFound
	}
	return &model.Repo{
		Owner: owner, Name: name, FullName: full, Branch: r.defaults[full],
		Clone: "https://forge.example.test/" + full + ".git", Visibility: model.VisibilityPublic,
	}, nil
}

// head is the head of a branch of a repository the test set; not ok for
// another repository.
func (r *Remotes) head(full, branch string) (sha string, err error, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	heads, ok := r.heads[full]
	if !ok {
		return "", nil, false
	}
	r.calls++
	if sha, found := heads[branch]; found {
		return sha, nil, true
	}
	return "", forge_types.ErrBranchNotFound, true
}

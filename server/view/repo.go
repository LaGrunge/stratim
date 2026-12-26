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

package view

import (
	"cmp"
	"errors"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// A list of repos has DefaultRepoLimit of them unless asked for another
	// number, MaxRepoLimit at most.
	DefaultRepoLimit = 50
	MaxRepoLimit     = 200
)

// RepoView is a repo as API v2 tells of it.
type RepoView struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	// DefaultBranch is the branch the forge tells is the default one; ""
	// when it told none.
	DefaultBranch string `json:"default_branch"`
	// ForgeURL is the page of the repo on its forge, if known.
	ForgeURL string `json:"forge_url,omitempty"`
	// Private tells whether the repo is private on its forge.
	Private bool `json:"private"`
	// OrgID is the organization of the repo.
	OrgID int64 `json:"org_id"`
	// Active is false of a repo that is turned off: it runs no pipelines.
	Active bool `json:"active"`
	// TimeoutMinutes is how long a pipeline of the repo may take.
	TimeoutMinutes int64      `json:"timeout_minutes"`
	Rights         RepoRights `json:"rights"`
	// Forge is how the repo stands with its forge: told of an active repo that is
	// asked for by name, to who may push to it.
	Forge *RepoForge `json:"forge,omitempty"`
} //	@name	RepoView

// RepoForge is how a repo stands with its forge, as the server last found it: no
// request asks the forge.
type RepoForge struct {
	// State is ok; restored, when the server put the webhook right within the last
	// day; no_access, when the forge does not let the owner of the repo here look or
	// change it; not_found, when there is no such repo or no webhook that works;
	// unsettled, when the forge tells another name or owner that a person is to settle:
	// no pipelines are made of its webhooks until then; or unchecked, when it is not
	// known: the server does not check on every forge, or the forge does not answer.
	State model.ForgeState `json:"state" swaggertype:"string"`
	// Reason tells what was put right, or what is wrong and what to do; absent when nothing is.
	Reason string `json:"reason,omitempty"`
	// CheckedAt is when the server last looked, RestoredAt when it last put the
	// webhook right, LastEventAt when the last webhook came that is still kept: they
	// are for a week. RFC 3339 in UTC, absent for never.
	CheckedAt   string `json:"checked_at,omitempty"`
	RestoredAt  string `json:"restored_at,omitempty"`
	LastEventAt string `json:"last_event_at,omitempty"`
	// ActsAs is the login of the user whose access to the forge the server uses for the
	// repo; absent when they are gone.
	ActsAs string `json:"acts_as,omitempty"`
} //	@name	RepoForge

func newRepoForge(is model.ForgeCheck, lastEvent int64, actsAs string) *RepoForge {
	return &RepoForge{
		State: cmp.Or(is.State, model.ForgeUnchecked), Reason: is.Reason,
		CheckedAt: TimeAt(is.CheckedAt), RestoredAt: TimeAt(is.RestoredAt), LastEventAt: TimeAt(lastEvent),
		ActsAs: actsAs,
	}
}

// RepoList are the repos of a user, the one of the newest pipeline first.
type RepoList struct {
	Items []RepoView `json:"items"`
} //	@name	RepoList

// ETag tells whether the list changed.
func (l *RepoList) ETag() string { return ETagOf(l) }

func newRepoView(a *Access, repo *model.Repo, is model.SettingsInForce) RepoView {
	return RepoView{
		ID: repo.ID, FullName: repo.FullName, Owner: repo.Owner, Name: repo.Name,
		DefaultBranch: repo.Branch, ForgeURL: repo.ForgeURL, Private: repo.IsSCMPrivate,
		OrgID: repo.OrgID, Active: repo.IsActive, TimeoutMinutes: model.TimeoutMinutes.In(is), Rights: a.Rights(repo),
	}
}

// Repos are the active repos of the user, those they have a permission on
// as their forge told it, that they may read; with a bot token, only those
// it is restricted to. The repo of the newest pipeline comes first, the
// repos without one last, by name; limit of them at most, DefaultRepoLimit
// when 0. Its reads are five, one more for each latestChunk repos past the
// first ones: the repos, their newest pipelines, the permissions and the two of the
// settings. Of repos asked for by name the last webhooks are read too, and
// whose access the server uses for each that tells how it stands with its forge.
func (s *Service) Repos(a *Access, refs []string, limit int) (*RepoList, error) {
	switch {
	case limit == 0:
		limit = DefaultRepoLimit
	case limit < 0 || limit > MaxRepoLimit:
		return nil, InvalidError("limit: want 1 to %d", MaxRepoLimit)
	}
	var repos []*model.Repo
	var err error
	if len(refs) > 0 {
		repos, err = scopeRepos(a, refs)
	} else {
		repos, err = readableRepos(a, limit)
	}
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(repos))
	for i, repo := range repos {
		ids[i] = repo.ID
	}
	settings, err := a.Store().RepoSettings(ids...)
	if err != nil {
		return nil, err
	}
	list := &RepoList{Items: make([]RepoView, 0, len(repos))}
	for _, repo := range repos {
		list.Items = append(list.Items, newRepoView(a, repo, settings[repo.ID]))
	}
	if len(refs) == 0 {
		return list, nil
	}
	events, err := a.Store().WebhookLastReceived(ids...)
	if err != nil {
		return nil, err
	}
	for i, repo := range repos {
		if v := &list.Items[i]; v.Active && v.Rights.Push {
			user, err := a.Store().GetUser(repo.UserID)
			if errors.Is(err, types.ErrRecordNotExist) {
				user, err = new(model.User), nil
			}
			if err != nil {
				return nil, err
			}
			v.Forge = newRepoForge(repo.ForgeCheck, events[repo.ID], user.Login)
		}
	}
	return list, nil
}

// primeSlack times the limit of repos have their permissions read at once:
// some may not be readable, the rest are read one by one.
const primeSlack = 2

// readableRepos are the repos Repos lists, limit of them at most.
func readableRepos(a *Access, limit int) ([]*model.Repo, error) {
	if err := a.Refresh(); err != nil {
		return nil, err
	}
	p := a.Principal()
	stored, err := a.Store().RepoList(p.User, false, true, nil)
	if err != nil {
		return nil, err
	}
	repos := make([]*model.Repo, 0, len(stored))
	ids := make([]int64, 0, len(stored))
	for _, repo := range stored {
		if p.Bot == nil || p.Bot.AllowsRepo(repo.ID) {
			repos = append(repos, repo)
			ids = append(ids, repo.ID)
		}
	}
	if len(repos) == 0 {
		return nil, nil
	}
	// the order needs the newest pipeline of every repo, so all are read
	newest, err := newestPipelines(ids, a.Store().GetRepoLatestPipelines)
	if err != nil {
		return nil, err
	}
	// pipeline ids grow across repos: the larger, the newer
	slices.SortStableFunc(repos, func(x, y *model.Repo) int {
		if c := cmp.Compare(newest[y.ID], newest[x.ID]); c != 0 {
			return c
		}
		return cmp.Compare(x.FullName, y.FullName)
	})
	// the permissions of the repos that may be listed, in one read
	a.primePerms(repos[:min(len(repos), limit*primeSlack)])
	readable := make([]*model.Repo, 0, min(limit, len(repos)))
	for _, repo := range repos {
		if len(readable) == limit {
			break
		}
		if a.canRead(repo) {
			readable = append(readable, repo)
		}
	}
	return readable, nil
}

// scopeRepos are the repos of refs the user may read, each once; with no
// refs, their readable repos, MaxRepos of them at most.
func scopeRepos(a *Access, refs []string) ([]*model.Repo, error) {
	return scopeReposOf(a, refs, MaxRepos)
}

// scopeReposOf is scopeRepos with a limit of its own.
func scopeReposOf(a *Access, refs []string, limit int) ([]*model.Repo, error) {
	var unique []string
	for _, ref := range refs {
		if ref != "" && !slices.Contains(unique, ref) {
			unique = append(unique, ref)
		}
	}
	if len(unique) == 0 {
		return readableRepos(a, limit)
	}
	if len(unique) > limit {
		return nil, InvalidError("repo: want %d repos at most", limit)
	}
	find, err := a.finder(unique)
	if err != nil {
		return nil, err
	}
	byID, order, err := resolveRepos(unique, find)
	if err != nil {
		return nil, err
	}
	repos := make([]*model.Repo, 0, len(order))
	for _, id := range order {
		repos = append(repos, byID[id])
	}
	return repos, nil
}

// latestChunk is how many repos one read of their latest pipelines asks for
// at most, so that its query stays small.
const latestChunk = 100

// newestPipelines are the ids of the newest pipeline of each repo that has
// one, by repo id: read latestChunk repos at a time.
func newestPipelines(repoIDs []int64, read func(repoIDs []int64) ([]*model.Pipeline, error)) (map[int64]int64, error) {
	newest := make(map[int64]int64, len(repoIDs))
	for chunk := range slices.Chunk(repoIDs, latestChunk) {
		latest, err := read(chunk)
		if err != nil {
			return nil, err
		}
		for _, pipeline := range latest {
			newest[pipeline.RepoID] = max(newest[pipeline.RepoID], pipeline.ID)
		}
	}
	return newest, nil
}

// UnfinishedPipeline is one that is not over.
type UnfinishedPipeline struct {
	ID     int64 `json:"id"`
	Number int64 `json:"number"`
	// Repo is the name of its repo, without the owner; absent where all are of one repo.
	Repo string `json:"repo,omitempty"`
	// Canceled: only the agents that run it are still to stop.
	Canceled bool `json:"canceled"`
} //	@name	UnfinishedPipeline

// Unfinished tells of the pipelines the store has as unfinished; repos are the names of
// their repos by the ID, nil when all are of one.
func Unfinished(left []*model.Pipeline, repos map[int64]string) []UnfinishedPipeline {
	list := make([]UnfinishedPipeline, 0, len(left))
	for _, pl := range left {
		list = append(list, UnfinishedPipeline{
			ID: pl.ID, Number: pl.Number, Repo: repos[pl.RepoID], Canceled: pl.Status == model.StatusKilled || pl.Status == model.StatusCanceled,
		})
	}
	return list
}

// RepoContents are how many things there are of a repo that go with it when it is
// deleted.
type RepoContents struct {
	Pipelines int64 `json:"pipelines"`
	// Secrets and Registries are those set in the repo itself, Crons those made by
	// hand: the ones of its config stay in its files.
	Secrets    int64 `json:"secrets"`
	Registries int64 `json:"registries"`
	Crons      int64 `json:"crons"`
	// Unfinished are its pipelines that are not over, the newest first: it is neither
	// turned off nor deleted before they are.
	Unfinished []UnfinishedPipeline `json:"unfinished"`
} //	@name	RepoContents

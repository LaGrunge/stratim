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
	"maps"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline/line"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// maxApprovals are the pipelines an ApprovalList tells of at most.
const maxApprovals = 100

// ApprovalList are the pipelines the user is to approve or decline, that waiting
// longest first.
type ApprovalList struct {
	Items []PipelineView `json:"items"`
	// Total is how many there are; Items are 100 of them at most.
	Total int `json:"total"`
	// Asking are the full names of the repos with pipelines that wait of which the
	// server does not know now whether the user may push to them: the forge is asked.
	Asking  []string `json:"asking"`
	EventID int64    `json:"event_id"`
} //	@name	ApprovalList

// ETag tells whether the list changed, not with its event.
func (l *ApprovalList) ETag() string {
	c := *l
	c.EventID = 0
	return ETagOf(c)
}

// Approvals are the pipelines that wait for an approval in the repos the user may
// push to, of refs, or of all theirs. Those that cannot be approved any more are left
// out: a newer pipeline took their place, or a newer commit.
func (s *Service) Approvals(a *Access, repoRefs []string) (*ApprovalList, error) {
	list := &ApprovalList{Items: []PipelineView{}, Asking: []string{}, EventID: s.head()}
	repos, err := reposHeld(a, repoRefs)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*model.Repo, len(repos))
	ids := make([]int64, 0, len(repos))
	for _, repo := range repos {
		if a.CanPush(repo) || slices.Contains(a.Due(), repo.ID) {
			ids = append(ids, repo.ID)
			byID[repo.ID] = repo
		}
	}
	waiting, err := heldOf(a.Store(), byID, ids)
	if err != nil {
		return nil, err
	}
	held := make([]*model.Pipeline, 0, len(waiting))
	for _, p := range waiting {
		repo := byID[p.RepoID]
		if a.CanPush(repo) {
			held = append(held, p)
		} else if !slices.Contains(list.Asking, repo.FullName) {
			list.Asking = append(list.Asking, repo.FullName)
		}
	}
	slices.SortFunc(held, func(x, y *model.Pipeline) int {
		return cmp.Or(cmp.Compare(x.Created, y.Created), cmp.Compare(x.ID, y.ID))
	})
	slices.Sort(list.Asking)
	list.Total = len(held)
	held = held[:min(len(held), maxApprovals)]
	names := make([]named, len(held))
	for i, p := range held {
		names[i] = namedBy(p)
	}
	tickets := ticketsOf(a.Store(), names...)
	links := make(map[int64]repoLinks, len(byID))
	now := time.Now()
	for i, p := range held {
		repo := byID[p.RepoID]
		if _, ok := links[repo.ID]; !ok {
			links[repo.ID] = s.links(repo)
		}
		v := newPipelineView(repo, p, pipelineInputs{links: links[repo.ID], now: now, causes: noCauses})
		v.Tickets = tickets[i]
		list.Items = append(list.Items, v)
	}
	return list, nil
}

// reposHeld are the repos that may have pipelines that wait for an approval: those of
// refs, else, of all that have one, those with a permission of the user.
func reposHeld(a *Access, refs []string) ([]*model.Repo, error) {
	if slices.ContainsFunc(refs, func(ref string) bool { return ref != "" }) {
		repos, err := scopeRepos(a, refs)
		a.primePerms(repos)
		return repos, err
	}
	if err := a.Refresh(); err != nil {
		return nil, err
	}
	ids, err := a.Store().ReposHeld()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	repos, err := a.Store().RepoFindMany(ids, nil)
	if err != nil {
		return nil, err
	}
	a.primePerms(repos)
	return slices.DeleteFunc(repos, func(repo *model.Repo) bool {
		stored, err := a.storedPerm(repo)
		return err != nil || stored == nil || !repo.IsActive || !a.canRead(repo)
	}), nil
}

// heldOf are the pipelines of the repos that wait for an approval and may get one.
func heldOf(st store.Store, repos map[int64]*model.Repo, ids []int64) ([]*model.Pipeline, error) {
	active, err := st.PipelinesActive(ids...)
	if err != nil {
		return nil, err
	}
	of := make(map[int64][]*model.Pipeline, len(repos))
	for _, p := range active {
		of[p.RepoID] = append(of[p.RepoID], p)
	}
	settings, err := st.RepoSettings(slices.Collect(maps.Keys(of))...)
	if err != nil {
		return nil, err
	}
	var held []*model.Pipeline
	for id, active := range of {
		outdated := line.Outdated(repos[id], settings[id], active)
		for _, p := range active {
			if p.Status == model.StatusBlocked && !outdated[p.ID] {
				held = append(held, p)
			}
		}
	}

	// the head of the pull request of each, and of a restart when its commit was new
	pullOf := func(p *model.Pipeline) (model.InRepo, bool) {
		return model.InRepo{RepoID: p.RepoID, Number: p.AnyPullNumber()}, model.PullRequestOf(model.EventPull, p.Ref) != ""
	}
	pulls, firsts := make(map[int64][]int64), make(map[int64][]int64)
	for _, p := range held {
		if pull, ok := pullOf(p); ok {
			pulls[p.RepoID] = append(pulls[p.RepoID], pull.Number)
			if p.FirstNumber != 0 {
				firsts[p.RepoID] = append(firsts[p.RepoID], p.FirstNumber)
			}
		}
	}
	heads, err := st.PullHeads(pulls)
	if err != nil {
		return nil, err
	}
	made, err := st.PipelinesCreated(firsts)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(held, func(p *model.Pipeline) bool {
		pull, ok := pullOf(p)
		head := heads[pull]
		if !ok || head == nil {
			return false
		}
		at, ok := made[model.InRepo{RepoID: p.RepoID, Number: p.FirstNumber}]
		if !ok {
			at = p.Created
		}
		return newerHead(head, p, at) != ""
	}), nil
}

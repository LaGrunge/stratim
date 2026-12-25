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
	"context"
	"maps"
	"regexp"
	"slices"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// AgentList are the agents of the server, or of an organization. No token is told.
type AgentList struct {
	// Items are in the order they were added.
	Items []AgentRow `json:"items"`
} //	@name	AgentList

// AgentRow is an agent, whether it is there and what it runs.
type AgentRow struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Org is the organization, or the user, whose repos alone it runs the pipelines of;
	// left out for one of the server.
	Org *AgentOrg `json:"org,omitempty"`
	// State tells whether it is there: here; silent, when it was and is not any more;
	// outdated, when the server refuses it, as it is of another release; new, when it was
	// added lately and did not connect yet; never, when it did not for long.
	State string `enums:"here,silent,outdated,new,never" json:"state"`
	// TurnedOff: it is given no work, whether it is there or not.
	TurnedOff bool `json:"turned_off"`
	// LastContactAt is when it was there last; left out if it never was.
	LastContactAt string `json:"last_contact_at,omitempty"`
	CreatedAt     string `json:"created_at"`
	// Pool is the pool of the autoscaler that made it, by its name, and that removes it.
	Pool string `json:"pool,omitempty"`
	// SharedToken: it added itself, with the token that such agents share with the server.
	SharedToken bool `json:"shared_token,omitempty"`
	// Platform, Backend, Version, Capacity, which is how many workflows it runs at once,
	// and Labels are what it told as it connected.
	Platform string            `json:"platform,omitempty"`
	Backend  string            `json:"backend,omitempty"`
	Version  string            `json:"version,omitempty"`
	Capacity int32             `json:"capacity"`
	Labels   map[string]string `json:"labels"`
	// Filters are labels the server sets for it, over its own.
	Filters map[string]string `json:"filters"`
	// Running is how many workflows it runs, Runs are those in repos the user may read.
	Running int        `json:"running"`
	Runs    []AgentRun `json:"runs"`
} //	@name	AgentRow

// AgentOrg is whose an agent is.
type AgentOrg struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// OtherForge: it is of another forge than the user, who finds it by its name and ForgeID.
	OtherForge bool  `json:"other_forge,omitempty"`
	ForgeID    int64 `json:"forge_id,omitempty"`
} //	@name	AgentOrg

// AgentRun is a workflow that an agent runs.
type AgentRun struct {
	// ID is of the workflow: those of a matrix have one name.
	ID         string `json:"id"`
	Repo       string `json:"repo"`
	PipelineID int64  `json:"pipeline_id"`
	Pipeline   int64  `json:"pipeline"`
	Workflow   string `json:"workflow"`
} //	@name	AgentRun

const (
	agentHere     = "here"
	agentSilent   = "silent"
	agentOutdated = "outdated"
	agentNew      = "new"
	agentNever    = "never"
)

// poolName is how the autoscaler calls the agents it makes, and knows them by.
var poolName = regexp.MustCompile(`^pool-(.+)-agent-[^-]+$`)

func agentState(a *model.Agent, now time.Time) string {
	switch {
	case a.LastContact == 0 && now.Sub(time.Unix(a.Created, 0)) <= agentStartsWithin:
		return agentNew
	case a.LastContact == 0:
		return agentNever
	case a.Outdated:
		return agentOutdated
	case now.Sub(time.Unix(a.LastContact, 0)) > agentSilentAfter:
		return agentSilent
	}
	return agentHere
}

// Agents tells of all agents, to an admin of the server.
func (s *Service) Agents(ctx context.Context, a *Access) (*AgentList, error) {
	agents, err := a.Store().AgentList(&model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	orgs := make(map[int64]*AgentOrg)
	for _, agent := range agents {
		if agent.OrgID != model.IDNotSet {
			// one that was deleted has no name, and its agent is told still: somebody has to delete it
			orgs[agent.OrgID] = &AgentOrg{ID: agent.OrgID}
		}
	}
	named, err := a.Store().OrgNames(slices.Sorted(maps.Keys(orgs))...)
	if err != nil {
		return nil, err
	}
	for id, org := range named {
		orgs[id].Name, orgs[id].OtherForge, orgs[id].ForgeID = org.Name, org.ForgeID != a.user.ForgeID, org.ForgeID
	}
	return s.agentList(ctx, a, agents, orgs)
}

// OrgAgentList tells of the agents of an organization, to an admin of it.
func (s *Service) OrgAgentList(ctx context.Context, a *Access, org *model.Org) (*AgentList, error) {
	agents, err := a.Store().AgentListForOrg(org.ID, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	return s.agentList(ctx, a, agents, map[int64]*AgentOrg{org.ID: {ID: org.ID, Name: org.Name}})
}

func (s *Service) agentList(ctx context.Context, a *Access, agents []*model.Agent, orgs map[int64]*AgentOrg) (*AgentList, error) {
	tasks := make(map[int64][]*model.Task, len(agents))
	if s.Running != nil {
		for _, task := range s.Running.Info(ctx).Running {
			tasks[task.AgentID] = append(tasks[task.AgentID], task)
		}
	}
	runs, err := agentRuns(a, agents, tasks)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	list := &AgentList{Items: make([]AgentRow, 0, len(agents))}
	for _, agent := range agents {
		v := AgentRow{
			ID: agent.ID, Name: agent.Name, Org: orgs[agent.OrgID],
			State: agentState(agent, now), TurnedOff: agent.NoSchedule, CreatedAt: TimeAt(agent.Created),
			SharedToken: agent.IsSystemAgent(),
			Platform:    agent.Platform, Backend: agent.Backend, Version: agent.Version, Capacity: max(agent.Capacity, 0),
			Labels: labelsOrNone(agent.CustomLabels), Filters: labelsOrNone(agent.Filters),
			Running: len(tasks[agent.ID]), Runs: runs[agent.ID],
		}
		if agent.LastContact != 0 {
			v.LastContactAt = TimeAt(agent.LastContact)
		}
		if pool := poolName.FindStringSubmatch(agent.Name); pool != nil {
			v.Pool = pool[1]
		}
		if v.Runs == nil {
			v.Runs = []AgentRun{}
		}
		list.Items = append(list.Items, v)
	}
	return list, nil
}

// agentRuns are the workflows the agents run, by agent, in the repos the user may read.
func agentRuns(a *Access, agents []*model.Agent, tasks map[int64][]*model.Task) (map[int64][]AgentRun, error) {
	repoIDs, pipelines := make(map[int64]bool), make(map[int64]bool)
	for _, agent := range agents {
		for _, task := range tasks[agent.ID] {
			repoIDs[task.RepoID], pipelines[task.PipelineID] = true, true
		}
	}
	runs := make(map[int64][]AgentRun)
	if len(repoIDs) == 0 {
		return runs, nil
	}
	repos, err := a.Store().RepoFindMany(slices.Sorted(maps.Keys(repoIDs)), nil)
	if err != nil {
		return nil, err
	}
	a.primePerms(repos)
	names := make(map[int64]string, len(repos))
	for _, repo := range repos {
		if a.canRead(repo) {
			names[repo.ID] = repo.FullName
		}
	}
	numbers, err := a.Store().PipelineNumbers(slices.Sorted(maps.Keys(pipelines))...)
	if err != nil {
		return nil, err
	}
	for _, agent := range agents {
		for _, task := range tasks[agent.ID] {
			name, number := names[task.RepoID], numbers[task.PipelineID]
			if name != "" && number != 0 {
				runs[agent.ID] = append(runs[agent.ID], AgentRun{ID: task.ID, Repo: name, PipelineID: task.PipelineID, Pipeline: number, Workflow: task.Name})
			}
		}
		slices.SortFunc(runs[agent.ID], func(x, y AgentRun) int {
			return cmp.Or(cmp.Compare(x.PipelineID, y.PipelineID), cmp.Compare(x.Workflow, y.Workflow), cmp.Compare(x.ID, y.ID))
		})
	}
	return runs, nil
}

func labelsOrNone(labels map[string]string) map[string]string {
	if labels == nil {
		return make(map[string]string)
	}
	return labels
}

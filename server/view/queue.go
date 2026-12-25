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
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
)

// MaxQueueRows is how many rows of each kind the queue is told with at most.
const MaxQueueRows = 500

// QueueView is what the queue of the server holds.
type QueueView struct {
	// Now is the time of the server, which the times of the rows are of.
	Now string `json:"now"`
	// Paused: an admin paused it, and nothing is handed out until it goes on.
	Paused bool `json:"paused"`
	// Running, Waiting and After are how many workflows run, wait for an agent or for
	// their limit, and wait for others of their pipeline to end. Those the rows leave out
	// are counted too.
	Running int `json:"running"`
	Waiting int `json:"waiting"`
	After   int `json:"after"`
	// Agents is how many agents are at work, Places how many workflows they take at once,
	// and PlacesFree how many more they would take now, by their platform.
	Agents     int           `json:"agents"`
	Places     int           `json:"places"`
	PlacesFree []QueuePlaces `json:"places_free"`
	// Waits are those that wait for an agent or for their limit, in the order they are
	// handed out; AfterOthers those that wait for others. 500 rows each at most.
	Waits       []QueueWait `json:"waits"`
	AfterOthers []QueueWait `json:"after_others"`
	// Runs are the pipelines of those that run, the oldest first, 500 at most.
	Runs []QueueRun `json:"runs"`
} //	@name	QueueView

// QueuePlaces are the free places of the agents of a platform.
type QueuePlaces struct {
	Platform string `json:"platform"`
	Free     int    `json:"free"`
} //	@name	QueuePlaces

// QueueOf is the pipeline of a row. Its number is 0 if it was deleted.
type QueueOf struct {
	Repo       string `json:"repo"`
	PipelineID int64  `json:"pipeline_id"`
	Pipeline   int64  `json:"pipeline"`
} //	@name	QueueOf

// QueueWorkflow is a workflow of a row; its pid tells those of a matrix apart.
type QueueWorkflow struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
} //	@name	QueueWorkflow

// QueueWait are the workflows of a pipeline that wait for the same.
type QueueWait struct {
	QueueOf
	Workflows []QueueWorkflow `json:"workflows"`
	// Labels are those they ask an agent for, as name=value.
	Labels []string `json:"labels,omitempty"`
	// First: an admin put the pipeline first, and none after it.
	First bool `json:"first,omitempty"`
	// Waiting is why they do not start, with what holds for the first of them; left out if
	// an agent takes them at once. While the queue is paused it is queue_paused, but for
	// those no agent takes when it goes on.
	Waiting *Waiting `json:"waiting,omitempty"`
} //	@name	QueueWait

// QueueRun are the workflows of a pipeline that run.
type QueueRun struct {
	QueueOf
	Workflows []QueueRunning `json:"workflows"`
} //	@name	QueueRun

// QueueRunning is a workflow that runs.
type QueueRunning struct {
	QueueWorkflow
	// Labels are those it asked an agent for, as name=value.
	Labels  []string `json:"labels,omitempty"`
	AgentID int64    `json:"agent_id"`
	// Agent is the name of its agent; left out if that was deleted.
	Agent string `json:"agent,omitempty"`
} //	@name	QueueRunning

// Queue tells what the queue holds, to an admin of the server. It reads the agents, and
// the repos and the numbers of the pipelines in it, whatever their number.
func (s *Service) Queue(a *Access) (*QueueView, error) {
	v := &QueueView{PlacesFree: []QueuePlaces{}, Waits: []QueueWait{}, AfterOthers: []QueueWait{}, Runs: []QueueRun{}}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	v.Now = TimeAt(now.Unix())
	if s.Line == nil {
		return v, nil
	}
	line := s.Line.Line()
	agents, err := a.Store().AgentList(&model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	in, err := placesIn(a, line)
	if err != nil {
		return nil, err
	}
	v.Paused, v.Running, v.Waiting, v.After = line.Paused, len(line.Runs), len(line.Tasks), len(line.After)
	v.agentsAtWork(agents, line.Running, now)

	why := s.whyInLine(line, agents, in.repos, now)
	top := topOf(line)
	waits := waitRows{at: make(map[string]int), top: top}
	for i, t := range line.Tasks {
		told := why(i)
		if told != nil {
			told.at(t)
		}
		v.Waits = waits.add(v.Waits, in.of(t.Task), t.Task, told)
	}
	names := make(map[string]string, len(line.Tasks)+len(line.After)+len(line.Runs))
	for _, t := range line.Tasks {
		names[t.Task.ID] = t.Task.Name
	}
	for _, t := range slices.Concat(line.After, line.Runs) {
		names[t.ID] = t.Name
	}
	after := waitRows{at: make(map[string]int), top: top}
	for _, t := range line.After {
		var others []string
		for _, id := range t.Dependencies {
			if name := names[id]; name != "" && !slices.Contains(others, name) {
				others = append(others, name)
			}
		}
		v.AfterOthers = after.add(v.AfterOthers, in.of(t), t, waitsForOthers(others))
	}
	called := make(map[int64]string, len(agents))
	for _, agent := range agents {
		called[agent.ID] = agent.Name
	}
	slices.SortFunc(line.Runs, func(x, y *model.Task) int {
		return cmp.Or(cmp.Compare(x.PipelineID, y.PipelineID), cmp.Compare(x.PID, y.PID), cmp.Compare(x.ID, y.ID))
	})
	for _, t := range line.Runs {
		last := len(v.Runs) - 1
		if last < 0 || v.Runs[last].PipelineID != t.PipelineID {
			if len(v.Runs) == MaxQueueRows {
				break
			}
			v.Runs = append(v.Runs, QueueRun{QueueOf: in.of(t)})
			last++
		}
		v.Runs[last].Workflows = append(v.Runs[last].Workflows, QueueRunning{
			QueueWorkflow: QueueWorkflow{t.PID, t.Name}, Labels: labelsAsked(t), AgentID: t.AgentID, Agent: called[t.AgentID],
		})
	}
	return v, nil
}

// topOf is the boost of the pipeline put first last, 0 if none that waits was.
func topOf(line *queue.Line) (top int64) {
	for _, t := range line.Tasks {
		top = max(top, t.Task.Boost)
	}
	for _, t := range line.After {
		top = max(top, t.Boost)
	}
	return top
}

func (v *QueueView) agentsAtWork(agents []*model.Agent, running map[int64]int, now time.Time) {
	free := make(map[string]int)
	for _, a := range agents {
		if !isAtWork(a, now) {
			continue
		}
		v.Agents++
		places := max(int(a.Capacity), 0)
		v.Places += places
		if left := places - running[a.ID]; left > 0 {
			free[a.Platform] += left
		}
	}
	for _, platform := range slices.Sorted(maps.Keys(free)) {
		v.PlacesFree = append(v.PlacesFree, QueuePlaces{Platform: platform, Free: free[platform]})
	}
}

// noAgentTakes: they wait for more than their turn.
var noAgentTakes = []string{WaitingNoMatchingAgent, WaitingOrgAgentsOnly, WaitingAgentsOffline, WaitingNoCapableAgent}

// whyInLine tells why the i-th task that waits does, as the page of its pipeline does; of
// a paused queue also which of them no agent takes when it goes on.
func (s *Service) whyInLine(line *queue.Line, agents []*model.Agent, repos map[int64]*model.Repo, now time.Time) func(i int) *Waiting {
	byRepo := make(map[int64]*whyWaits)
	var asks []string
	// the one that was there last first, as AgentsOf gives them
	agents = slices.Clone(agents)
	slices.SortStableFunc(agents, func(x, y *model.Agent) int { return cmp.Compare(y.LastContact, x.LastContact) })
	polling := agentsPolling(agents)
	waits := line.Waits
	waits.Paused = false
	return func(i int) *Waiting {
		t := line.Tasks[i]
		y := byRepo[t.Task.RepoID]
		if y == nil {
			repo := repos[t.Task.RepoID]
			if repo == nil {
				repo = &model.Repo{ID: t.Task.RepoID}
			}
			if asks == nil {
				asks = allAsks(line.Tasks)
			}
			y = &whyWaits{Waits: &waits, repo: repo, now: now, orgAgents: s.OrgAgents, groups: make(map[string]*waitGroup), asks: asks}
			y.see.org, y.see.server = true, true
			y.agents = filter(polling, func(a *seenAgent) bool { return a.OrgID == model.IDNotSet || a.OrgID == repo.OrgID })
			byRepo[t.Task.RepoID] = y
		}
		told := y.of(i, t)
		if line.Paused && (told == nil || !slices.Contains(noAgentTakes, told.Reason)) {
			return y.paused()
		}
		return told
	}
}

// tasksIn are the repos and the numbers of the pipelines of the tasks, by id.
type tasksIn struct {
	repos   map[int64]*model.Repo
	numbers map[int64]int64
}

func placesIn(a *Access, line *queue.Line) (tasksIn, error) {
	in := tasksIn{repos: make(map[int64]*model.Repo)}
	repoIDs, pipelines := make(map[int64]bool), make(map[int64]bool)
	note := func(t *model.Task) { repoIDs[t.RepoID], pipelines[t.PipelineID] = true, true }
	for _, t := range line.Tasks {
		note(t.Task)
	}
	for _, t := range slices.Concat(line.After, line.Runs) {
		note(t)
	}
	if len(repoIDs) == 0 {
		return in, nil
	}
	repos, err := a.Store().RepoFindMany(slices.Sorted(maps.Keys(repoIDs)), nil)
	if err != nil {
		return in, err
	}
	for _, repo := range repos {
		in.repos[repo.ID] = repo
	}
	in.numbers, err = a.Store().PipelineNumbers(slices.Sorted(maps.Keys(pipelines))...)
	return in, err
}

func (in tasksIn) of(t *model.Task) QueueOf {
	of := QueueOf{Repo: t.Labels[pipeline.LabelFilterRepo], PipelineID: t.PipelineID, Pipeline: in.numbers[t.PipelineID]}
	if repo := in.repos[t.RepoID]; repo != nil {
		of.Repo = repo.FullName
	}
	return of
}

// waitRows are the places of the rows in their list, by the pipeline and what they wait
// for; top is the boost of the pipeline that is first.
type waitRows struct {
	at  map[string]int
	top int64
}

// labelsAsked are the labels the task asks an agent for, as name=value.
func labelsAsked(t *model.Task) (labels []string) {
	for _, name := range labelsOf(t) {
		labels = append(labels, name+"="+t.Labels[name])
	}
	return labels
}

// add puts the task into the row of its pipeline that waits for the same, or into a new
// one while there is room.
func (r waitRows) add(rows []QueueWait, of QueueOf, t *model.Task, why *Waiting) []QueueWait {
	labels := labelsAsked(t)
	key := []string{strconv.FormatInt(of.PipelineID, 10), strings.Join(labels, "\n")}
	if why != nil {
		key = append(key, why.Reason, why.Title)
	}
	at := strings.Join(key, "\n\n")
	i, ok := r.at[at]
	if !ok {
		if len(rows) == MaxQueueRows {
			return rows
		}
		i = len(rows)
		r.at[at] = i
		rows = append(rows, QueueWait{QueueOf: of, Labels: labels, First: t.Boost != 0 && t.Boost == r.top, Waiting: why})
	}
	rows[i].Workflows = append(rows[i].Workflows, QueueWorkflow{t.PID, t.Name})
	return rows
}

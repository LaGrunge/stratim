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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
)

type queueRows struct {
	agentRows
	repos []*model.Repo
	read  int
}

func (r *queueRows) AgentList(*model.ListOptionsWithAll) ([]*model.Agent, error) {
	r.read++
	return r.agents, r.err
}

func (r *queueRows) RepoFindMany([]int64, []string) ([]*model.Repo, error) {
	r.read++
	return r.repos, nil
}

func (r *queueRows) PipelineNumbers(ids ...int64) (map[int64]int64, error) {
	r.read++
	numbers := make(map[int64]int64)
	for _, id := range ids {
		if id < 100 {
			numbers[id] = id + 1000
		}
	}
	return numbers, nil
}

type toldLine struct{ told *queue.Line }

func (l toldLine) Line() *queue.Line { return l.told }

func queued(id, of, repo int64, name string, asks map[string]string, change ...func(*model.Task)) queue.WaitingTask {
	t := waitingTask(id, of, asks, change...)
	t.Task.RepoID, t.Task.Name = repo, name
	return t
}

func TestQueue(t *testing.T) {
	arm, amd := "linux/arm64", "linux/amd64"
	onArm := func(a *model.Agent) { a.Platform = arm }
	rows := &queueRows{
		agents: []*model.Agent{
			agentAt(1, model.IDNotSet, 0, onArm), agentAt(2, model.IDNotSet, 0), agentAt(3, model.IDNotSet, time.Hour),
			// of another organization: of no use to the others
			agentAt(4, 9, 0, func(a *model.Agent) { a.CustomLabels = map[string]string{"gpu": "yes"} }),
		},

		repos: []*model.Repo{{ID: 1, OrgID: 3, Owner: "acme", FullName: "acme/engine"}, {ID: 2, OrgID: 9, Owner: "corp", FullName: "corp/web"}},
	}
	run := func(id, of int64, name string, agent int64) *model.Task {
		task := queued(id, of, 1, name, labels()).Task
		task.AgentID = agent
		return task
	}
	depends := func(ids ...string) func(*model.Task) { return func(t *model.Task) { t.Dependencies = ids } }
	line := &queue.Line{
		Running: map[int64]int{1: 2, 2: 1},
		Tasks: []queue.WaitingTask{
			queued(10, 1, 1, "mtr", labels("platform", arm), func(t *model.Task) { t.Boost = 5 }),
			queued(11, 1, 1, "unit", labels("platform", arm)),
			queued(12, 2, 2, "mtr", labels("platform", arm)),
			queued(13, 1, 1, "lint", labels("platform", amd)),
			queued(14, 3, 1, "perf", labels("gpu", "yes")),
			queued(15, 100, 7, "lost", labels("platform", arm)),
		},

		After: []*model.Task{
			queued(16, 1, 1, "publish", labels(), depends("10", "20", "77")).Task,
			queued(17, 1, 1, "report", labels(), depends("20", "10")).Task,
		},
		Runs: []*model.Task{run(21, 2, "web", 2), run(20, 1, "build", 1), run(22, 2, "old", 8)},
	}
	s := &Service{Line: toldLine{line}, OrgAgents: true, Now: func() time.Time { return waitNow }}
	a := &Access{store: rows, user: &model.User{Admin: true}}
	told, err := s.Queue(a)
	require.NoError(t, err)
	assert.Equal(t, 3, rows.read)
	assert.Equal(t, 3, told.Running)
	assert.Equal(t, 6, told.Waiting)
	assert.Equal(t, 2, told.After)
	assert.Equal(t, 3, told.Agents)
	assert.Equal(t, 6, told.Places)
	assert.Equal(t, []QueuePlaces{{amd, 3}}, told.PlacesFree)

	since := TimeAt(waitNow.Add(-time.Minute).Unix())
	busy := func(ahead int, message string) *Waiting {
		return &Waiting{
			Reason: WaitingAllBusy, Title: "All places for linux/arm64 are taken, 2 of 2.", Message: message,
			Since: since, Places: 2, PlacesTaken: 2, Ahead: ahead, SettingsOf: "server",
		}
	}
	engine := func(id int64) QueueOf { return QueueOf{Repo: "acme/engine", PipelineID: id, Pipeline: id + 1000} }
	assert.Equal(t, []QueueWait{
		{QueueOf: engine(1), Workflows: []string{"mtr", "unit"}, Labels: []string{"platform=" + arm}, First: true, Waiting: busy(0, "No workflow of another pipeline comes first.")},
		{QueueOf: QueueOf{"corp/web", 2, 1002}, Workflows: []string{"mtr"}, Labels: []string{"platform=" + arm}, Waiting: busy(2, "2 workflows of other pipelines come first.")},
		{QueueOf: engine(1), Workflows: []string{"lint"}, Labels: []string{"platform=" + amd}},
		{QueueOf: engine(3), Workflows: []string{"perf"}, Labels: []string{"gpu=yes"}, Waiting: &Waiting{
			Reason: WaitingNoMatchingAgent, Title: "No agent has the label gpu=yes.", Labels: []string{"gpu=yes"}, SettingsOf: "server", Since: since,
			Message: "Nothing starts until there is one. The file of the workflow asks for the label.",
		}},
		{QueueOf: QueueOf{"acme/engine", 100, 0}, Workflows: []string{"lost"}, Labels: []string{"platform=" + arm}, Waiting: busy(3, "3 workflows of other pipelines come first.")},
	}, told.Waits)
	require.Len(t, told.AfterOthers, 2)
	assert.Equal(t, "It waits for mtr, build.", told.AfterOthers[0].Waiting.Title, "one that is over is not told")
	assert.Equal(t, []QueueRun{
		{engine(1), "build", 1, "box-1"}, {engine(2), "web", 2, "box-2"}, {engine(2), "old", 8, ""},
	}, told.Runs)

	line.Paused = true
	told, err = s.Queue(a)
	require.NoError(t, err)
	assert.True(t, told.Paused)
	assert.Equal(t, WaitingPaused, told.Waits[0].Waiting.Reason)

	rows.err = assert.AnError
	_, err = s.Queue(a)
	require.Error(t, err)
	told, err = (&Service{}).Queue(a)
	require.NoError(t, err)
	assert.NotNil(t, told.Waits)
}

// Of a long queue the rows are cut, never the counts.
func TestQueueLong(t *testing.T) {
	line := &queue.Line{Running: map[int64]int{1: 2}}
	for i := range int64(3000) {
		line.Tasks = append(line.Tasks, queued(i, i/2, 1+i%40, fmt.Sprint("job ", i), labels(pipeline.LabelFilterRepo, fmt.Sprint(i%40))))
		line.Runs = append(line.Runs, queued(10_000+i, i, 1, "run", labels()).Task)
	}
	rows := &queueRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 0)}}
	s := &Service{Line: toldLine{line}, Now: func() time.Time { return waitNow }}
	told, err := s.Queue(&Access{store: rows, user: &model.User{Admin: true}})
	require.NoError(t, err)
	assert.Len(t, told.Waits, MaxQueueRows)
	assert.Len(t, told.Runs, MaxQueueRows)
	assert.Equal(t, []int{3000, 3000}, []int{told.Waiting, told.Running})
}

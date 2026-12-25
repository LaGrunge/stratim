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

func pidOf(name string) int { return len(name) }

func queued(id, of, repo int64, name string, asks map[string]string, change ...func(*model.Task)) queue.WaitingTask {
	t := waitingTask(id, of, asks, change...)
	t.Task.RepoID, t.Task.Name, t.Task.PID = repo, name, pidOf(name)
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
		task := queued(id, of, 1, name, labels("gpu", "yes")).Task
		task.AgentID = agent
		return task
	}
	depends := func(ids ...string) func(*model.Task) { return func(t *model.Task) { t.Dependencies = ids } }
	line := &queue.Line{
		Running: map[int64]int{1: 2, 2: 1},
		Tasks: []queue.WaitingTask{
			queued(10, 1, 1, "mtr", labels("platform", arm), func(t *model.Task) { t.Boost = 5 }),
			queued(11, 1, 1, "unit", labels("platform", arm)),
			queued(12, 2, 2, "mtr", labels("platform", arm), func(t *model.Task) { t.Boost = 4 }),
			queued(13, 1, 1, "lint", labels("platform", amd)),
			queued(14, 3, 1, "perf", labels("gpu", "yes")),
			queued(15, 100, 7, "lost", labels("platform", arm)),
		},
		After: []*model.Task{
			queued(16, 1, 1, "publish", labels(), depends("10", "20", "77")).Task,
			queued(17, 1, 1, "report", labels(), depends("20", "10")).Task,
			queued(18, 4, 1, "last", labels(), depends("77")).Task,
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
	assert.Equal(t, 3, told.After)
	assert.Equal(t, TimeAt(waitNow.Unix()), told.Now)
	assert.Equal(t, 3, told.Agents)
	assert.Equal(t, 6, told.Places)
	assert.Equal(t, []QueuePlaces{{amd, 3}}, told.PlacesFree)

	since, queuedAt := TimeAt(waitNow.Add(-time.Minute).Unix()), TimeAt(waitNow.Add(-time.Hour).Unix())
	busy := func(ahead int, message string) *Waiting {
		return &Waiting{
			Reason: WaitingAllBusy, Title: "All places for linux/arm64 are taken, 2 of 2.", Message: message,
			Since: since, QueuedAt: queuedAt, Places: 2, PlacesTaken: 2, Ahead: ahead, SettingsOf: "server",
		}
	}
	of := func(names ...string) (all []QueueWorkflow) {
		for _, name := range names {
			all = append(all, QueueWorkflow{pidOf(name), name})
		}
		return all
	}
	engine := func(id int64) QueueOf { return QueueOf{Repo: "acme/engine", PipelineID: id, Pipeline: id + 1000} }
	assert.Equal(t, []QueueWait{
		{QueueOf: engine(1), Workflows: of("mtr", "unit"), Labels: []string{"platform=" + arm}, First: true, Waiting: busy(0, "No workflow of another pipeline comes first.")},
		{QueueOf: QueueOf{"corp/web", 2, 1002}, Workflows: of("mtr"), Labels: []string{"platform=" + arm}, Waiting: busy(2, "2 workflows of other pipelines come first.")},
		{QueueOf: engine(1), Workflows: of("lint"), Labels: []string{"platform=" + amd}},
		{QueueOf: engine(3), Workflows: of("perf"), Labels: []string{"gpu=yes"}, Waiting: &Waiting{
			Reason: WaitingNoMatchingAgent, Title: "No agent has the label gpu=yes.", Labels: []string{"gpu=yes"}, SettingsOf: "server", Since: since, QueuedAt: queuedAt,
			Message: "Nothing starts until there is one. The file of the workflow asks for the label.",
		}},
		{QueueOf: QueueOf{"acme/engine", 100, 0}, Workflows: of("lost"), Labels: []string{"platform=" + arm}, Waiting: busy(3, "3 workflows of other pipelines come first.")},
	}, told.Waits)
	require.Len(t, told.AfterOthers, 3)
	assert.Equal(t, "It waits for mtr, build.", told.AfterOthers[0].Waiting.Title, "one that is over is not told")
	assert.Equal(t, WaitingWorkflow, told.AfterOthers[2].Waiting.Reason, "whatever is known of the others")
	assert.Equal(t, "It waits for others.", told.AfterOthers[2].Waiting.Title)
	running := func(name string, agent int64, called string) QueueRunning {
		return QueueRunning{QueueWorkflow{pidOf(name), name}, []string{"gpu=yes"}, agent, called}
	}
	assert.Equal(t, []QueueRun{
		{engine(1), []QueueRunning{running("build", 1, "box-1")}},
		{engine(2), []QueueRunning{running("web", 2, "box-2"), running("old", 8, "")}},
	}, told.Runs, "a row for each pipeline, the oldest first")

	line.Paused = true
	told, err = s.Queue(a)
	require.NoError(t, err)
	assert.True(t, told.Paused)
	var why []string
	for _, w := range told.Waits {
		why = append(why, w.Waiting.Reason)
		assert.Equal(t, queuedAt, w.Waiting.QueuedAt)
	}
	assert.Equal(t, []string{WaitingPaused, WaitingPaused, WaitingPaused, WaitingNoMatchingAgent, WaitingPaused}, why, "one no agent takes is told all the same")

	// the pipeline put first may have only such that wait for others
	line.After[2].Boost = 6
	told, err = s.Queue(a)
	require.NoError(t, err)
	assert.False(t, told.Waits[0].First)
	assert.True(t, told.AfterOthers[2].First)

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
		// the queue tells those that run in any order
		line.Runs = append(line.Runs, queued(10_000+i, 2999-i, 1, "run", labels()).Task)
		line.After = append(line.After, queued(20_000+i, i, 1, "after", labels()).Task)
	}
	rows := &queueRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 0)}}
	s := &Service{Line: toldLine{line}, Now: func() time.Time { return waitNow }}
	told, err := s.Queue(&Access{store: rows, user: &model.User{Admin: true}})
	require.NoError(t, err)
	// the contract tells the number
	assert.Len(t, told.Waits, 500)
	assert.Len(t, told.AfterOthers, 500)
	assert.Len(t, told.Runs, 500)
	assert.Equal(t, QueueOf{Repo: "acme/engine", PipelineID: 499}, told.Runs[499].QueueOf)
	assert.Equal(t, []int{3000, 3000, 3000}, []int{told.Waiting, told.Running, told.After})
}

// Those at their limit get no agent before the others.
func TestQueueAheadSkipsLimited(t *testing.T) {
	atLimit := queued(1, 1, 1, "deploy", labels())
	atLimit.Limited, atLimit.Task.ConcurrencyLimit = true, 1
	line := &queue.Line{Running: map[int64]int{1: 2}, Tasks: []queue.WaitingTask{atLimit, queued(2, 2, 1, "mtr", labels()), queued(3, 3, 1, "mtr", labels())}}
	rows := &queueRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 0)}}
	told, err := (&Service{Line: toldLine{line}, Now: func() time.Time { return waitNow }}).Queue(&Access{store: rows, user: &model.User{Admin: true}})
	require.NoError(t, err)
	require.Len(t, told.Waits, 3)
	assert.Equal(t, WaitingLimit, told.Waits[0].Waiting.Reason)
	assert.Equal(t, []int{0, 1}, []int{told.Waits[1].Waiting.Ahead, told.Waits[2].Waiting.Ahead})
}

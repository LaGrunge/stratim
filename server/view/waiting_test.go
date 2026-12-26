// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

type agentRows struct {
	store.Store
	agents []*model.Agent
	err    error
	reads  int
	// org is the name of the organization, acme if empty; orgErr that it cannot be read.
	org      string
	orgErr   error
	orgReads int
}

func (r *agentRows) OrgGet(id int64) (*model.Org, error) {
	r.orgReads++
	if r.orgErr != nil {
		return nil, r.orgErr
	}
	return &model.Org{ID: id, Name: cmp.Or(r.org, "acme")}, nil
}

func (r *agentRows) AgentsOf(int64) ([]*model.Agent, error) { r.reads++; return r.agents, r.err }

type toldWaits struct{ told *queue.Waits }

func (toldWaits) WaitingForAgent([]int64) map[int64]time.Time { return nil }
func (w toldWaits) Waits(int64) *queue.Waits                  { return w.told }

var waitNow = time.Unix(1_800_000_000, 0)

func agentAt(id, org int64, ago time.Duration, change ...func(*model.Agent)) *model.Agent {
	a := &model.Agent{ID: id, OrgID: org, Name: "box-" + strconv.FormatInt(id, 10), Platform: "linux/amd64", Backend: "docker", Capacity: 2, LastContact: waitNow.Add(-ago).Unix()}
	for _, c := range change {
		c(a)
	}
	return a
}

func labels(more ...string) map[string]string {
	l := map[string]string{pipeline.LabelFilterRepo: "acme/engine", pipeline.LabelFilterOrg: "3"}
	for i := 0; i < len(more); i += 2 {
		l[more[i]] = more[i+1]
	}
	return l
}

func waitingTask(id, of int64, asks map[string]string, change ...func(*model.Task)) queue.WaitingTask {
	t := &model.Task{ID: strconv.FormatInt(id, 10), PipelineID: of, Labels: asks}
	for _, c := range change {
		c(t)
	}
	return queue.WaitingTask{Task: t, Since: waitNow.Add(-time.Minute), Queued: waitNow.Add(-time.Hour)}
}

func TestWaitingOf(t *testing.T) {
	const server, org = model.IDNotSet, 3
	admin := &model.User{Login: "root", Admin: true}
	off := func(a *model.Agent) { a.NoSchedule = true }
	outdated := func(a *model.Agent) { a.Outdated = true }
	unable := func(a *model.Agent) { a.Lacks = map[string]string{"inputs": "its disk is full"} }
	labeled := func(name, value string) func(*model.Agent) {
		return func(a *model.Agent) { a.CustomLabels = map[string]string{name: value} }
	}
	added := func(id, org int64, ago time.Duration, change ...func(*model.Agent)) *model.Agent {
		a := agentAt(id, org, 0, change...)
		a.LastContact, a.Created, a.Platform, a.Backend = 0, waitNow.Add(-ago).Unix(), "", ""
		return a
	}
	needsInputs := func(t *model.Task) { t.Requires = []string{"inputs"} }
	only := []string{pipeline.LabelOrgAgentsOnly, "true"}
	for name, c := range map[string]struct {
		user    *model.User
		agents  []*model.Agent
		task    queue.WaitingTask
		running map[int64]int
		want    *Waiting
	}{
		"its agents are of another release": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 0, outdated), agentAt(2, server, 0, outdated, off)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{
				Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", SettingsOf: "server",
				Message: "box-1 is of another release than the server, box-2 is of another release than the server.",
			},
		},
		"its agent is of another release, whoever asks": {
			agents: []*model.Agent{agentAt(1, server, 0, outdated)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "1 agent is of another release than the server."},
		},
		"there is no agent": {
			task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingNoMatchingAgent, Title: "There is no agent.", Message: "Nothing starts until there is one. An admin of the server or of acme can add one."},
		},
		"no agent has a label": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels("sign", "yes", "platform", "linux/amd64")),
			want: &Waiting{
				Reason: WaitingNoMatchingAgent, Title: "No agent has the label sign=yes.", Labels: []string{"sign=yes"}, SettingsOf: "server",
				Message: "Nothing starts until there is one. The file of the workflow asks for the label.",
			},
		},
		"no agent has the platform": {
			agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels("platform", "linux/arm64")),
			want: &Waiting{Reason: WaitingNoMatchingAgent, Title: "No agent has the platform linux/arm64.", Labels: []string{"platform=linux/arm64"}, Message: "Nothing starts until there is one. An admin of the server or of acme can add one."},
		},
		"each label is on another agent": {
			agents: []*model.Agent{agentAt(1, server, 0, labeled("gpu", "a")), agentAt(2, server, 0, labeled("!disk", "b"))}, task: waitingTask(2, 1, labels("gpu", "a", "disk", "b")),
			want: &Waiting{
				Reason: WaitingNoMatchingAgent, Title: "No agent has all of its labels: disk=b, gpu=a.", Labels: []string{"disk=b", "gpu=a"},
				Message: "Nothing starts until there is one. The file of the workflow asks for the labels. An admin of the server or of acme can add one.",
			},
		},
		"silent and turned off, by name": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 0, off), agentAt(2, server, 3*time.Hour)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "box-1 is turned off, box-2 is silent for 3 h.", SettingsOf: "server"},
		},
		"to others how many": {
			user: &model.User{Login: "ada"}, agents: []*model.Agent{agentAt(1, server, 0, off), agentAt(2, server, time.Hour), agentAt(3, org, time.Hour)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "2 agents are silent, 1 agent is turned off."},
		},
		"the organization takes only its own, which are away": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 0), agentAt(2, org, 72*time.Hour)}, task: waitingTask(2, 1, labels(only...)),
			want: &Waiting{
				Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", OrgAgentsOnly: true, SettingsOf: "org",
				Message: "box-2 is silent for 3 d. Agents of the server are at work, but acme took only its own when the run was made.",
			},
		},
		"the organization takes only its own, and has none": {
			agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels(only...)),
			want: &Waiting{
				Reason: WaitingOrgAgentsOnly, Title: "No agent of acme has its labels.", OrgAgentsOnly: true,
				Message: "Agents of the server have them, but acme took only its own when the run was made.",
			},
		},
		"none is able": {
			agents: []*model.Agent{agentAt(1, server, 0, unable)}, task: waitingTask(2, 1, labels(), needsInputs),
			want: &Waiting{Reason: WaitingNoCapableAgent, Title: "No agent is able to do what it needs: inputs.", Message: "Of the 1 at work with its labels none is: its disk is full."},
		},
		"one that lost it gets it again": {
			agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels(), func(t *model.Task) { t.Holders = []int64{1} }),
		},
		"one is starting, whatever it will take": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 3*time.Hour), added(2, server, 14*time.Minute), added(3, server, 0, off)}, task: waitingTask(2, 1, labels("platform", "linux/arm64", "gpu", "yes")),
			want: &Waiting{Reason: WaitingAgentStarting, Title: "An agent is starting.", Message: "It was added just now. What it takes is known once it is there.", SettingsOf: "server"},
		},
		"two are starting, those there are not able": {
			agents: []*model.Agent{agentAt(1, server, 0), added(2, server, 0), added(3, org, 0)}, task: waitingTask(2, 1, labels(), needsInputs),
			want: &Waiting{Reason: WaitingAgentStarting, Title: "2 agents are starting.", Message: "They were added just now. What they take is known once they are there."},
		},
		"one that never came is not starting": {
			user: admin, agents: []*model.Agent{added(1, server, 16*time.Minute)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "box-1 was never there.", SettingsOf: "server"},
		},
		"one of the server is starting, the organization takes only its own": {
			agents: []*model.Agent{added(1, server, 0)}, task: waitingTask(2, 1, labels(only...)),
			want: &Waiting{Reason: WaitingNoMatchingAgent, Title: "acme has no agent, and took none of the server when the run was made.", Message: "Nothing starts until there is one. An admin of acme can add one."},
		},
		"those there are busy, one is starting": {
			agents: []*model.Agent{agentAt(1, server, 0), added(2, server, 0)}, task: waitingTask(2, 1, labels("platform", "linux/amd64")), running: map[int64]int{1: 2},
			want: &Waiting{Reason: WaitingAllBusy, Title: "All places for linux/amd64 are taken, 2 of 2.", Message: "1 workflow of another pipeline comes first.", Places: 2, PlacesTaken: 2, Ahead: 1},
		},
		"all are busy": {
			agents: []*model.Agent{agentAt(1, server, 0), agentAt(2, server, 0), agentAt(3, server, time.Hour)}, task: waitingTask(2, 1, labels("platform", "linux/amd64")), running: map[int64]int{1: 2, 2: 3},
			want: &Waiting{Reason: WaitingAllBusy, Title: "All places for linux/amd64 are taken, 4 of 4.", Message: "1 workflow of another pipeline comes first.", Places: 4, PlacesTaken: 4, Ahead: 1},
		},
		"an agent has a place": {
			agents: []*model.Agent{agentAt(1, server, 0), agentAt(2, server, 0)}, task: waitingTask(2, 1, labels()), running: map[int64]int{1: 2, 2: 1},
		},
		"it asks for a host, all are busy": {
			agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels("hostname", "nowhere")), running: map[int64]int{1: 2},
			want: &Waiting{Reason: WaitingHost, Title: "It asks for the host nowhere.", Message: "Whether that agent is there is not known."},
		},
		"it asks for a host, one is free": {
			agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels("hostname", "nowhere")),
			want: &Waiting{Reason: WaitingHost, Title: "It asks for the host nowhere.", Message: "Whether that agent is there is not known."},
		},
		"it asks for a host an agent has as its own label": {
			agents: []*model.Agent{agentAt(1, server, 0, labeled("hostname", "big")), agentAt(2, server, 0)}, task: waitingTask(2, 1, labels("hostname", "big")), running: map[int64]int{1: 2},
			want: &Waiting{Reason: WaitingAllBusy, Title: "All places are taken, 2 of 2.", Message: "1 workflow of another pipeline comes first.", Places: 2, PlacesTaken: 2, Ahead: 1},
		},
		"a host and a label": {
			user: admin, agents: []*model.Agent{agentAt(1, server, 0)}, task: waitingTask(2, 1, labels("hostname", "big", "sign", "yes")),
			want: &Waiting{
				Reason: WaitingNoMatchingAgent, Title: "No agent has the label sign=yes.", Labels: []string{"sign=yes"}, SettingsOf: "server",
				Message: "Nothing starts until there is one. The file of the workflow asks for the label.",
			},
		},
		"silent for a minute is there": {
			agents: []*model.Agent{agentAt(1, server, time.Minute)}, task: waitingTask(2, 1, labels()),
		},
		"silent for three is not": {
			agents: []*model.Agent{agentAt(1, server, 3*time.Minute)}, task: waitingTask(2, 1, labels()),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "1 agent is silent."},
		},
		"those of the server are away too": {
			agents: []*model.Agent{agentAt(1, server, time.Hour), agentAt(2, org, time.Hour)}, task: waitingTask(2, 1, labels(only...)),
			want: &Waiting{Reason: WaitingAgentsOffline, Title: "No agent with its labels is at work.", Message: "1 agent is silent."},
		},
		"its limit": {
			task: queue.WaitingTask{Task: &model.Task{ID: "2", PipelineID: 1, ConcurrencyLimit: 1}, Limited: true, Since: waitNow.Add(-time.Minute), Queued: waitNow.Add(-time.Hour)},
			want: &Waiting{Reason: WaitingLimit, Title: "Its limit is reached: 1 at once.", Message: "The file of the workflow sets the limit; others of its group run or come first."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			waits := &queue.Waits{Running: c.running, Tasks: []queue.WaitingTask{
				waitingTask(8, 7, labels("platform", "linux/arm64")), // for another agent
				waitingTask(9, 7, labels("platform", "linux/amd64")),
				c.task,
				waitingTask(10, 7, labels()), // after it
			}}
			s := &Service{AgentWaits: toldWaits{waits}, OrgAgents: true}
			a := &Access{store: &agentRows{agents: c.agents}, user: c.user}
			p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}, {ID: 3, State: model.StatusRunning}}}
			if c.want != nil {
				c.want.Since, c.want.QueuedAt = TimeAt(waitNow.Add(-time.Minute).Unix()), TimeAt(waitNow.Add(-time.Hour).Unix())
			}
			assert.Equal(t, c.want, s.waitingOf(a, &model.Repo{OrgID: org, Owner: "acme"}, p, waitNow)[2])
		})
	}
}

func TestWaitingOfOthers(t *testing.T) {
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{
		{ID: 1, Name: "pkg", State: model.StatusRunning},
		{ID: 2, Name: "test", State: model.StatusPending, DependsOn: []string{"pkg"}},
		{ID: 3, Name: "docs", State: model.StatusPending},
	}}
	rows := &agentRows{err: errors.New("away")}
	a := &Access{store: rows}
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(3, 1, labels())}}
	s := &Service{AgentWaits: toldWaits{waits}}
	of := func() map[int64]*Waiting { return s.waitingOf(a, &model.Repo{}, p, waitNow) }

	told := of()
	require.Len(t, told, 1, "it is told all the same when the agents cannot be read")
	assert.Equal(t, &Waiting{Reason: WaitingWorkflow, Title: "It waits for pkg.", Message: "What it depends on has to end first.", Workflows: []string{"pkg"}}, told[2])

	waits.Paused, rows.reads = true, 0
	assert.Equal(t, WaitingPaused, of()[3].Reason)
	assert.Empty(t, of()[3].SettingsOf)
	a.user = &model.User{Admin: true}
	assert.Equal(t, "server", of()[3].SettingsOf)
	assert.Zero(t, rows.reads)

	p.Status = model.StatusBlocked
	assert.Empty(t, of())
	p.Status = model.StatusPending
	s.AgentWaits = nil
	assert.Empty(t, of())
}

// Who was an admin of the organization by what is too old to go by sees no names, and
// the forge is asked again.
func TestWaitingOfMembership(t *testing.T) {
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(2, 1, labels())}}
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}}}
	repo := &model.Repo{OrgID: 3, Owner: "acme"}
	for name, c := range map[string]struct {
		known   *model.OrgPerm
		holds   bool
		message string
		of      string
		due     int
	}{
		"admin":           {&model.OrgPerm{Member: true, Admin: true}, true, "box-1 is silent for 3 h.", "org", 0},
		"member":          {&model.OrgPerm{Member: true}, true, "1 agent is silent.", "", 0},
		"admin, expired":  {&model.OrgPerm{Member: true, Admin: true}, false, "1 agent is silent.", "", 1},
		"never asked for": {nil, false, "1 agent is silent.", "", 1},
	} {
		a := &Access{store: &agentRows{agents: []*model.Agent{agentAt(1, 3, 3*time.Hour)}}, user: &model.User{Login: "ada"}}
		s := &Service{AgentWaits: toldWaits{waits}, OrgAgents: true, Memberships: func(_ *model.User, org string) (*model.OrgPerm, time.Time, bool) {
			assert.Equal(t, "acme", org)
			return c.known, waitNow, c.holds
		}}
		told := s.waitingOf(a, repo, p, waitNow)[2]
		assert.Equal(t, c.message, told.Message, name)
		assert.Equal(t, c.of, told.SettingsOf, name)
		assert.Zero(t, told.SettingsForge, name)
		assert.Len(t, a.DueOrgs(), c.due, name)
	}
}

// The organization of a repo of another forge than the reader's is told with its forge.
func TestWaitingOfAnotherForge(t *testing.T) {
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(2, 1, labels())}}
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}}}
	a := &Access{store: &agentRows{agents: []*model.Agent{agentAt(1, 3, 3*time.Hour)}}, user: &model.User{Login: "ada", Admin: true, ForgeID: 1}}
	s := &Service{AgentWaits: toldWaits{waits}, OrgAgents: true}
	told := s.waitingOf(a, &model.Repo{OrgID: 3, Owner: "acme", ForgeID: 2}, p, waitNow)[2]
	assert.Equal(t, "org", told.SettingsOf)
	assert.EqualValues(t, 2, told.SettingsForge)
}

// Whom to turn to for the first agent: an admin of the organization may add it, if the
// server lets organizations have some.
func TestWaitingWhoAdds(t *testing.T) {
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(2, 1, labels())}}
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}}}
	of := func(user *model.User, bot *model.BotToken, orgAgents bool) (string, string) {
		s := &Service{AgentWaits: toldWaits{waits}, OrgAgents: orgAgents}
		told := s.waitingOf(&Access{store: &agentRows{}, user: user, bot: bot}, &model.Repo{Owner: "acme", OrgID: 5}, p, waitNow)[2]
		return told.Message, told.SettingsOf
	}
	const until = "Nothing starts until there is one."
	for name, c := range map[string]struct {
		user      *model.User
		bot       *model.BotToken
		orgAgents bool
		message   string
		where     string
	}{
		"of the server":                      {&model.User{Admin: true}, nil, true, until, "server"},
		"of the organization":                {&model.User{Login: "acme", OrgID: 5}, nil, true, until, "org"},
		"of one that may have none":          {&model.User{Login: "acme", OrgID: 5}, nil, false, until + " An admin of the server can add one.", ""},
		"nobody":                             {&model.User{Login: "ada"}, nil, true, until + " An admin of the server or of acme can add one.", ""},
		"a bot of an admin, who is not told": {&model.User{Admin: true}, &model.BotToken{}, true, until + " An admin of the server or of acme can add one.", ""},
	} {
		message, where := of(c.user, c.bot, c.orgAgents)
		assert.Equal(t, c.message, message, name)
		assert.Equal(t, c.where, where, name)
	}

	s := &Service{AgentWaits: toldWaits{waits}}
	rows := &agentRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 3*time.Hour)}}
	a := &Access{store: rows, user: &model.User{Admin: true}, bot: &model.BotToken{}}
	assert.Equal(t, "1 agent is silent.", s.waitingOf(a, &model.Repo{}, p, waitNow)[2].Message, "a bot sees no names")
	assert.NotContains(t, s.waitingOf(a, &model.Repo{Owner: "acme", OrgID: 5}, p, waitNow)[2].Message, "box-1")
}

// Two that ask for the same labels but not for the same capabilities have each their
// reason, and those of the same pipeline are not before one another.
func TestWaitingApart(t *testing.T) {
	needs := func(t *model.Task) { t.Requires = []string{"inputs"} }
	waits := &queue.Waits{Running: map[int64]int{1: 2}, Tasks: []queue.WaitingTask{
		waitingTask(2, 1, labels()), waitingTask(3, 1, labels(), needs), waitingTask(4, 1, labels()),
		waitingTask(5, 7, labels("hostname", "nowhere")), waitingTask(6, 1, labels()),
	}}
	p := &model.Pipeline{ID: 1}
	for _, id := range []int64{2, 3, 4, 6} {
		p.Workflows = append(p.Workflows, &model.Workflow{ID: id, State: model.StatusPending})
	}
	a := &Access{store: &agentRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 0)}}}
	told := (&Service{AgentWaits: toldWaits{waits}}).waitingOf(a, &model.Repo{}, p, waitNow)
	assert.Equal(t, WaitingAllBusy, told[2].Reason)
	assert.Equal(t, WaitingNoCapableAgent, told[3].Reason)
	assert.Zero(t, told[4].Ahead, "its own are before it")
	assert.Zero(t, told[6].Ahead, "one for a host may never start")
}

// The names a config or an agent gives are cut and on one line, the sentence stays whole.
func TestWaitingNames(t *testing.T) {
	long := strings.Repeat("x", 100)
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(2, 1, labels("sign", "a\nb"+long, "gpu", long, "disk", long, "z", "1"))}}
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}, {ID: 3, State: model.StatusPending, DependsOn: []string{long}}, {Name: long, State: model.StatusRunning}}}
	a := &Access{store: &agentRows{agents: []*model.Agent{agentAt(1, model.IDNotSet, 0)}}}
	told := (&Service{AgentWaits: toldWaits{waits}}).waitingOf(a, &model.Repo{Owner: "acme", OrgID: 5}, p, waitNow)
	assert.True(t, strings.HasPrefix(told[2].Title, "No agent has the labels disk=xxx"), told[2].Title)
	assert.True(t, strings.HasSuffix(told[2].Title, "… and 1 more."), told[2].Title)
	assert.Less(t, len(told[2].Title), 250)
	assert.NotContains(t, told[2].Title, "\n")
	assert.Len(t, []rune(told[3].Title), len("It waits for .")+60)
}

// The repo was moved, and its row still has the organization of before: who is an admin
// of the new owner sees no names of the agents of the old one, nor does anyone when the
// organization cannot be read.
func TestWaitingOfMovedRepo(t *testing.T) {
	waits := &queue.Waits{Tasks: []queue.WaitingTask{waitingTask(2, 1, labels()), waitingTask(3, 1, labels("gpu", "yes"))}}
	p := &model.Pipeline{ID: 1, Workflows: []*model.Workflow{{ID: 2, State: model.StatusPending}, {ID: 3, State: model.StatusPending}}}
	repo := &model.Repo{OrgID: 3, Owner: "acme"}
	s := &Service{AgentWaits: toldWaits{waits}, OrgAgents: true, Memberships: func(_ *model.User, org string) (*model.OrgPerm, time.Time, bool) {
		return &model.OrgPerm{Member: org == "acme", Admin: org == "acme"}, waitNow, true
	}}
	for name, c := range map[string]struct {
		rows    *agentRows
		login   string
		message string
		of      string
	}{
		"as it is":                    {&agentRows{}, "ada", "box-1 is silent for 3 h.", "org"},
		"moved":                       {&agentRows{org: "umbrella"}, "ada", "1 agent is silent.", ""},
		"moved to the user":           {&agentRows{org: "umbrella"}, "acme", "1 agent is silent.", ""},
		"the organization is unknown": {&agentRows{orgErr: errors.New("away")}, "ada", "1 agent is silent.", ""},
	} {
		c.rows.agents = []*model.Agent{agentAt(1, 3, 3*time.Hour)}
		told := s.waitingOf(&Access{store: c.rows, user: &model.User{Login: c.login}}, repo, p, waitNow)[2]
		assert.Equal(t, c.message, told.Message, name)
		assert.Equal(t, c.of, told.SettingsOf, name)
		assert.Equal(t, 1, c.rows.orgReads, name)
	}
}

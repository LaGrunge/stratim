// Copyright 2023 Woodpecker Authors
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

package datastore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestAgentFindByToken(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent := &model.Agent{
		ID:    int64(1),
		Name:  "test",
		Token: "secret-token",
	}
	err := store.AgentCreate(agent)
	assert.NoError(t, err)

	_agent, err := store.AgentFindByToken(agent.Token)
	assert.NoError(t, err)
	assert.EqualValues(t, 1, _agent.ID)

	_agent, err = store.AgentFindByToken("")
	assert.ErrorIs(t, err, ErrNoTokenProvided)
	assert.Nil(t, _agent)
}

func TestAgentFindByID(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent := &model.Agent{
		ID:    int64(1),
		Name:  "test",
		Token: "secret-token",
	}
	err := store.AgentCreate(agent)
	assert.NoError(t, err)

	_agent, err := store.AgentFind(agent.ID)
	assert.NoError(t, err)
	assert.Equal(t, "secret-token", _agent.Token)
}

func TestAgentNames(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	for _, name := range []string{"amd64-1", "arm64-1", "amd64-2"} {
		assert.NoError(t, store.AgentCreate(&model.Agent{Name: name, Token: "token-" + name}))
	}
	names, err := store.AgentNames(1, 3, 99)
	assert.NoError(t, err)
	assert.Equal(t, map[int64]string{1: "amd64-1", 3: "amd64-2"}, names, "none for one that is gone")

	names, err = store.AgentNames()
	assert.NoError(t, err)
	assert.Empty(t, names)
}

func TestAgentList(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent1 := &model.Agent{
		ID:   int64(1),
		Name: "test-1",
	}
	agent2 := &model.Agent{
		ID:   int64(2),
		Name: "test-2",
	}
	err := store.AgentCreate(agent1)
	assert.NoError(t, err)
	err = store.AgentCreate(agent2)
	assert.NoError(t, err)

	agents, err := store.AgentList(&model.ListOptionsWithAll{All: true})
	assert.NoError(t, err)
	assert.Equal(t, 2, len(agents))

	agents, err = store.AgentList(&model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 1}})
	assert.NoError(t, err)
	assert.Equal(t, 1, len(agents))
}

func TestAgentUpdate(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent := &model.Agent{
		ID:    int64(1),
		Name:  "test",
		Token: "secret-token",
	}
	err := store.AgentCreate(agent)
	assert.NoError(t, err)

	agent.Backend = "local"
	agent.Capacity = 2
	agent.Version = "next-abcdef"
	err = store.AgentUpdate(agent)
	assert.NoError(t, err)
}

// That an agent was seen leaves alone what it told meanwhile.
func TestAgentSeen(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent := &model.Agent{Name: "test", Token: "secret-token", Lacks: map[string]string{"inputs": "not known yet"}}
	require.NoError(t, store.AgentCreate(agent))
	old := *agent
	agent.Lacks, agent.Capabilities = nil, []string{"inputs"}
	require.NoError(t, store.AgentUpdate(agent))
	old.LastContact, old.LastWork = 5, 6
	require.NoError(t, store.AgentSeen(&old))

	agent, err := store.AgentFind(agent.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"inputs"}, agent.Capabilities)
	assert.Empty(t, agent.Lacks)
	assert.Equal(t, []int64{5, 6}, []int64{agent.LastContact, agent.LastWork})
}

func TestAgentListForOrg(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent1 := &model.Agent{
		ID:    int64(1),
		Name:  "test-1",
		OrgID: int64(100),
	}
	agent2 := &model.Agent{
		ID:    int64(2),
		Name:  "test-2",
		OrgID: int64(100),
	}
	agent3 := &model.Agent{
		ID:    int64(3),
		Name:  "test-3",
		OrgID: int64(200),
	}
	assert.NoError(t, store.AgentCreate(agent1))
	assert.NoError(t, store.AgentCreate(agent2))
	assert.NoError(t, store.AgentCreate(agent3))

	agents, err := store.AgentListForOrg(100, &model.ListOptionsWithAll{All: true})
	assert.NoError(t, err)
	assert.Equal(t, 2, len(agents))
	assert.Equal(t, "test-1", agents[0].Name)
	assert.Equal(t, "test-2", agents[1].Name)

	agents, err = store.AgentListForOrg(200, &model.ListOptionsWithAll{All: true})
	assert.NoError(t, err)
	assert.Equal(t, 1, len(agents))
	assert.Equal(t, "test-3", agents[0].Name)

	agents, err = store.AgentListForOrg(100, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 1}})
	assert.NoError(t, err)
	assert.Equal(t, 1, len(agents))
	assert.Equal(t, "test-1", agents[0].Name)
}

// What people set of an agent leaves alone what it told meanwhile, and the other way round.
func TestAgentSet(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	agent := &model.Agent{Name: "test", Token: "secret-token", LastContact: 5, ProtoVersion: proto.Version - 1}
	require.NoError(t, store.AgentCreate(agent))
	read, err := store.AgentFind(agent.ID)
	require.NoError(t, err)
	assert.True(t, read.Outdated)

	agent.LastContact, agent.ProtoVersion = 6, proto.Version
	require.NoError(t, store.AgentSeen(agent))
	read.Name, read.NoSchedule, read.Filters = "new", true, map[string]string{"a": "b"}
	require.NoError(t, store.AgentSet(read))
	require.NoError(t, store.AgentSeen(agent))

	read, err = store.AgentFind(agent.ID)
	require.NoError(t, err)
	assert.False(t, read.Outdated)
	assert.EqualValues(t, 6, read.LastContact)
	assert.Equal(t, "new", read.Name)
	assert.True(t, read.NoSchedule)
	assert.Equal(t, map[string]string{"a": "b"}, read.Filters)
}

// An agent that was there and registered with another version of the protocol is outdated.
func TestAgentOutdated(t *testing.T) {
	store, closer := newTestStore(t, new(model.Agent))
	defer closer()

	for name, c := range map[string]struct {
		contact  int64
		version  int32
		outdated bool
	}{
		"starts":    {0, 0, false},
		"right":     {5, proto.Version, false},
		"another":   {5, proto.Version - 1, true},
		"never was": {5, 0, true},
	} {
		agent := &model.Agent{Name: name, Token: name, LastContact: c.contact, ProtoVersion: c.version}
		require.NoError(t, store.AgentCreate(agent))
		found, err := store.AgentFind(agent.ID)
		require.NoError(t, err)
		assert.Equal(t, c.outdated, found.Outdated, name)
	}
	agents, err := store.AgentList(&model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	for _, agent := range agents {
		assert.Equal(t, agent.Name == "another" || agent.Name == "never was", agent.Outdated, agent.Name)
	}
}

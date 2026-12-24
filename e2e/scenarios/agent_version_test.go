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

//go:build test

package scenarios

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

// TestAgentOfAnotherVersion: an agent that speaks another version of the protocol than
// the server gets no work, whichever call it makes; one of the server's version does.
func TestAgentOfAnotherVersion(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(`
skip_clone: true
steps: [ { name: build, image: dummy, commands: [echo built] } ]
`)}})
	conn, err := grpc.NewClient(env.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	agents, server := proto.NewWoodpeckerAuthClient(conn), proto.NewWoodpeckerClient(conn)
	right := metadata.AppendToOutgoingContext(t.Context(), proto.VersionHeader, strconv.Itoa(int(proto.Version)))
	hello := &proto.AuthRequest{AgentToken: setup.TestAgentToken, AgentId: -1}
	// let in before the server was upgraded
	let, err := agents.Auth(right, hello)
	require.NoError(t, err)

	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	for name, ctx := range map[string]func(more ...string) []string{
		"another": func(more ...string) []string {
			return append(more, proto.VersionHeader, strconv.Itoa(int(proto.Version)-1))
		},
		"none": func(more ...string) []string { return more },
	} {
		_, err = agents.Auth(metadata.AppendToOutgoingContext(t.Context(), ctx()...), hello)
		assert.True(t, proto.IsAgentVersion(err), "%s: %v", name, err)
		next, err := server.Next(metadata.AppendToOutgoingContext(t.Context(), ctx("token", let.GetAccessToken())...), &proto.NextRequest{
			Filter: &proto.Filter{Labels: map[string]string{"repo": "*", "platform": "*", "backend": "*", "hostname": "*"}},
		})
		assert.True(t, proto.IsAgentVersion(err), "%s: %v", name, err)
		assert.Nil(t, next.GetWorkflow(), name)
	}

	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	assert.Equal(t, model.StatusSuccess, setup.WaitForPipeline(t, env.Store, created.ID).Status)
	setup.AssertWorkflowRanOnAgent(t, env.Store, created, "woodpecker", agent)
}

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
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/server"
	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
)

// The autoscaler's watcher, on the server's own event stream, is kicked by
// a pipeline a webhook made: the server tells it at the severity the
// watcher asks for.
func TestAutoscalerKickedByAPipeline(t *testing.T) {
	env := setup.StartServer(t.Context(), t, []*forge_types.FileMeta{
		{Name: ".woodpecker.yaml", Data: []byte(webhookYAML)},
	})
	// the autoscaler's token is an admin's: it manages agents, and an admin
	// reads the events of every repo
	env.Fixtures.Owner.Admin = true
	require.NoError(t, env.Store.UpdateUser(env.Fixtures.Owner))
	var kicks atomic.Int32
	go server.NewQueueWatcher(env.OwnerClient(t), func() { kicks.Add(1) }).Run(t.Context())
	// subscribed: kicked once for the stream
	require.Eventually(t, func() bool { return kicks.Load() >= 1 }, 10*time.Second, 10*time.Millisecond)
	subscribed := kicks.Load()

	status, _ := env.Deliver(t, "autoscaler-kick", pushPayload("a11"))
	require.Equal(t, http.StatusAccepted, status)
	require.Eventually(t, func() bool { return kicks.Load() > subscribed }, 10*time.Second, 10*time.Millisecond,
		"kicked by pipeline.created")
}

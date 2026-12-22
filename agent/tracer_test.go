// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package agent

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/state"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	rpc_mocks "go.woodpecker-ci.org/woodpecker/v3/rpc/mocks"
)

func TestTracerReportsBuiltCommit(t *testing.T) {
	peer := rpc_mocks.NewMockPeer(t)
	peer.On("Update", mock.Anything, "1", mock.MatchedBy(func(s rpc.StepState) bool {
		return s.StepUUID == "clone" && s.Exited && s.BuiltCommit == "abc"
	})).Return(nil).Once()

	runner := &Runner{client: peer}
	trace := runner.createTracer(t.Context(), t.Context(), zerolog.Nop(), &rpc.Workflow{ID: "1"})
	require.NoError(t, trace(&state.State{
		CurrStep:      &backend_types.Step{UUID: "clone"},
		CurrStepState: backend_types.State{Exited: true, BuiltCommit: "abc"},
	}))
}

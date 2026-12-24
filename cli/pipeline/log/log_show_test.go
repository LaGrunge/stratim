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

package log

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/mocks"
)

// A log that was deleted does not keep those of the steps after it from being
// shown; any other error does.
func TestPipelineLogGoesOnAfterADeletedOne(t *testing.T) {
	pipeline := &woodpecker.Pipeline{Workflows: []*woodpecker.Workflow{{Name: "w", Children: []*woodpecker.Step{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}}}}}
	for status, goesOn := range map[int]bool{http.StatusGone: true, http.StatusNotFound: false} {
		client := mocks.NewMockClient(t)
		client.On("Pipeline", int64(3), int64(4)).Return(pipeline, nil)
		client.On("StepLogEntries", int64(3), int64(4), int64(1)).Return(nil, &woodpecker.ClientError{StatusCode: status, Message: "somebody deleted the log"})
		if goesOn {
			client.On("StepLogEntries", int64(3), int64(4), int64(2)).Return([]*woodpecker.LogEntry{{Data: []byte("a line")}}, nil)
		}
		err := pipelineLog(client, 3, 4)
		if goesOn {
			require.NoError(t, err)
		} else {
			assert.Error(t, err)
		}
	}
}

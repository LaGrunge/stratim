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

package woodpecker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientQueue(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/queue", r.URL.Path)
		fmt.Fprint(w, `{"now":"2026-12-25T10:06:00Z","paused":true,"running":1,"waiting":2,"after":0,"agents":1,"places":1,"places_free":[{"platform":"linux/amd64","free":3}],
			"waits":[{"repo":"acme/engine","pipeline_id":7,"pipeline":3,"workflows":[{"pid":1,"name":"mtr"},{"pid":2,"name":"unit"}],"first":true,"waiting":{"reason":"queue_paused","since":"2026-12-25T10:00:00Z","queued_at":"2026-12-25T09:00:00Z"}}],
			"after_others":[],"runs":[{"repo":"acme/engine","pipeline_id":6,"pipeline":2,"workflows":[{"pid":3,"name":"build","labels":["a=b"],"agent_id":4,"agent":"box"}]}]}`)
	}))
	defer ts.Close()

	told, err := NewClient(ts.URL, http.DefaultClient).Queue()
	require.NoError(t, err)
	assert.Equal(t, &QueueState{
		Now: time.Date(2026, 12, 25, 10, 6, 0, 0, time.UTC), Paused: true, Running: 1, Waiting: 2, Agents: 1, Places: 1, PlacesFree: []QueuePlaces{{"linux/amd64", 3}},
		Waits: []QueueWait{{
			QueueOf: QueueOf{"acme/engine", 7, 3}, Workflows: []QueueWorkflow{{1, "mtr"}, {2, "unit"}}, First: true,
			Waiting: &Waiting{Reason: "queue_paused", Since: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC), QueuedAt: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)},
		}},
		AfterOthers: []QueueWait{},
		Runs:        []QueueRun{{QueueOf{"acme/engine", 6, 2}, []QueueRunning{{QueueWorkflow{3, "build"}, []string{"a=b"}, 4, "box"}}}},
	}, told)
}

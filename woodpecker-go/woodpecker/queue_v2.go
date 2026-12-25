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
	"time"
)

const pathQueueV2 = "%s/api/v2/queue"

type (
	// QueueState is what the queue of the server holds: the twin of the server's
	// view.QueueView.
	QueueState struct {
		// Now is the time of the server, which the times of the rows are of.
		Now time.Time `json:"now,omitzero"`
		// Paused: an admin paused it, and nothing is handed out until it goes on.
		Paused bool `json:"paused"`
		// Running, Waiting and After are how many workflows run, wait for an agent or for
		// their limit, and wait for others of their pipeline. Those the rows leave out are
		// counted too.
		Running int `json:"running"`
		Waiting int `json:"waiting"`
		After   int `json:"after"`
		// Agents is how many agents are at work, Places how many workflows they take at
		// once, and PlacesFree how many more they would take now.
		Agents     int           `json:"agents"`
		Places     int           `json:"places"`
		PlacesFree []QueuePlaces `json:"places_free"`
		// Waits are in the order they are handed out, AfterOthers wait for others.
		Waits       []QueueWait `json:"waits"`
		AfterOthers []QueueWait `json:"after_others"`
		Runs        []QueueRun  `json:"runs"`
	}

	// QueuePlaces are the free places of the agents of a platform.
	QueuePlaces struct {
		Platform string `json:"platform"`
		Free     int    `json:"free"`
	}

	// QueueOf is the pipeline of a row. Its number is 0 if it was deleted.
	QueueOf struct {
		Repo       string `json:"repo"`
		PipelineID int64  `json:"pipeline_id"`
		Pipeline   int64  `json:"pipeline"`
	}

	// QueueWorkflow is a workflow of a row; its pid tells those of a matrix apart.
	QueueWorkflow struct {
		PID  int    `json:"pid"`
		Name string `json:"name"`
	}

	// QueueWait are the workflows of a pipeline that wait for the same.
	QueueWait struct {
		QueueOf
		Workflows []QueueWorkflow `json:"workflows"`
		Labels    []string        `json:"labels,omitempty"`
		// First: an admin put the pipeline first, and none after it.
		First bool `json:"first,omitempty"`
		// Waiting is why they do not start; nil if an agent takes them at once.
		Waiting *Waiting `json:"waiting,omitempty"`
	}

	// QueueRun are the workflows of a pipeline that run.
	QueueRun struct {
		QueueOf
		Workflows []QueueRunning `json:"workflows"`
	}

	// QueueRunning is a workflow that runs.
	QueueRunning struct {
		QueueWorkflow
		Labels  []string `json:"labels,omitempty"`
		AgentID int64    `json:"agent_id"`
		Agent   string   `json:"agent,omitempty"`
	}
)

// Queue tells what the queue holds, and why.
func (c *client) Queue() (*QueueState, error) {
	out := new(QueueState)
	return out, c.get(fmt.Sprintf(pathQueueV2, c.addr), out)
}

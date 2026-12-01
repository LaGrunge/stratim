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

package migration

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pipelineV032 struct {
	ID    int64  `xorm:"pk autoincr 'id'"`
	Event string `xorm:"'event'"`
	Ref   string `xorm:"'ref'"`
}

func (pipelineV032) TableName() string { return "pipelines" }

// TestAddPipelinePullRequest: the pipelines of pull requests get the
// numbers in their refs, of every forge; the others none; a second run
// changes nothing.
func TestAddPipelinePullRequest(t *testing.T) {
	engine, closeDB := testDB(t, true)
	defer closeDB()

	require.NoError(t, engine.Sync(new(pipelineV032)))
	_, err := engine.Insert(
		&pipelineV032{ID: 32001, Event: "pull_request", Ref: "refs/pull/7/head"},
		&pipelineV032{ID: 32002, Event: "pull_request", Ref: "refs/pull/8/merge"},
		&pipelineV032{ID: 32003, Event: "pull_request_closed", Ref: "refs/merge-requests/9/head"},
		&pipelineV032{ID: 32004, Event: "pull_request_metadata", Ref: "refs/pull-requests/10/from"},
		&pipelineV032{ID: 32005, Event: "push", Ref: "refs/heads/release-11"},
		&pipelineV032{ID: 32006, Event: "tag", Ref: "refs/tags/v12"},
		&pipelineV032{ID: 32007, Event: "pull_request", Ref: "refs/heads/odd"},
	)
	require.NoError(t, err)

	sess := engine.NewSession()
	defer sess.Close()
	require.NoError(t, addPipelinePullRequest.MigrateSession(sess))

	var got []struct {
		ID          int64  `xorm:"'id'"`
		PullRequest string `xorm:"'pull_request'"`
	}
	require.NoError(t, engine.Table("pipelines").Select("id, pull_request").Asc("id").Find(&got))
	byID := make(map[int64]string, len(got))
	for _, g := range got {
		byID[g.ID] = g.PullRequest
	}
	assert.Equal(t, map[int64]string{
		32001: "7", 32002: "8", 32003: "9", 32004: "10",
		32005: "", 32006: "", 32007: "",
	}, byID)

	n, err := fillPullRequests(sess)
	require.NoError(t, err)
	assert.Zero(t, n, "filled in already")
}

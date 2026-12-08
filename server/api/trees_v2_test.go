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

package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// readsSteps tells the statements that read the workflows or the steps.
func readsSteps(statements []string) []string {
	var found []string
	for _, sql := range statements {
		for _, table := range []string{"workflows", "steps"} {
			if strings.Contains(sql, "`"+table+"`") || strings.Contains(sql, " "+table+" ") || strings.Contains(sql, "\""+table+"\"") {
				found = append(found, sql)
				break
			}
		}
	}
	return found
}

// TestTreesV2EventID: once the board keeps a pipeline's tree, its summary,
// the list and its pull request read none of its steps; after an event of
// it, no view claims the event before it tells the change: an event_id at
// or past it comes with the step ended.
func TestTreesV2EventID(t *testing.T) {
	env := newEventsV2Env(t)
	env.withBoard(t)
	require.Eventually(t, func() bool { _, live := env.views.Board.Seen(); return live }, 5*time.Second, time.Millisecond)

	running := pullPipeline("11", "c9", model.StatusRunning)
	running.Started, running.Finished = time.Now().Unix(), 0
	p := env.makePipeline(t, env.mine, running, wf{"build", model.StatusRunning})
	tree, err := env.store.WorkflowGetTree(p)
	require.NoError(t, err)
	p.Workflows = tree
	env.hub.Observe(env.mine, p)

	summaryPath := fmt.Sprintf("/api/v2/pipelines/%d", p.ID)
	listPath := "/api/v2/pipelines?repo=me/mine"
	pullPath := "/api/v2/pulls/me/mine/11"
	first := fetchJSON[view.PipelineSummary](t, env, summaryPath)
	require.Len(t, first.Workflows, 1)
	assert.Equal(t, env.hub.Head(), first.EventID)
	fetchJSON[view.PipelinePage](t, env, listPath)
	fetchJSON[view.PullDetail](t, env, pullPath)

	queries := datastore.CountQueries(t, env.store)
	fetchJSON[view.PipelineSummary](t, env, summaryPath)
	fetchJSON[view.PipelinePage](t, env, listPath)
	fetchJSON[view.PullDetail](t, env, pullPath)
	assert.Empty(t, readsSteps(queries.Take()), "the trees are kept")

	// its step and workflow end: the store first, then the event
	step, w := tree[0].Children[0], tree[0]
	step.State, step.Finished = model.StatusSuccess, time.Now().Unix()
	require.NoError(t, env.store.StepUpdate(step))
	w.State, w.Finished = model.StatusSuccess, time.Now().Unix()
	require.NoError(t, env.store.WorkflowUpdate(w))
	before := env.hub.Head()
	env.hub.Observe(env.mine, p)
	ended := env.hub.Head()
	require.Greater(t, ended, before, "the end is an event")

	done := func(status string, eventID int64) bool {
		if eventID >= ended {
			assert.Equal(t, string(model.StatusSuccess), status, "an event_id at the end tells the end")
			return true
		}
		return false
	}
	require.Eventually(t, func() bool {
		s := fetchJSON[view.PipelineSummary](t, env, summaryPath)
		return done(s.Workflows[0].Status, s.EventID)
	}, 5*time.Second, 5*time.Millisecond, "the summary catches up")
	require.Eventually(t, func() bool {
		page := fetchJSON[view.PipelinePage](t, env, listPath)
		for _, v := range page.Items {
			if v.ID == p.ID {
				return done(stepsDone(v), page.EventID)
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "the list catches up")
	require.Eventually(t, func() bool {
		d := fetchJSON[view.PullDetail](t, env, pullPath)
		require.NotNil(t, d.Pull.Head)
		return done(stepsDone(*d.Pull.Head), d.EventID)
	}, 5*time.Second, 5*time.Millisecond, "the pull request catches up")
}

// stepsDone tells a pipeline's steps as success once all ended so, else as
// running.
func stepsDone(v view.PipelineView) string {
	if v.StepsTotal > 0 && v.StepsOK == v.StepsTotal {
		return string(model.StatusSuccess)
	}
	return string(model.StatusRunning)
}

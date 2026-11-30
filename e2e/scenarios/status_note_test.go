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
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
)

var noteWorkflow = []*forge_types.FileMeta{
	{Name: ".woodpecker/a.yaml", Data: []byte("skip_clone: true\nsteps:\n  - name: a\n    image: dummy\n    commands: [echo a]\n")},
}

const noShownNotes = "shows no status notes"

// TestStatusNoteOnAForgeThatShowsThem: a workflow's status note reaches a
// forge that says it shows notes; a changed note is sent again, the same
// note is not.
func TestStatusNoteOnAForgeThatShowsThem(t *testing.T) {
	env := setup.StartDescribedServer(t.Context(), t, noteWorkflow, forge.Capabilities{StatusDescriptionMax: 140})
	logged := setup.CaptureLog(t)
	w := runNoteWorkflow(t, env)
	before := len(env.Statuses.Described(w.ID))

	setNote(t, env, w, "3 tests failed since abc123")
	waitDescribed(t, env, w, before, "3 tests failed since abc123")
	setNote(t, env, w, "3 tests failed since abc123") // the same, marked again
	setNote(t, env, w, "4 tests failed since abc123")
	waitDescribed(t, env, w, before, "3 tests failed since abc123", "4 tests failed since abc123")
	env.Statuses.RequestedSettled(t, w.PipelineID)
	assert.Len(t, env.Statuses.Described(w.ID), before+2, "the same note not sent again")
	assert.NotContains(t, logged.String(), noShownNotes)
}

// TestStatusNoteOnAForgeWithoutCapabilities: the mock forge does not tell
// what it can do; a status note is left out with a warning, once, and its
// statuses go with the usual description.
func TestStatusNoteOnAForgeWithoutCapabilities(t *testing.T) {
	env := setup.StartServer(t.Context(), t, noteWorkflow)
	logged := setup.CaptureLog(t)
	w := runNoteWorkflow(t, env)
	before := len(env.Statuses.Described(w.ID))

	setNote(t, env, w, "3 tests failed since abc123")
	waitDescribed(t, env, w, before, "Pipeline was successful")
	setNote(t, env, w, "4 tests failed since abc123")
	waitDescribed(t, env, w, before, "Pipeline was successful", "Pipeline was successful")
	assert.Equal(t, 1, strings.Count(logged.String(), noShownNotes), "warned once: %s", logged)
	taken := env.Statuses.Taken(w.ID)
	assert.Equal(t, []model.StatusValue{model.StatusSuccess, model.StatusSuccess}, taken[before:], "the same status, again")
}

// runNoteWorkflow runs the one workflow to success and waits for the forge
// to take its status.
func runNoteWorkflow(t *testing.T, env *setup.ServerEnv) *model.Workflow {
	t.Helper()
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err, "create pipeline")
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusSuccess, 30*time.Second)
	workflows, err := env.Store.WorkflowGetTree(finished)
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	w := workflows[0]
	env.Statuses.WaitForLast(t, w.ID, model.StatusSuccess, 10*time.Second)
	env.Statuses.RequestedSettled(t, w.PipelineID)
	return w
}

// setNote gives the workflow a status note and marks it, as the server
// does when it changes a workflow.
func setNote(t *testing.T, env *setup.ServerEnv, w *model.Workflow, note string) {
	t.Helper()
	w.StatusNote = note
	require.NoError(t, env.Store.WorkflowUpdate(w))
	env.WorkflowEnd.Statuses.Workflow(w.PipelineID, w.ID)
}

// waitDescribed waits until the forge took, after the first before, as
// many statuses of the workflow as want, and checks their descriptions.
func waitDescribed(t *testing.T, env *setup.ServerEnv, w *model.Workflow, before int, want ...string) {
	t.Helper()
	ok := assert.Eventually(t, func() bool {
		return len(env.Statuses.Described(w.ID)) >= before+len(want)
	}, 10*time.Second, 10*time.Millisecond)
	got := env.Statuses.Described(w.ID)
	require.True(t, ok, "descriptions of workflow %d after the first %d: want %q, the forge took %q", w.ID, before, want, got)
	assert.Equal(t, want, got[before:before+len(want)])
}

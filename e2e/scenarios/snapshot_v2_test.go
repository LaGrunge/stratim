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
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// statuses are the statuses of a pipeline, its workflows and its steps, by
// "pipeline", "workflow <id>" and "step <id>".
type statuses map[string]string

func statusesOf(s *view.PipelineSummary) statuses {
	out := statuses{"pipeline": s.Status}
	for _, w := range s.Workflows {
		out[fmt.Sprintf("workflow %d", w.ID)] = w.Status
		for _, step := range w.Steps {
			out[fmt.Sprintf("step %d", step.ID)] = step.Status
		}
	}
	return out
}

// apply brings the statuses up to date with an event: each event tells the
// status of what it is about after it.
func (s statuses) apply(e events.Event) {
	switch {
	case e.StepID != 0:
		s[fmt.Sprintf("step %d", e.StepID)] = e.Status
	case e.WorkflowID != 0:
		s[fmt.Sprintf("workflow %d", e.WorkflowID)] = e.Status
	case e.Type == events.PipelineCreated, e.Type == events.PipelineBlocked, e.Type == events.PipelineApproved,
		e.Type == events.PipelineStarted, e.Type == events.PipelineFinished:
		s["pipeline"] = e.Status
	}
}

// TestSnapshotAndDeltas: a summary of a pipeline, brought up to date with
// the events after its event_id, ends as the summary of the pipeline that
// finished; with the summary taken before the pipeline started, while it
// runs, and on the scenarios of server/events: a success, a failure, and
// the synthetic pipeline with its ignored failure, parallel workflows and
// timeout.
func TestSnapshotAndDeltas(t *testing.T) {
	failing := []*forge_types.FileMeta{
		{Name: ".woodpecker/build.yaml", Data: []byte("skip_clone: true\nsteps:\n  - name: compile\n    image: dummy\n    commands: [echo ok]\n  - name: test\n    image: dummy\n    environment:\n      STEP_EXIT_CODE: \"1\"\n    commands: [exit 1]\n  - name: after\n    image: dummy\n    commands: [echo never]\n")},
		{Name: ".woodpecker/docs.yaml", Data: []byte("skip_clone: true\nsteps:\n  - name: docs\n    image: dummy\n    commands: [echo docs]\n")},
	}
	for _, tc := range []struct {
		name    string
		files   []*forge_types.FileMeta
		running bool // the summary taken once the pipeline runs
		want    model.StatusValue
	}{
		{name: "success", files: statusWorkflows, want: model.StatusSuccess},
		{name: "success running", files: statusWorkflows, running: true, want: model.StatusSuccess},
		{name: "failure", files: failing, want: model.StatusFailure},
		{name: "synthetic running", files: syntheticWorkflows(), running: true, want: model.StatusSuccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := setup.StartServer(t.Context(), t, tc.files)
			created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
			require.NoError(t, err)

			if !tc.running {
				final := snapshotThenDeltas(t, env, created.ID, model.StatusPending, func() {
					agent := setup.StartAgent(t, env.GRPCAddr, setup.WithCapacity(4))
					setup.WaitForAgentRegistered(t, env.Store, agent)
				})
				assert.Equal(t, string(tc.want), final.Status)
				return
			}
			// its steps end once the summary is taken and the events are followed
			hold := make(chan struct{})
			agent := setup.StartAgent(t, env.GRPCAddr, setup.WithCapacity(4), setup.WithHold(hold))
			setup.WaitForAgentRegistered(t, env.Store, agent)
			setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusRunning, 30*time.Second)
			final := snapshotThenDeltas(t, env, created.ID, model.StatusRunning, func() { close(hold) })
			assert.Equal(t, string(tc.want), final.Status)
		})
	}
}

// snapshotThenDeltas takes the summary of the pipeline, in the status at,
// follows the events after the summary's event, runs then, reads the events
// to the end of the pipeline, and checks the summary brought up to date by
// them is the final one.
func snapshotThenDeltas(t *testing.T, env *setup.ServerEnv, id int64, at model.StatusValue, then func()) *view.PipelineSummary {
	t.Helper()
	var snapshot view.PipelineSummary
	env.GetV2(t, fmt.Sprintf("pipelines/%d", id), &snapshot)
	require.Equal(t, string(at), snapshot.Status, "the summary is taken in time")
	got := statusesOf(&snapshot)

	stream := env.StreamEventsV2(t, fmt.Sprintf("pipeline_id=%d&min_severity=debug", id), strconv.FormatInt(snapshot.EventID, 10))
	then()
	deltas, _ := stream.Until(t, time.Minute, setup.PipelineFinishedEvent(id))
	for _, e := range deltas {
		got.apply(e)
	}

	var final view.PipelineSummary
	env.GetV2(t, fmt.Sprintf("pipelines/%d", id), &final)
	require.True(t, model.StatusValue(final.Status).IsDone(), "the pipeline finished: %s", final.Status)
	assert.Equal(t, statusesOf(&final), got, "the summary of event %d with %d events after it", snapshot.EventID, len(deltas))
	return &final
}

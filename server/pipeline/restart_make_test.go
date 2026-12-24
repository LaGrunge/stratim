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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/continuation"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// claiming is a store that keeps what restarts claim; before is called ahead of each,
// whose files are taken for there.
type claiming struct {
	store.Store
	before func(try int) error
	claims []*model.RestartClaim
}

func (c *claiming) CreateRestart(p *model.Pipeline, claim *model.RestartClaim) error {
	c.claims = append(c.claims, claim)
	if c.before != nil {
		if err := c.before(len(c.claims)); err != nil {
			return err
		}
	}
	made := *claim
	made.Outputs = nil
	return c.Store.CreateRestart(p, &made)
}

// make makes a restart that goes on from the steps that did not pass.
func (p *planned) make(t *testing.T, s store.Store, key string) (*madeRestart, error) {
	t.Helper()
	p.services(t)
	order, prepared := p.order(t)
	order.store, order.key = s, key
	return order.make(t.Context(), prepared)
}

// Pipelines made while a restart is planned do not touch it: it has its number before,
// and is planned once. A number is given once, though its pipeline was deleted.
func TestRestartHasItsNumber(t *testing.T) {
	p := newPlanned(t)
	s := &claiming{Store: p.store, before: func(int) error {
		for range 10 {
			if err := p.store.CreatePipeline(&model.Pipeline{RepoID: p.repo.ID, Event: model.EventPush}); err != nil {
				return err
			}
		}
		return nil
	}}
	made, err := p.make(t, s, "")
	require.NoError(t, err)
	assert.Len(t, s.claims, 1)
	assert.EqualValues(t, 2, made.pipeline.Number)
	assert.Equal(t, "2", made.tried.items.items[0].Config.Stages[0].Steps[0].Environment["CI_PIPELINE_NUMBER"])
	stored, err := p.store.GetPipeline(made.pipeline.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 2, stored.Number)
	assert.Equal(t, made.pipeline.Created, stored.Created)
	rows, err := p.store.WorkflowsByID(p.rows[0].ID, p.rows[1].ID)
	require.NoError(t, err)
	for _, row := range rows {
		assert.EqualValues(t, 2, row.SupersededBy)
	}

	p = newPlanned(t)
	s = &claiming{Store: p.store}
	made, err = p.make(t, s, "")
	require.NoError(t, err)
	require.NoError(t, p.store.DeletePipeline(made.pipeline))
	made, err = p.make(t, s, "")
	require.NoError(t, err)
	assert.EqualValues(t, 3, made.pipeline.Number)
}

// How long it takes is told by what it was made by, and kept.
func TestRestartKeepsItsEstimate(t *testing.T) {
	p := newPlanned(t)
	p.services(t)
	order, _ := p.order(t)
	var names []string
	order.estimate = func(plan *RestartPlan) int64 {
		for _, w := range plan.Workflows {
			names = append(names, w.Name)
		}
		return 90
	}
	prepared, err := order.prepare(t.Context())
	require.NoError(t, err)
	made, err := order.make(t.Context(), prepared)
	require.NoError(t, err)
	assert.Equal(t, []string{"pkg", "pkg"}, names)
	stored, err := p.store.GetPipeline(made.pipeline.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 90, stored.EstimateS)
}

// What the config warns of is kept with the restart, and told by its plan.
func TestRestartKeepsTheWarningsOfItsConfig(t *testing.T) {
	p := newPlanned(t)
	made, err := p.make(t, &claiming{Store: p.store}, "")
	require.NoError(t, err)
	stored, err := p.store.GetPipeline(made.pipeline.ID)
	require.NoError(t, err)
	require.NotEmpty(t, stored.Errors)
	for _, w := range stored.Errors {
		assert.True(t, w.IsWarning, w.Message)
	}
	assert.Equal(t, len(stored.Errors), made.told().ConfigWarnings)
	assert.Empty(t, made.told().Warnings)
}

// A plan counts what the config is warned of, and tells what is of a restart, once.
func TestPlanCountsTheWarningsOfItsConfig(t *testing.T) {
	config := "skip_clone: true\nsteps:\n  - {name: build, image: i, commands: [x], inputs: []}\n"
	for i := range 60 {
		config += fmt.Sprintf("  - {name: s%d, image: i, commands: [x]}\n", i)
	}
	p := newPlannedWith(t, func(*model.Workflow) {}, config, model.StatusFailure)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, plan.ConfigWarnings, 61)
	require.NotEmpty(t, plan.Warnings)
	for i, w := range plan.Warnings {
		assert.Contains(t, w, "puts")
		assert.NotContains(t, plan.Warnings[:i], w)
	}
}

// A canceled restart that got further is named by the plan, and goes on from there itself.
func TestPlanAfterACanceledRestart(t *testing.T) {
	const config = `
skip_clone: true
steps:
  - {name: build, image: i, commands: [x], inputs: []}
  - {name: smoke, image: i, commands: [x], inputs: []}
  - {name: test, image: i, commands: [x], inputs: []}
`
	p := newPlannedWith(t, func(*model.Workflow) {}, config, model.StatusSuccess, model.StatusFailure, model.StatusSkipped)
	made, err := p.make(t, &claiming{Store: p.store}, "")
	require.NoError(t, err)
	row := made.pipeline.Workflows[0]
	end := func(states ...model.StatusValue) {
		t.Helper()
		row.State = model.StatusKilled
		require.NoError(t, p.store.WorkflowUpdate(row))
		for i, state := range states {
			row.Children[i].State, row.Children[i].Started, row.Children[i].Finished = state, 200, 210
			require.NoError(t, p.store.StepUpdate(row.Children[i]))
		}
		made.pipeline.Status, made.pipeline.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "u"}
		require.NoError(t, p.store.UpdatePipeline(made.pipeline))
	}
	end(model.StatusKilled, model.StatusSkipped)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.Empty(t, plan.Warnings, "nothing passed there")

	end(model.StatusSuccess, model.StatusKilled)
	plan, err = p.plan(t, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"pkg from smoke · build passed · smoke failed · test not_run"}, toldPlan(plan))
	assert.Equal(t, []string{"#2, a restart of it, was canceled and got further: pkg/smoke passed there. Restart #2 instead, not to run that again"}, plan.Warnings)
	require.NotNil(t, plan.FurtherIn)
	assert.Equal(t, made.pipeline.ID, plan.FurtherIn.ID)
	assert.Nil(t, plan.PassedIn)

	p.pipeline = made.pipeline
	plan, err = p.plan(t, nil)
	require.NoError(t, err)
	assert.Equal(t, "test", plan.Workflows[0].From)
	assert.Empty(t, plan.Warnings)
}

// The files of a workflow taken over went since the plan: its key does not hold. A
// restart without one keeps why a step runs again and what a step will miss.
func TestRestartOfFilesThatWent(t *testing.T) {
	file := func(name, data string) *forge_types.FileMeta {
		return &forge_types.FileMeta{Name: ".woodpecker/" + name + ".yaml", Data: []byte(data)}
	}
	p := storePlanned(t, func(*model.Workflow) {}, `
skip_clone: true
depends_on: [lib]
steps:
  - {name: build, image: i, commands: [x], inputs: [], outputs: {own: out}}
  - {name: smoke, image: i, commands: [x], inputs: [build/own, {workflow: lib, step: build, output: packages}]}
`, file("lib", "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {packages: out}}]\n"))
	lib := p.passed(t, p.add(t, "lib", "", model.StatusSuccess))
	pkg := p.add(t, "pkg", "", model.StatusSuccess, model.StatusFailure)
	expires := time.Now().Add(time.Hour).Unix()
	for name, step := range map[string]*model.Step{"packages": lib.Children[0], "own": pkg.Children[0]} {
		require.NoError(t, p.store.OutputsDeclare([]*model.StepOutput{{
			PipelineID: p.pipeline.ID, StepID: step.ID, Attempt: 1, Name: name, State: model.OutputKept, Expires: expires,
		}}))
	}
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.Empty(t, plan.Workflows[0].Mind)

	went := &wentStore{Store: p.store, steps: []int64{lib.Children[0].ID}}
	_, err = p.make(t, &claiming{Store: went}, plan.Key)
	changed, ok := errors.AsType[*ErrPlanChanged](err)
	require.True(t, ok, err)
	require.Len(t, changed.Plan.Workflows[0].Mind, 1)
	assert.Equal(t, continuation.NoteFilesGone, changed.Plan.Workflows[0].Mind[0].Code)

	went.steps = append(went.steps, pkg.Children[0].ID)
	made, err := p.make(t, &claiming{Store: went}, "")
	require.NoError(t, err)
	rows, err := p.store.WorkflowGetTree(made.pipeline)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Restart.Again, 1)
	assert.Equal(t, []string{"build", "files_gone"}, []string{rows[0].Restart.Again[0].Step, rows[0].Restart.Again[0].Reason})
	require.Len(t, rows[0].Restart.Mind, 1)
	assert.Equal(t, []string{"smoke", "files_gone"}, []string{rows[0].Restart.Mind[0].Step, rows[0].Restart.Mind[0].Code})
}

// wentStore is a store in which the time of the files of the steps is over.
type wentStore struct {
	store.Store
	steps []int64
}

func (s *wentStore) OutputsOfStep(id int64) ([]*model.StepOutput, error) {
	outputs, err := s.Store.OutputsOfStep(id)
	for _, o := range outputs {
		if slices.Contains(s.steps, id) {
			o.Expires = 1
		}
	}
	return outputs, err
}

// Another restart was faster: this one is refused, and nothing of it is there.
func TestRestartAfterAnother(t *testing.T) {
	p := newPlanned(t)
	s := &claiming{Store: p.store, before: func(int) error {
		restartedBy(t, p.store, 9, p.rows[1])
		return nil
	}}
	_, err := p.make(t, s, "")
	require.ErrorIs(t, err, &ErrConflict{})
	count, err := p.store.GetPipelineCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count, "none is made: that asked for and one of another repo")
	rows, err := p.store.WorkflowsByID(p.rows[0].ID)
	require.NoError(t, err)
	assert.Zero(t, rows[p.rows[0].ID].SupersededBy)
}

// The files the steps to run start with are kept until these had time to start: of a
// step credited, now or before, and of a workflow taken over; of none that is not
// needed or made again. If some went meanwhile, the step that makes them runs.
func TestRestartKeepsWhatItNeeds(t *testing.T) {
	const ok = "skip_clone: true\nsteps: [{name: build, image: i, commands: [x], outputs: {files: out}}]\n"
	const lib = `
skip_clone: true
depends_on: [ok]
steps:
  - {name: build, image: i, commands: [x], outputs: {packages: out, spare: more}}
  - {name: smoke, image: i, commands: [x], inputs: [build/packages, {workflow: ok, step: build, output: files}]}
`
	p := newPlanned(t, &forge_types.FileMeta{Name: ".woodpecker/ok.yaml", Data: []byte(ok)}, &forge_types.FileMeta{Name: ".woodpecker/lib.yaml", Data: []byte(lib)})
	passed := p.add(t, "ok", "", model.StatusSuccess)
	p.passed(t, passed)
	built := p.add(t, "lib", "", model.StatusSuccess, model.StatusFailure).Children[0]
	expires := time.Now().Add(time.Hour).Unix()
	declare := func(step *model.Step, name string) *model.StepOutput {
		o := &model.StepOutput{PipelineID: p.pipeline.ID, StepID: step.ID, Attempt: 1, Name: name, State: model.OutputKept, Expires: expires}
		require.NoError(t, p.store.OutputsDeclare([]*model.StepOutput{o}))
		outputs, err := p.store.OutputsOfStep(step.ID)
		require.NoError(t, err)
		return model.OutputOf(outputs, name, 1)
	}
	packages := declare(built, "packages")
	declare(built, "spare")
	files := declare(passed.Children[0], "files")

	storetest.SetSettings(t, p.store, p.repo, model.TimeoutMinutes.Patch(50*60)) // minutes, more than a day
	s := &claiming{Store: p.store, before: func(try int) error {
		if try > 1 {
			return nil
		}
		return types.ErrOutputGone
	}}
	made, err := p.make(t, s, "")
	require.NoError(t, err)
	require.Len(t, s.claims, 2)
	for _, claim := range s.claims {
		assert.ElementsMatch(t, []int64{packages.ID, files.ID}, claim.Outputs)
		assert.InDelta(t, time.Now().Add(50*time.Hour).Unix(), claim.KeepUntil, 60)
	}
	for _, w := range made.tried.items.workflows {
		if w.Name == "lib" {
			require.Len(t, w.reusedSteps(), 1)
			assert.Equal(t, built.ID, w.reusedSteps()[0].StepID)
		}
	}
}

// The key of a plan holds as long as a restart does the same.
func TestRestartByTheKeyOfAPlan(t *testing.T) {
	p := newPlanned(t)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	again, err := p.planned(t, nil)
	require.NoError(t, err)
	assert.Equal(t, plan.Key, again.Key)
	wished, err := p.planned(t, StepWishes{"pkg(ARCH=amd64)/smoke"})
	require.NoError(t, err)
	assert.NotEqual(t, plan.Key, wished.Key)

	s := &claiming{Store: p.store}
	_, err = p.make(t, s, wished.Key)
	changed, ok := errors.AsType[*ErrPlanChanged](err)
	require.True(t, ok, err)
	assert.Equal(t, plan.Key, changed.Plan.Key)
	assert.Empty(t, s.claims)
	made, err := p.make(t, s, plan.Key)
	require.NoError(t, err)
	assert.EqualValues(t, 3, made.pipeline.Number)

	amd64 := made.tried.items.workflows[0]
	assert.Equal(t, &model.WorkflowRestart{FromStep: "test", Starts: []string{"test"}}, amd64.restart())
	require.Len(t, amd64.reusedSteps(), 2)
	for i, name := range []string{"build", "smoke"} {
		assert.Equal(t, name, amd64.reusedSteps()[i].Name)
		assert.Equal(t, p.rows[0].Children[i].ID, amd64.reusedSteps()[i].StepID)
		assert.EqualValues(t, 1, amd64.reusedSteps()[i].PipelineNumber)
	}
}

// One asked to run from the start is planned as others are: its plan has a key, and the
// workflow tells why every step runs.
func TestRestartFromStart(t *testing.T) {
	how := FailedRestart{FromStart: true, Run: StepWishes{"build"}}
	_, err := RestartFailed(t.Context(), nil, nil, nil, nil, how)
	require.ErrorIs(t, err, &ErrBadRequest{})
	_, err = PlanRestartFailed(t.Context(), nil, nil, nil, nil, how)
	require.ErrorIs(t, err, &ErrBadRequest{})

	p := newPlanned(t)
	p.services(t)
	turns, held := 0, false
	turn := func(context.Context) (func(), error) {
		require.False(t, held, "never waited for while it is had")
		turns++
		held = true
		return func() { held = false }, nil
	}
	plan, err := PlanRestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{FromStart: true, Turn: turn})
	require.NoError(t, err)
	assert.True(t, plan.FromStart)
	assert.Positive(t, turns)
	for _, w := range plan.Workflows {
		assert.Equal(t, continuation.WholeAsked, w.Whole.Code)
		assert.Empty(t, w.reusedSteps())
		assert.Equal(t, "asked", w.restart().WholeReason)
	}

	order, prepared := p.order(t)
	order.fromStart, order.key, order.turn = true, plan.Key, turn
	turns = 0
	_, err = order.make(t.Context(), prepared)
	require.NoError(t, err)
	assert.Positive(t, turns, "a restart waits for its turn as its plan does")
}

// A restart whose clone fails has what was credited to it all the same: the next goes on
// from the step it was to go on from. The first run credits nothing if its clone did.
func TestRestartAfterItsCloneFailed(t *testing.T) {
	plugin := server.Config.Pipeline.DefaultClonePlugin
	server.Config.Pipeline.DefaultClonePlugin = "clone"
	t.Cleanup(func() { server.Config.Pipeline.DefaultClonePlugin = plugin })
	const config = `
steps:
  - {name: build, image: i, commands: [x], inputs: []}
  - {name: smoke, image: i, commands: [x], inputs: []}
  - {name: test, image: i, commands: [x], inputs: []}
`
	run := func(clone model.StatusValue) func(*model.Workflow) {
		return func(w *model.Workflow) {
			w.Children = append(w.Children, &model.Step{
				PipelineID: w.PipelineID, PID: w.PID + 50, PPID: w.PID, Name: "clone", UUID: fmt.Sprint(w.PID, "clone"),
				Type: model.StepTypeClone, State: clone, Started: 90, Finished: 95,
			})
		}
	}
	for name, started := range map[string]bool{"its clone failed": true, "stopped before an agent had it": false} {
		t.Run(name, func(t *testing.T) {
			p := newPlannedWith(t, run(model.StatusSuccess), config, model.StatusSuccess, model.StatusSuccess, model.StatusFailure)
			s := &claiming{Store: p.store}
			made, err := p.make(t, s, "")
			require.NoError(t, err)
			first := made.tried.items.workflows[0].reusedSteps()
			require.Len(t, first, 2)

			row := made.pipeline.Workflows[0]
			row.State = model.StatusKilled
			if started {
				row.State = model.StatusFailure
				require.NoError(t, p.store.TaskInsert(&model.Task{ID: fmt.Sprint(row.ID), PipelineID: made.pipeline.ID, RepoID: p.repo.ID}))
				won, err := p.store.WorkflowHandOut(row.ID, 1, 1, false)
				require.NoError(t, err)
				require.True(t, won)
			}
			require.NoError(t, p.store.WorkflowUpdate(row))
			for _, step := range row.Children {
				step.State = model.StatusSkipped
				if started && step.Name == "clone" {
					step.State, step.Started, step.Finished = model.StatusFailure, 200, 210
				}
				require.NoError(t, p.store.StepUpdate(step))
			}
			made.pipeline.Status = model.StatusFailure
			require.NoError(t, p.store.UpdatePipeline(made.pipeline))
			again, err := p.make(t, s, "")
			require.NoError(t, err)
			assert.Equal(t, first, again.tried.items.workflows[0].reusedSteps())
			assert.Equal(t, "test", again.tried.items.workflows[0].From)
		})
	}

	p := newPlannedWith(t, run(model.StatusFailure), config, model.StatusSkipped, model.StatusSkipped, model.StatusSkipped)
	plan, err := p.plan(t, nil)
	require.NoError(t, err)
	assert.Equal(t, continuation.WholeClone, plan.Workflows[0].Whole.Code)

	// nor if a step ran after it that runs after failures too, and passed without the code
	always := strings.Replace(config, "name: build,", "name: build, when: {status: [success, failure]},", 1)
	p = newPlannedWith(t, run(model.StatusFailure), always, model.StatusSuccess, model.StatusSkipped, model.StatusSkipped)
	plan, err = p.plan(t, nil)
	require.NoError(t, err)
	assert.Equal(t, continuation.WholeClone, plan.Workflows[0].Whole.Code)
	assert.Empty(t, plan.Workflows[0].reusedSteps())
}

// A restart that passed is told by the plan of the next one, whose key is another: the
// one had before does not run it all once more.
func TestPlanAfterARestartThatPassed(t *testing.T) {
	p := newPlanned(t)
	before, err := p.plan(t, nil)
	require.NoError(t, err)
	made, err := p.make(t, &claiming{Store: p.store}, before.Key)
	require.NoError(t, err)
	for _, w := range made.pipeline.Workflows {
		w.State = model.StatusSuccess
		require.NoError(t, p.store.WorkflowUpdate(w))
	}
	made.pipeline.Status = model.StatusSuccess
	require.NoError(t, p.store.UpdatePipeline(made.pipeline))

	after, err := p.planned(t, nil)
	require.NoError(t, err)
	assert.Equal(t, p.pipeline.ID, after.From.ID)
	assert.NotEqual(t, before.Key, after.Key)
	assert.Equal(t, "its failed workflows passed in #2 already", after.Warnings[0])
	require.NotNil(t, after.PassedIn)
	assert.Equal(t, made.pipeline.ID, after.PassedIn.ID)
	assert.Len(t, after.Warnings, 1)
	_, err = p.make(t, &claiming{Store: p.store}, before.Key)
	_, ok := errors.AsType[*ErrPlanChanged](err)
	assert.True(t, ok, err)
}

// What a restart keeps with a workflow: the step its when left out is known to the next
// one, and a step that passed and is asked for is told.
func TestRestartKeepsHowItGoesOn(t *testing.T) {
	const config = `
skip_clone: true
steps:
  - {name: build, image: i, commands: [x], inputs: []}
  - {name: smoke, image: i, commands: [x], inputs: [], when: {status: failure}}
  - {name: test, image: i, commands: [x], inputs: []}
`
	p := newPlannedWith(t, func(*model.Workflow) {}, config, model.StatusSuccess, model.StatusSkipped, model.StatusFailure)
	made, err := p.make(t, &claiming{Store: p.store}, "")
	require.NoError(t, err)
	var kept []string
	for _, step := range made.pipeline.Workflows[0].ReusedSteps {
		kept = append(kept, fmt.Sprint(step.Name, " ", step.State, " ", step.Stage))
	}
	assert.Equal(t, []string{"build success 0", "smoke skipped 1"}, kept)
	rows, err := p.store.WorkflowGetTree(made.pipeline)
	require.NoError(t, err)
	require.Len(t, rows[0].ReusedSteps, 2)
	assert.Equal(t, []int{0, 1}, []int{rows[0].ReusedSteps[0].Stage, rows[0].ReusedSteps[1].Stage}, "as it is stored")

	p = newPlannedWith(t, func(*model.Workflow) {}, config, model.StatusSuccess, model.StatusSkipped, model.StatusFailure)
	plan, err := p.plan(t, StepWishes{"build"})
	require.NoError(t, err)
	r := plan.Workflows[0].restart()
	assert.Equal(t, "test", r.FromStep)
	assert.Equal(t, []model.StepAgain{{Step: "build", Reason: "asked", Why: "this request runs it"}}, r.Again)
}

// A restart whose request made one in another server meanwhile tells that, for its key to
// find it.
func TestRestartOfARequestMade(t *testing.T) {
	p := newPlanned(t)
	p.pipeline.Request = &model.RequestKey{Hash: "a", Fingerprint: "f", Created: 5}
	s := &claiming{Store: p.store, before: func(int) error {
		return p.store.CreatePipeline(&model.Pipeline{RepoID: p.repo.ID, Request: &model.RequestKey{Hash: "a", Fingerprint: "f", Created: 5}})
	}}
	_, err := p.make(t, s, "")
	require.ErrorIs(t, err, types.ErrRequestMade)
	assert.Len(t, s.claims, 1)
}

// What nobody approved has no plan, so no key of one holds; without a key all of it is
// restarted, and waits for the approval.
func TestRestartOfOneNobodyApproved(t *testing.T) {
	p := newPlanned(t)
	p.pipeline.Status, p.pipeline.Approval = model.StatusDeclined, &model.PipelineApproval{RequiredFor: model.RequireApprovalAllEvents}
	require.NoError(t, p.store.UpdatePipeline(p.pipeline))
	p.services(t)
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	withScheduler(t, sched)
	_, err := RestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{PlanKey: "x"})
	require.ErrorIs(t, err, &ErrConflict{})
	made, err := RestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{})
	require.NoError(t, err)
	assert.Equal(t, model.StatusBlocked, made.Status)
	workflows, err := p.store.WorkflowGetTree(made)
	require.NoError(t, err)
	require.Len(t, workflows, 2)
	for _, w := range workflows {
		assert.Empty(t, w.ReusedSteps)
		assert.Len(t, w.Children, 4)
	}
}

// atOrg is a store that does something as the org is read, for the tasks of a pipeline
// stored, and fails.
type atOrg struct {
	store.Store
	do func()
}

func (s atOrg) OrgGet(int64) (*model.Org, error) {
	s.do()
	return nil, errors.New("no room")
}

// sweeper runs the sweep of the pipelines that did not reach the queue.
func (p *planned) sweeper(t *testing.T) func() {
	t.Helper()
	p.services(t)
	sched := scheduler_mocks.NewMockScheduler(t)
	sched.EXPECT().CancelWorkflows(mock.Anything, mock.Anything, false).Return(nil, nil).Maybe()
	sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	withScheduler(t, sched)
	end := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Statuses: &recordedStatuses{}, Jobs: &recordedJobs{}}
	var sweep unstartedSweep
	return func() {
		for range 2 {
			require.NoError(t, sweep.run(t.Context(), end))
		}
	}
}

// A restart on its way to the queue is not swept. If it does not get there, what it
// restarts can be restarted as before.
func TestRestartIsNotSweptAsItStarts(t *testing.T) {
	p := newPlanned(t)
	sweep := p.sweeper(t)
	swept := 0
	s := atOrg{p.store, func() {
		sweep()
		swept++
		made, err := p.store.GetPipelineNumber(p.repo, 2)
		require.NoError(t, err)
		assert.Equal(t, model.StatusPending, made.Status)
		_, _, err = claimRestartSource(p.store, p.repo, made)
		require.ErrorIs(t, err, &ErrConflict{}, "nor restarted before it is queued")
	}}
	told, err := RestartFailed(t.Context(), s, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{})
	require.NoError(t, err, "it is made, and ended")
	assert.Equal(t, model.StatusError, told.Status)
	assert.Equal(t, 1, swept)
	made, err := p.store.GetPipelineNumber(p.repo, 2)
	require.NoError(t, err)
	assert.Equal(t, model.StatusError, made.Status)
	rows, err := p.store.WorkflowsByID(p.rows[0].ID)
	require.NoError(t, err)
	assert.Zero(t, rows[p.rows[0].ID].SupersededBy)
}

// A push that started while a restart of older code was planned replaces it, as if it had
// come after: it found nothing to cancel, as the restart was not stored.
func TestRestartReplacedWhileItIsPlanned(t *testing.T) {
	p := newPlanned(t)
	p.sweeper(t) // its services
	storetest.SetSettings(t, p.store, p.repo, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventPush}))
	storetest.SetSettings(t, p.store, p.repo, model.CancelPreviousMain.Patch(true))
	var push *model.Pipeline
	s := &claiming{Store: p.store, before: func(int) error {
		push = &model.Pipeline{RepoID: p.repo.ID, Event: model.EventPush, Branch: p.pipeline.Branch, Commit: "newer", Status: model.StatusRunning}
		return p.store.CreatePipeline(push)
	}}
	end := WorkflowEnd{Store: p.store, Publisher: &recordedEvents{}, Statuses: &recordedStatuses{}, Jobs: &recordedJobs{}}
	made, err := RestartFailed(InjectWorkflowEnd(t.Context(), end), s, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{})
	require.NoError(t, err)
	assert.Less(t, made.Number, push.Number)
	assert.Equal(t, model.StatusCanceled, made.Status)
	require.NotNil(t, made.CancelInfo)
	assert.Equal(t, push.Number, made.CancelInfo.SupersededBy)

	again := *made
	again.Status, again.CancelInfo = model.StatusPending, nil
	require.NoError(t, p.store.UpdatePipeline(&again))
	is, err := settingsOf(p.store, p.repo)
	require.NoError(t, err)
	for name, change := range map[string]func(*model.Pipeline){
		"it waits for its approval, and cancels then": func(p *model.Pipeline) { p.Status = model.StatusBlocked },
		"it ended":          func(p *model.Pipeline) { p.Status = model.StatusSuccess },
		"of another branch": func(p *model.Pipeline) { p.Branch = "other" },
	} {
		now := *push
		change(&now)
		require.NoError(t, p.store.UpdatePipeline(&now))
		by, err := replacedBy(p.store, p.repo, is, &again)
		require.NoError(t, err)
		assert.Nil(t, by, name)
	}
}

// One the server stopped with before it was queued ends. The next restart, of the first
// or of that, goes on from the step it was to go on from.
func TestRestartOfOneNotStarted(t *testing.T) {
	p := newPlanned(t)
	sweep := p.sweeper(t)
	s := &claiming{Store: p.store}
	left, err := p.make(t, s, "")
	require.NoError(t, err)
	configs, err := p.store.ConfigsForPipeline(left.pipeline.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, configs)
	first := left.tried.items.workflows[0].reusedSteps()
	require.Len(t, first, 2)

	sweep()
	ended, err := p.store.GetPipeline(left.pipeline.ID)
	require.NoError(t, err)
	require.Equal(t, model.StatusError, ended.Status)
	for number, asked := range []*model.Pipeline{p.pipeline, ended} { // each is one more restart of the first
		restart := *p
		restart.pipeline = asked
		if number > 0 {
			undone, err := p.store.GetPipelineNumber(p.repo, 3)
			require.NoError(t, err)
			require.NoError(t, p.store.WorkflowsSupersedeUndo(map[int64]int64{p.rows[0].ID: 2, p.rows[1].ID: 2}, 3))
			require.NoError(t, p.store.DeletePipeline(undone))
		}
		made, err := restart.make(t, s, "")
		require.NoError(t, err)
		again := made.tried.items.workflows[0]
		assert.Equal(t, &model.WorkflowRestart{FromStep: "test", Starts: []string{"test"}}, again.restart())
		assert.Equal(t, first, again.reusedSteps(), "the steps of the first run")
	}
}

// The clone of a workflow that goes on is held to the commit of its credited steps, and no
// failure of it is ignored.
func TestRestartHoldsItsClone(t *testing.T) {
	const config = `
clone: {git: {image: docker.io/woodpeckerci/plugin-git, failure: ignore}}
steps:
  - {name: build, image: i, commands: [x]}
  - {name: smoke, image: i, commands: [x], failure: ignore}
  - {name: test, image: i, commands: [x], inputs: []}
`
	cloned := func(w *model.Workflow) {
		w.Children = append(w.Children, &model.Step{
			PipelineID: w.PipelineID, PID: w.PID + 50, PPID: w.PID, Name: "git", UUID: fmt.Sprint(w.PID, "clone"),
			Type: model.StepTypeClone, State: model.StatusSuccess, Started: 90, Finished: 95,
		})
	}
	for _, whole := range []bool{false, true} {
		commit, failure := strings.Repeat("a", 40), model.FailureFail
		p := newPlannedWith(t, func(w *model.Workflow) {
			cloned(w)
			if whole {
				w.BuiltCommit, commit, failure = model.BuiltCommitUnknown, "", model.FailureIgnore
			}
		}, config, model.StatusSuccess, model.StatusSuccess, model.StatusFailure)
		made, err := p.make(t, &claiming{Store: p.store}, "")
		require.NoError(t, err)
		clone := made.tried.items.items[0].Config.Stages[0].Steps[0]
		assert.Equal(t, []string{"git", commit, failure}, []string{clone.Name, clone.WantCommit, clone.Failure})
		row := made.pipeline.Workflows[0].Children[0]
		assert.Equal(t, []string{"git", failure}, []string{row.Name, row.Failure}, "stored as well")
	}
}

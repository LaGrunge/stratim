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

// Package stats counts what the pipelines took, by UTC days: each once, by a
// background job when it ended whole. What was missed is looked for now and
// then, and the last weeks before the first start are counted once, by the
// same count.
package datastore

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain/worker"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

// slowLogs are the logs of the store, of which the next read once slow tells
// that it has its lines, and waits to go on.
type slowLogs struct {
	service_log.Service
	slow       atomic.Bool
	read, goOn chan struct{}
}

func (l *slowLogs) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	err := l.Service.LogStreamFrom(ctx, step, from, fn)
	if l.slow.CompareAndSwap(true, false) {
		l.read <- struct{}{}
		<-l.goOn
	}
	return err
}

// failedWithLogs is a pipeline of three steps that failed, each with its log.
func failedWithLogs(t *testing.T, s *storage, repo *model.Repo) (*model.Pipeline, []*model.Step) {
	t.Helper()
	p := &model.Pipeline{RepoID: repo.ID, Status: model.StatusFailure}
	require.NoError(t, s.CreatePipeline(p))
	w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "build", State: model.StatusFailure}
	for i := range 3 {
		w.Children = append(w.Children, &model.Step{PipelineID: p.ID, PPID: 1, PID: 2 + i, UUID: fmt.Sprint(p.ID, i), Name: "test", State: model.StatusFailure, ExitCode: 1})
	}
	require.NoError(t, s.WorkflowsCreate([]*model.Workflow{w}))
	for _, step := range w.Children {
		var lines []*model.LogEntry
		for n, text := range []string{"[ RUN      ] A.B", "/src/t.cc:12: Failure", "Expected equality", "[  FAILED  ] A.B (1 ms)"} {
			lines = append(lines, &model.LogEntry{StepID: step.ID, Line: n, Data: []byte(text)})
		}
		require.NoError(t, s.LogAppend(t.Context(), step, lines))
	}
	return p, w.Children
}

// deletedLogs are the steps whose causes keep no lines; each keeps its title.
func deletedLogs(t *testing.T, s *storage, steps []*model.Step) []bool {
	t.Helper()
	var without []bool
	for _, step := range steps {
		causes, err := s.StepCausesOf([]int64{step.ID}, true)
		require.NoError(t, err)
		require.NotNil(t, causes[step.ID])
		assert.Equal(t, "gtest", causes[step.ID].Kind)
		assert.Contains(t, causes[step.ID].Title, "A.B failed")
		without = append(without, len(causes[step.ID].Excerpt) == 0)
	}
	return without
}

// Deleting a log clears the lines kept from it, those of a step or of all of
// its pipeline, and none comes back by a cause that was being found then.
func TestDeletedLogKeepsNoLines(t *testing.T) {
	s := statsServers(t, new(model.Step), new(model.StepCause), new(model.StepGroups), new(model.LogEntry), new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput))[0]
	gin.SetMode(gin.TestMode)
	original := server.Config.Services.LogStore
	t.Cleanup(func() { server.Config.Services.LogStore = original })

	logs := &slowLogs{Service: s, read: make(chan struct{}), goOn: make(chan struct{})}
	explainer := explain.New(logs, explain.Options{})
	server.Config.Services.LogStore = explain.ForgetDeleted(logs, explainer, s)
	hub := events.NewHub(events.Options{})
	worker.New(hub, explainer, s, worker.Options{}).Start(t.Context())
	sub, _ := hub.Subscribe(events.Filter{Types: []events.Type{events.StepExplained}}, events.Cursor{})
	t.Cleanup(sub.Close)
	failed := func(step *model.Step) {
		hub.Append(events.Event{Type: events.StepFailed, Severity: events.Error, RepoID: 1, PipelineID: step.PipelineID, StepID: step.ID, Status: "failure"})
	}
	explained := func() {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := sub.Next(ctx)
		require.NoError(t, err)
	}
	remove := func(handler gin.HandlerFunc, p *model.Pipeline, step *model.Step) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Set("store", s)
		c.Set("pipeline", p)
		c.Set("step", step)
		handler(c)
		require.Equal(t, http.StatusNoContent, c.Writer.Status())
	}

	repo := newStatsRepo(t, s, "r")
	p, steps := failedWithLogs(t, s, repo)
	other, others := failedWithLogs(t, s, repo)
	for _, step := range append(append([]*model.Step(nil), steps...), others...) {
		failed(step)
		explained()
	}
	assert.Equal(t, []bool{false, false, false}, deletedLogs(t, s, steps))

	remove(api.DeleteStepLogs, p, steps[0])
	assert.Equal(t, []bool{true, false, false}, deletedLogs(t, s, steps), "of the step alone")
	remove(api.DeletePipelineLogs, p, nil)
	assert.Equal(t, []bool{true, true, true}, deletedLogs(t, s, steps))
	assert.Equal(t, []bool{false, false, false}, deletedLogs(t, s, others), "of the pipeline alone")
	assert.NotZero(t, other.ID)

	// deleted once the lines were read, before the cause is kept
	p, steps = failedWithLogs(t, s, repo)
	logs.slow.Store(true)
	failed(steps[0])
	<-logs.read
	remove(api.DeletePipelineLogs, p, nil)
	logs.goOn <- struct{}{}
	explained()
	assert.Equal(t, []bool{true}, deletedLogs(t, s, steps[:1]))
}

// When a log was deleted by its age is kept for the attempt it is of, and by no
// write of the step.
func TestStepLogForgetExpired(t *testing.T) {
	env := newOutputEnv(t)
	require.NoError(t, env.engine.Sync(new(model.Task)))
	id := env.step.ID
	load := func() *model.Step {
		t.Helper()
		step, err := env.StepLoad(env.step.PipelineID, id)
		require.NoError(t, err)
		return step
	}
	_, err := env.engine.Insert(&model.StepCause{StepID: id, PipelineID: env.step.PipelineID, Kind: "k", Title: "t", Excerpt: []model.CauseLine{{N: 1, Text: "a line"}}})
	require.NoError(t, err)
	require.NoError(t, env.StepLogForget(t.Context(), &model.Step{ID: id, Attempt: 2, LogExpired: 7000, LogKeptDays: 90}))
	assert.False(t, load().LogDeleted, "it is of another attempt")
	assert.Zero(t, load().LogExpired)
	assert.Zero(t, load().LogKeptDays)
	causes, err := env.StepCausesOf([]int64{id}, true)
	require.NoError(t, err)
	assert.Len(t, causes[id].Excerpt, 1)

	before := load()
	require.NoError(t, env.StepLogForget(t.Context(), &model.Step{ID: id, Attempt: 1, LogExpired: 7000, LogKeptDays: 90}))
	require.NoError(t, env.StepUpdate(before))
	assert.True(t, load().LogDeleted)
	assert.EqualValues(t, 7000, load().LogExpired)
	assert.Equal(t, 90, load().LogKeptDays)
	causes, err = env.StepCausesOf([]int64{id}, true)
	require.NoError(t, err)
	assert.Empty(t, causes[id].Excerpt)
	require.NoError(t, env.StepLogForget(t.Context(), &model.Step{ID: 1 << 40, Attempt: 1}), "the step is gone")

	workflow := new(model.Workflow)
	_, err = env.engine.Where("pipeline_id = ?", env.step.PipelineID).Get(workflow)
	require.NoError(t, err)
	_, err = env.WorkflowAttemptEnd(workflow.ID, max(workflow.Attempt, 1), model.AttemptAgentLost)
	require.NoError(t, err)
	require.Equal(t, 2, load().Attempt)
	assert.False(t, load().LogDeleted, "the next attempt has a log of its own")
	assert.Zero(t, load().LogExpired)
	assert.Zero(t, load().LogKeptDays)
}

// A log deleted by a server as another keeps the cause: whichever is first, no
// line is left; nor does a write of the step as it was read before bring them
// back.
func TestStepLogForgetConcurrent(t *testing.T) {
	servers := statsServers(t, new(model.Step), new(model.StepCause), new(model.StepGroups))
	const count = 60
	for id := int64(1); id <= count; id++ {
		_, err := servers[0].engine.Insert(&model.Step{ID: id, PipelineID: 1, PPID: 1, PID: int(id), UUID: fmt.Sprint(id)})
		require.NoError(t, err)
	}
	cause := func(id int64) *model.StepCause {
		return &model.StepCause{StepID: id, PipelineID: 1, Kind: "k", Title: "t", Excerpt: []model.CauseLine{{N: 1, Text: "a line"}}}
	}
	for id := int64(1); id <= count; id++ {
		if id%2 == 0 { // one it had already
			require.NoError(t, errOf(servers[1].StepCauseSave(t.Context(), 1, cause(id))))
		}
		var wg sync.WaitGroup
		wg.Go(func() { assert.NoError(t, errOf(servers[1].StepCauseSave(t.Context(), 1, cause(id)))) })
		wg.Go(func() { assert.NoError(t, servers[0].StepLogForget(t.Context(), &model.Step{ID: id, Attempt: 1})) })
		wg.Wait()
	}
	left := func() (lines int) {
		var causes []*model.StepCause
		require.NoError(t, servers[0].engine.Find(&causes))
		assert.Len(t, causes, count)
		for _, c := range causes {
			assert.Equal(t, "t", c.Title)
			lines += len(c.Excerpt)
		}
		return lines
	}
	assert.Zero(t, left())

	require.NoError(t, servers[0].StepUpdate(&model.Step{ID: 1, PipelineID: 1, PPID: 1, PID: 1, UUID: "1", State: model.StatusFailure}))
	given := cause(1)
	require.NoError(t, errOf(servers[1].StepCauseSave(t.Context(), 1, given)))
	assert.Zero(t, left())
	assert.Len(t, given.Excerpt, 1, "what is told of it is not changed")
}

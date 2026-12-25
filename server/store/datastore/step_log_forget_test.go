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
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
	s := statsServers(t, new(model.Step), new(model.StepCause), new(model.StepGroups), new(model.LogEntry), new(model.Repo), new(model.Pipeline), new(model.Workflow), new(model.StepTests), new(model.WorkflowAttempt), new(model.LogEntryRetried), new(model.TestResult), new(model.StepOutput), new(model.LogObject), new(model.StepInput), new(model.SettingsEntry), new(model.Job), new(model.PipelineConfig), new(model.RequestKey), new(model.ForgeStatus))[0]
	gin.SetMode(gin.TestMode)
	original, originalHub := server.Config.Services.LogStore, server.Config.Services.Events
	t.Cleanup(func() { server.Config.Services.LogStore, server.Config.Services.Events = original, originalHub })

	logs := &slowLogs{Service: s, read: make(chan struct{}), goOn: make(chan struct{})}
	explainer, hub := explain.New(logs, explain.Options{}), events.NewHub(events.Options{})
	server.Config.Services.LogStore = explain.ForgetDeleted(logs, explainer, s, hub)
	server.Config.Services.Events = hub
	worker.New(hub, explainer, s, worker.Options{}).Start(t.Context())
	sub, _ := hub.Subscribe(events.Filter{Types: []events.Type{events.StepExplained}}, events.Cursor{})
	t.Cleanup(sub.Close)
	failed := func(step *model.Step) {
		hub.Append(events.Event{Type: events.StepFailed, Severity: events.Error, RepoID: 1, PipelineID: step.PipelineID, StepID: step.ID, Status: "failure"})
	}
	explained := func() *events.Event {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		r, err := sub.Next(ctx)
		require.NoError(t, err)
		return &r.Event
	}
	// replayed are the steps whose cause the hub tells without its lines
	replayed := func(steps []*model.Step) (without []bool) {
		t.Helper()
		_, start := hub.Subscribe(events.Filter{Types: []events.Type{events.StepExplained}}, events.Cursor{Set: true, Oldest: true})
		for _, step := range steps {
			for _, r := range start.Replay {
				if r.Event.StepID == step.ID {
					without = append(without, len(r.Event.Cause.Excerpt) == 0)
				}
			}
		}
		return without
	}
	repo := newStatsRepo(t, s, "r")
	remove := func(handler gin.HandlerFunc, p *model.Pipeline, step *model.Step) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Set("store", s)
		c.Set("user", &model.User{ID: 1, Login: "ann"})
		c.Set("repo", repo)
		c.Set("pipeline", p)
		c.Set("step", step)
		handler(c)
		require.Equal(t, http.StatusNoContent, c.Writer.Status())
	}

	p, steps := failedWithLogs(t, s, repo)
	other, others := failedWithLogs(t, s, repo)
	for _, step := range append(append([]*model.Step(nil), steps...), others...) {
		failed(step)
		explained()
	}
	assert.Equal(t, []bool{false, false, false}, deletedLogs(t, s, steps))

	remove(api.DeleteStepLogs, p, steps[0])
	assert.Equal(t, []bool{true, false, false}, deletedLogs(t, s, steps), "of the step alone")
	assert.Equal(t, []bool{true, false, false}, replayed(steps))
	remove(api.DeletePipelineLogs, p, nil)
	assert.Equal(t, []bool{true, true, true}, deletedLogs(t, s, steps))
	assert.Equal(t, []bool{false, false, false}, deletedLogs(t, s, others), "of the pipeline alone")
	assert.Equal(t, []bool{true, true, true, false, false, false}, replayed(append(append([]*model.Step(nil), steps...), others...)))

	// with its pipeline
	remove(api.DeletePipeline, other, nil)
	assert.Equal(t, []bool{true, true, true}, replayed(others))

	// deleted once the lines were read, before the cause is kept
	p, steps = failedWithLogs(t, s, repo)
	logs.slow.Store(true)
	failed(steps[0])
	<-logs.read
	remove(api.DeletePipelineLogs, p, nil)
	logs.goOn <- struct{}{}
	assert.Empty(t, explained().Cause.Excerpt, "nor is one told")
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

// Who deleted a log is kept with it and in the journal, or neither is, for the attempt it is
// of, once, and by no write of the step.
func TestStepLogDeleted(t *testing.T) {
	env := newOutputEnv(t)
	require.NoError(t, env.engine.Sync(new(model.Task), new(model.SettingsEntry)))
	id := env.step.ID
	load := func() *model.Step {
		t.Helper()
		step, err := env.StepLoad(env.step.PipelineID, id)
		require.NoError(t, err)
		return step
	}
	journal := func() []*model.SettingsEntry {
		t.Helper()
		log, err := env.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: 5}, model.SettingsLogQuery{Keys: []string{model.SectionLogs}, Limit: 9})
		require.NoError(t, err)
		return log
	}
	del := func(login string, step *model.Step) error {
		return env.StepLogDeleted(t.Context(), step, 5, model.ChangedBy{UserID: 1, Login: login}, model.DeletedLogEntry(9, "build", step, 12))
	}
	_, err := env.engine.Insert(&model.StepCause{StepID: id, PipelineID: env.step.PipelineID, Kind: "k", Title: "t", Excerpt: []model.CauseLine{{N: 1, Text: "a line"}}},
		&model.StepGroups{StepID: id, PipelineID: env.step.PipelineID})
	require.NoError(t, err)

	step := load()
	step.State = model.StatusRunning
	require.NoError(t, env.StepUpdate(step))
	require.ErrorIs(t, del("ann", step), types.ErrStepRuns)
	step.State = model.StatusFailure
	require.NoError(t, env.StepUpdate(step))
	require.ErrorIs(t, del("ann", &model.Step{ID: id, Attempt: 2}), types.ErrStepRuns, "it is of another attempt")
	require.ErrorIs(t, del("ann", &model.Step{ID: 1 << 40, Attempt: 1}), types.ErrRecordNotExist)
	assert.False(t, load().LogDeleted)
	assert.Empty(t, journal())

	require.NoError(t, del("ann", step))
	require.NoError(t, del("bob", step), "the first is told")
	require.NoError(t, env.StepLogForget(t.Context(), step))
	require.NoError(t, env.StepUpdate(step), "as it was read before")
	is := load()
	assert.True(t, is.LogDeleted)
	assert.Equal(t, "ann", is.LogDeletedBy)
	assert.InDelta(t, time.Now().Unix(), is.LogDeletedAt, 60)
	for name, tt := range map[string]struct {
		since, after int64
		want         int
	}{
		"since then": {is.LogDeletedAt, 0, 1}, "before": {is.LogDeletedAt + 1, 0, 0}, "with an ID after it": {0, id, 0},
	} {
		found, err := env.StepsLogDeleted(t.Context(), tt.since, tt.after, 9)
		require.NoError(t, err)
		assert.Len(t, found, tt.want, name)
	}
	causes, err := env.StepCausesOf([]int64{id}, true)
	require.NoError(t, err)
	assert.Equal(t, "t", causes[id].Title)
	assert.Empty(t, causes[id].Excerpt)
	left, err := env.engine.Where("step_id = ?", id).Exist(new(model.StepGroups))
	require.NoError(t, err)
	assert.False(t, left)
	log := journal()
	require.Len(t, log, 1)
	assert.Equal(t, []any{"ann", "#9 " + step.Name, model.SettingsDeleted}, []any{log[0].Login, log[0].Name, log[0].Action})
	assert.JSONEq(t, fmt.Sprintf(`{"pipeline":9,"workflow":"build","step":%q,"lines":12}`, step.Name), log[0].Was)

	workflow := new(model.Workflow)
	_, err = env.engine.Where("pipeline_id = ?", env.step.PipelineID).Get(workflow)
	require.NoError(t, err)
	_, err = env.WorkflowAttemptEnd(workflow.ID, max(workflow.Attempt, 1), model.AttemptAgentLost)
	require.NoError(t, err)
	is = load()
	require.Equal(t, 2, is.Attempt)
	assert.False(t, is.LogDeleted, "the next attempt has a log of its own")
	assert.Equal(t, "ann", is.LogDeletedBy, "it tells of the attempt before")
	assert.Equal(t, 1, is.LogDeletedThrough)
	assert.Equal(t, []bool{true, false}, []bool{is.LogGone(1), is.LogGone(2)})
	found, err := env.StepsLogDeleted(t.Context(), 1, 0, 9)
	require.NoError(t, err)
	assert.Len(t, found, 1, "what is left of the attempt before is still to be deleted")
	require.ErrorIs(t, env.LogObjectCreate(t.Context(), &model.LogObject{StepID: id, Attempt: 1}), types.ErrLogDeleted)
	require.NoError(t, env.LogObjectCreate(t.Context(), &model.LogObject{StepID: id, Attempt: 2}))
	is.LogDeletedThrough = 0
	require.NoError(t, env.StepUpdate(is))
	assert.Equal(t, 1, load().LogDeletedThrough, "no write of the step changes it")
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
	assert.Empty(t, given.Excerpt, "who gave it is told so")
}

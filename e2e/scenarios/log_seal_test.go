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
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// logRead is the log of a step, read in each way people and agents do.
type logRead struct {
	download string
	entries  []*woodpecker.LogEntry
	windows  []*explain.Window
}

func readLog(t *testing.T, env *setup.ServerEnv, p *model.Pipeline, step *model.Step) logRead {
	t.Helper()
	var got logRead
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		fmt.Sprintf("%s/api/repos/%d/logs/%d/%d/download", env.APIURL(t), p.RepoID, p.Number, step.ID), nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	got.download = string(body)
	got.entries, err = env.OwnerClient(t).StepLogEntries(p.RepoID, p.Number, step.ID)
	require.NoError(t, err)
	for _, q := range []explain.WindowQuery{{From: 1, Lines: 50}, {From: 300, Lines: 50}, {From: -50, Lines: 50}} {
		window, err := env.LogWindows.Window(t.Context(), step, q)
		require.NoError(t, err)
		got.windows = append(got.windows, window)
	}
	return got
}

// waitSealed waits until the log is an object with the last line, and nothing of
// it is left where it was.
func waitSealed(t *testing.T, env *setup.ServerEnv, step *model.Step, last int) *model.LogObject {
	t.Helper()
	var object *model.LogObject
	require.Eventually(t, func() bool {
		var err error
		object, err = env.Store.LogObjectFind(t.Context(), step.ID, step.Attempt, false)
		require.NoError(t, err)
		left, err := env.KeptLogs.LogLastLine(t.Context(), step)
		require.NoError(t, err)
		return object != nil && object.LastLine == last && left < 0
	}, 40*time.Second, 50*time.Millisecond, "the log of step %s is not sealed up to line %d", step.Name, last)
	return object
}

// TestLogSealed: a log is read the same after it was sealed, also with lines
// that come later and with lines sent again.
func TestLogSealed(t *testing.T) {
	env := setup.StartSealingServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker.yaml", Data: []byte(`
skip_clone: true

steps:
  - name: test
    image: dummy
    environment:
      SLEEP: '2s'
      TICK: '3ms'
      STEP_EXIT_CODE: '1'
    commands:
      - echo testing
`)}})
	env.AllowOwner(t, true)
	agent := setup.StartAgent(t, env.GRPCAddr)
	setup.WaitForAgentRegistered(t, env.Store, agent)
	created, err := pipeline.Create(t.Context(), env.Store, env.Fixtures.Repo, env.DummyPipeline(model.EventPush))
	require.NoError(t, err)
	finished := setup.WaitForPipelineStatus(t, env.Store, created.ID, model.StatusFailure, time.Minute)
	step := setup.WaitForStep(t, env.Store, finished, "test")

	before := readLog(t, env, finished, step)
	last := before.entries[len(before.entries)-1].Line
	require.Greater(t, last, 400)
	object := waitSealed(t, env, step, last)
	assert.True(t, object.Failed)
	assert.Equal(t, env.Fixtures.Repo.ID, object.RepoID)
	assert.Equal(t, before, readLog(t, env, finished, step))

	line := func(n int) *model.LogEntry {
		return &model.LogEntry{StepID: step.ID, Line: n, Time: 9, Data: fmt.Appendf(nil, "late %d", n)}
	}
	env.LogLate(t, step, []*model.LogEntry{line(last - 1), line(last)})
	assert.Equal(t, before, readLog(t, env, finished, step), "lines sent again change nothing")
	env.LogLate(t, step, []*model.LogEntry{line(last), line(last + 1), line(last + 2)})
	late := readLog(t, env, finished, step)
	require.Len(t, late.entries, len(before.entries)+2)
	assert.Equal(t, before.entries, late.entries[:len(before.entries)])
	waitSealed(t, env, step, last+2)
	assert.Equal(t, late, readLog(t, env, finished, step))

	require.ErrorContains(t, env.OwnerClient(t).LogsPurge(finished.RepoID, finished.Number), "403", "who may push deletes no log")
	require.NoError(t, env.Store.PermUpsert(&model.Perm{
		UserID: env.Fixtures.Owner.ID, RepoID: finished.RepoID, Pull: true, Push: true, Admin: true, Synced: time.Now().Unix(),
	}))
	require.NoError(t, env.OwnerClient(t).LogsPurge(finished.RepoID, finished.Number))
	_, err = env.OwnerClient(t).StepLogEntries(finished.RepoID, finished.Number, step.ID)
	require.ErrorContains(t, err, "410: "+env.Fixtures.Owner.Login+" deleted the log on ")
	gone, err := env.Store.LogObjectFind(t.Context(), step.ID, step.Attempt, false)
	require.NoError(t, err)
	assert.Nil(t, gone)
}

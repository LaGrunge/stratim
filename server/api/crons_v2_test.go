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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cron_scheduler "go.woodpecker-ci.org/woodpecker/v3/server/cron"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// cron calls a route of the crons of the repo and reads its answer.
func (env *runEnv) cron(t *testing.T, method, path string, header http.Header, body, to any) (int, string) {
	t.Helper()
	status, answer := env.call(t, method, env.path("crons"+path), header, body)
	if to != nil && status < http.StatusMultipleChoices {
		require.NoError(t, json.Unmarshal(answer, to), string(answer))
	}
	return status, string(answer)
}

func (env *runEnv) previewCron(t *testing.T, req any) view.CronPreview {
	t.Helper()
	var p view.CronPreview
	status, body := env.cron(t, http.MethodPost, "/preview", userAuth(t, env.user), req, &p)
	require.Equal(t, http.StatusOK, status, body)
	return p
}

func (env *runEnv) seedCron(t *testing.T, c model.Cron) *model.Cron {
	t.Helper()
	c.RepoID, c.Timezone, c.Enabled = env.mine.ID, "UTC", true
	if c.Schedule == "" {
		c.Schedule = "@daily"
	}
	require.NoError(t, env.store.CronCreate(&c, model.ChangedBy{}))
	return &c
}

func TestCronsV2(t *testing.T) {
	env := newRunEnv(t)
	me := userAuth(t, env.user)

	var made view.CronView
	status, body := env.cron(t, http.MethodPost, "", me, map[string]any{
		"name": "nightly", "schedule": "0 3 * * *", "branch": "next", "workflow": ".woodpecker/build.yaml", "variables": map[string]string{"TIER": "full"},
	}, &made)
	require.Equal(t, http.StatusCreated, status, body)
	assert.NotEmpty(t, made.NextAt)
	want := made
	want.NextAt = ""
	assert.Equal(t, view.CronView{
		ID: made.ID, Name: "nightly", Enabled: true, Schedule: "0 3 * * *", Timezone: "UTC", Branch: "next", Workflow: "build",
		VariableNames: []string{"TIER"}, Variables: map[string]string{"TIER": "full"},
	}, want)

	one := fmt.Sprintf("/%d", made.ID)
	require.NoError(t, env.store.CronUpdate(env.mine, made.ID, model.ChangedBy{}, func(c *model.Cron) error {
		assert.Equal(t, env.user.ID, c.CreatorID)
		c.CreatorID = 0
		return nil
	}))
	patch := func(in map[string]any) view.CronView {
		t.Helper()
		var v view.CronView
		status, body := env.cron(t, http.MethodPatch, one, me, in, &v)
		require.Equal(t, http.StatusOK, status, body)
		stored, err := env.store.CronFind(env.mine, made.ID)
		require.NoError(t, err)
		assert.Equal(t, env.user.ID, stored.CreatorID)
		assert.Equal(t, []any{v.Name, v.Schedule, v.Branch, v.Workflow, v.Enabled}, []any{stored.Name, stored.Schedule, stored.Branch, stored.Workflow, stored.Enabled}, "stored")
		return v
	}
	assert.False(t, patch(map[string]any{"enabled": false}).Enabled)
	v := patch(map[string]any{"schedule": "0 4 * * *"})
	assert.False(t, v.Enabled, "what is not given stays")
	assert.Empty(t, v.NextAt)
	assert.Equal(t, "next", v.Branch)
	v = patch(map[string]any{"branch": "", "workflow": ""})
	assert.Empty(t, v.Branch, "the default branch again")
	assert.Empty(t, v.Workflow, "all workflows again")
	assert.Equal(t, map[string]string{"TIER": "full", "SAN": ""}, patch(map[string]any{"variables": map[string]any{"SAN": ""}}).Variables, "one not named stays")
	assert.Equal(t, []string{"SAN"}, patch(map[string]any{"variables": map[string]any{"TIER": nil, "GONE": nil}}).VariableNames)
	assert.Empty(t, patch(map[string]any{"variables": map[string]any{"SAN": nil}}).VariableNames)

	env.seedCron(t, model.Cron{Name: "other"})
	managed := env.seedCron(t, model.Cron{Name: "test/nightly", Workflow: "test", File: ".woodpecker/test.yaml", Managed: true})
	for _, tt := range []struct {
		name, method, path string
		body               any
		status             int
		want               string
	}{
		{"no name", http.MethodPost, "", map[string]any{"schedule": "@daily"}, http.StatusBadRequest, `"param":"name"`},
		{"a schedule that never comes", http.MethodPost, "", map[string]any{"name": "a", "schedule": "0 0 30 2 *"}, http.StatusBadRequest, `"param":"schedule"`},
		{"no such branch", http.MethodPatch, one, map[string]any{"branch": "gone"}, http.StatusBadRequest, `"param":"branch"`},
		{"a name taken", http.MethodPost, "", map[string]any{"name": "other", "schedule": "@daily"}, http.StatusConflict, "a cron other already"},
		{"renamed to one taken", http.MethodPatch, one, map[string]any{"name": "other"}, http.StatusConflict, "a cron other already"},
		{"a field misspelled", http.MethodPost, "", map[string]any{"name": "a", "schedule": "@daily", "time_zone": "Europe/Berlin"}, http.StatusBadRequest, `"param":"time_zone"`},
		{"a field misspelled in a preview", http.MethodPost, "/preview", map[string]any{"nam": "a"}, http.StatusBadRequest, `"param":"nam"`},
		{"too many variables", http.MethodPatch, one, map[string]any{"variables": map[string]string{"A": strings.Repeat("a", 1<<16)}}, http.StatusBadRequest, `"param":"variables"`},
		{"no such cron", http.MethodPatch, "/999", make(map[string]any), http.StatusNotFound, "not found"},
		{"no id", http.MethodPatch, "/x", make(map[string]any), http.StatusBadRequest, `"param":"cron_id"`},
		{"no body", http.MethodPost, "", nil, http.StatusBadRequest, `"param":"body"`},
		{"one of the config", http.MethodPatch, fmt.Sprintf("/%d", managed.ID), map[string]any{"workflow": ""}, http.StatusConflict, "comes from the config"},
		{"one of the config, deleted", http.MethodDelete, fmt.Sprintf("/%d", managed.ID), nil, http.StatusConflict, "comes from the config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, body := env.cron(t, tt.method, tt.path, me, tt.body, nil)
			assert.Equal(t, tt.status, status, body)
			assert.Contains(t, body, tt.want)
		})
	}
	status, body = env.cron(t, http.MethodPatch, fmt.Sprintf("/%d", managed.ID), me, map[string]any{"enabled": false}, nil)
	assert.Equal(t, http.StatusOK, status, body)

	t.Run("a branch that is gone keeps nothing else from a change", func(t *testing.T) {
		gone := env.seedCron(t, model.Cron{Name: "gone", Branch: "gone"})
		status, body := env.cron(t, http.MethodPatch, fmt.Sprintf("/%d", gone.ID), me, map[string]any{"branch": "gone", "enabled": false}, nil)
		assert.Equal(t, http.StatusOK, status, body)
	})

	status, body = env.cron(t, http.MethodDelete, one, me, nil, nil)
	assert.Equal(t, http.StatusNoContent, status, body)
	var list view.CronList
	status, _ = env.cron(t, http.MethodGet, "", me, nil, &list)
	assert.Equal(t, http.StatusOK, status)
	assert.True(t, list.CanChange)
	assert.Equal(t, "main", list.DefaultBranch)
	var names []string
	for _, c := range list.Items {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"gone", "other", "test/nightly"}, names)
	assert.Equal(t, ".woodpecker/test.yaml", list.Items[2].File)
	assert.Equal(t, "nightly", list.Items[2].Key)
	assert.Empty(t, list.Items[1].File)
}

// A bot token reads the crons, without the values of their variables, and
// changes none, whatever its scopes.
func TestCronsV2Access(t *testing.T) {
	env := newRunEnv(t)
	const value = "a-value-of-a-cron"
	env.configs["checked"] = "params: {SAN: {default: none, options: [none, asan]}}\nwhen: {event: cron}\n" + runSteps
	cron := env.seedCron(t, model.Cron{Name: "nightly", Variables: map[string]string{"SAN": value}})
	one := fmt.Sprintf("/%d", cron.ID)
	reads := env.createBot(t, BotTokenRequest{Name: "reads", Scopes: []model.BotScope{model.BotScopeRead}})
	restarts := env.createBot(t, BotTokenRequest{Name: "restarts", Scopes: []model.BotScope{model.BotScopeRead, model.BotScopeRestart}})

	var list view.CronList
	status, body := env.cron(t, http.MethodGet, "", botAuth(reads.Token), nil, &list)
	require.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, value)
	assert.Equal(t, []string{"SAN"}, list.Items[0].VariableNames)
	assert.Equal(t, "@daily", list.Items[0].Schedule)
	assert.False(t, list.CanChange)

	status, body = env.cron(t, http.MethodPost, "/preview", botAuth(reads.Token), map[string]any{"id": cron.ID}, nil)
	assert.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, value)
	assert.Contains(t, body, `"variables_hidden":true`)
	status, body = env.cron(t, http.MethodPost, "/preview", botAuth(reads.Token), map[string]any{"id": cron.ID, "variables": map[string]string{"SAN": "asan"}}, nil)
	assert.Equal(t, http.StatusOK, status, body)
	assert.NotContains(t, body, "variables_hidden", "it gave them itself")
	status, body = env.cron(t, http.MethodPost, "/preview", botAuth(reads.Token), map[string]any{"id": cron.ID, "variables": map[string]string{"TIER": "x"}}, nil)
	assert.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"variables_hidden":true`, "SAN stays, and is not told")
	status, body = env.cron(t, http.MethodPost, "/preview", userAuth(t, env.user), map[string]any{"id": cron.ID}, nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, value, "who may push is told what is wrong with it")
	assert.NotContains(t, body, "variables_hidden")

	for _, token := range []string{reads.Token, restarts.Token} {
		for _, call := range [][2]string{{http.MethodPost, ""}, {http.MethodPatch, one}, {http.MethodDelete, one}} {
			status, _ := env.cron(t, call[0], call[1], botAuth(token), map[string]any{"name": "x", "schedule": "@daily"}, nil)
			assert.Equal(t, http.StatusForbidden, status, "%s", call[0])
		}
	}
	status, _ = env.cron(t, http.MethodGet, "", nil, nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	env.perm(t, env.mine, true)
	require.NoError(t, env.store.PermUpsert(&model.Perm{UserID: env.user.ID, RepoID: env.mine.ID, Pull: true, Synced: time.Now().Unix()}))
	for _, call := range [][2]string{{http.MethodGet, ""}, {http.MethodPost, "/preview"}, {http.MethodPost, ""}, {http.MethodPatch, one}, {http.MethodDelete, one}} {
		status, body := env.cron(t, call[0], call[1], userAuth(t, env.user), make(map[string]any), nil)
		assert.Equal(t, http.StatusForbidden, status, "%s %s", call[0], call[1])
		assert.Contains(t, body, "push access")
	}
	status, _ = env.call(t, http.MethodGet, fmt.Sprintf("/api/v2/repos/%d/crons", env.theirs.ID), userAuth(t, env.user), nil)
	assert.Equal(t, http.StatusNotFound, status)
	left, err := env.store.CronFind(env.mine, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, "nightly", left.Name)
}

func TestPreviewCronV2(t *testing.T) {
	env := newRunEnv(t)
	env.configs = map[string]string{
		"build":   byHand + runSteps,
		"full":    byHand + "depends_on: [build]\nparams: {TIER: light}\n" + runSteps,
		"nightly": "when: {event: cron, cron: 'nightly*'}\n" + runSteps,
		"docs":    "steps: [{name: a, image: a, commands: [a]}, {name: b, image: a, commands: [a], when: {event: cron, cron: weekly}}]\n",
		"release": "when: {event: cron, branch: release}\n" + runSteps,
	}
	states := func(p view.CronPreview) map[string]string {
		got := make(map[string]string)
		for _, w := range p.Run.Workflows {
			got[w.Name] = w.State
			if w.Why != nil {
				got[w.Name] = w.Why.Kind
			}
		}
		return got
	}

	p := env.previewCron(t, map[string]any{"name": "nightly-1", "schedule": "30 2 * * *", "timezone": "Europe/Berlin"})
	assert.Empty(t, p.Problems)
	assert.Len(t, p.Next, 5)
	assert.Len(t, p.Skipped, 1, "the night the clocks go forward")
	assert.Len(t, p.Repeated, 1, "the night they are set back")
	assert.True(t, p.Run.Starts)
	assert.Equal(t, "main", p.Run.Branch)
	assert.Equal(t, map[string]string{"build": "event", "full": "event", "nightly": "runs", "docs": "runs", "release": "branch"}, states(p))
	assert.Equal(t, []view.CronNameUse{{Name: "weekly", Workflow: "docs", Steps: []string{"b"}}, {Name: "nightly*", Workflow: "nightly"}}, p.Names)

	p = env.previewCron(t, map[string]any{"name": "other", "schedule": "@daily"})
	assert.Equal(t, "cron", states(p)["nightly"])

	// one workflow and those it needs run, whatever their when says of the event
	p = env.previewCron(t, map[string]any{"name": "other", "schedule": "@daily", "workflow": "full"})
	assert.True(t, p.Run.Starts)
	assert.Equal(t, map[string]string{"build": "runs", "full": "runs", "nightly": "cron", "docs": "not_picked", "release": "branch"}, states(p))
	assert.Equal(t, []view.RunParam{{Name: "TIER", Default: "light", Workflows: []string{"full"}}}, p.Run.Params)

	p = env.previewCron(t, map[string]any{"name": "other", "schedule": "@daily", "workflow": "gone"})
	assert.False(t, p.Run.Starts)
	assert.Contains(t, p.Run.Errors[0].Message, "'gone' does not exist")
	assert.Equal(t, []view.CronProblem{{Field: "workflow", Message: "main has no workflow gone"}}, p.Problems, "it can be saved")

	// a cron that is there, changed
	cron := env.seedCron(t, model.Cron{Name: "weekly", Workflow: "full"})
	p = env.previewCron(t, map[string]any{"id": cron.ID})
	assert.Equal(t, "runs", states(p)["full"])
	p = env.previewCron(t, map[string]any{"id": cron.ID, "workflow": "", "branch": "next"})
	assert.Equal(t, "event", states(p)["full"])
	assert.Equal(t, "next", p.Run.Branch)

	// what is wrong is told with what is not
	fields := func(p view.CronPreview) string {
		var f []string
		for _, problem := range p.Problems {
			if !problem.Blocks {
				problem.Field += "?"
			}
			f = append(f, problem.Field)
		}
		return strings.Join(f, " ")
	}
	p = env.previewCron(t, map[string]any{"name": "", "schedule": "often"})
	assert.Equal(t, "name schedule", fields(p))
	assert.Empty(t, p.Next)
	assert.NotNil(t, p.Run)
	p = env.previewCron(t, map[string]any{"name": "weekly", "schedule": "@daily", "branch": "gone"})
	assert.Equal(t, "name branch", fields(p))
	assert.Len(t, p.Next, 5)
	assert.Nil(t, p.Run)

	// a branch it had before keeps no change from being saved, as the preview tells
	gone := env.seedCron(t, model.Cron{Name: "gone", Branch: "gone"})
	assert.Equal(t, "branch?", fields(env.previewCron(t, map[string]any{"id": gone.ID, "schedule": "@hourly"})))
	assert.Equal(t, "branch", fields(env.previewCron(t, map[string]any{"id": gone.ID, "branch": "lost"})))
	for change, want := range map[string]int{`{"schedule":"@hourly"}`: http.StatusOK, `{"branch":"lost"}`: http.StatusBadRequest} {
		status, body := env.cron(t, http.MethodPatch, fmt.Sprintf("/%d", gone.ID), userAuth(t, env.user), json.RawMessage(change), nil)
		assert.Equal(t, want, status, body)
	}
	assert.Equal(t, "name branch?", fields(env.previewCron(t, map[string]any{"id": gone.ID, "name": "weekly"})), "renamed to one taken")
	// that the default branch is not there is no fault of the cron
	env.mine.Branch = "lost"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	assert.Equal(t, "branch?", fields(env.previewCron(t, map[string]any{"id": gone.ID, "branch": ""})))
	env.mine.Branch = "main"
	require.NoError(t, env.store.UpdateRepo(env.mine))
	require.NoError(t, env.store.CronDelete(env.mine, gone.ID, model.ChangedBy{}))

	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "30 25 * * *"})
	assert.Equal(t, []view.CronProblem{{Field: "schedule", Part: "hour", Message: "25 is not an hour: 0 to 23", Blocks: true}}, p.Problems)
	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily", "timezone": "Mars"})
	assert.Equal(t, "timezone", fields(p))
	assert.Empty(t, p.Next)
	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "30 2 * * *", "timezone": "Europe/Berlin", "enabled": false})
	assert.Empty(t, p.Next, "it is off")
	assert.Empty(t, p.Skipped)
	assert.NotNil(t, p.Run)

	managed := env.seedCron(t, model.Cron{Name: "build/x", Workflow: "build", Managed: true})
	status, body := env.cron(t, http.MethodPost, "/preview", userAuth(t, env.user), map[string]any{"id": managed.ID, "schedule": "@hourly"}, nil)
	assert.Equal(t, http.StatusConflict, status, body)
	require.NoError(t, env.store.CronDelete(env.mine, managed.ID, model.ChangedBy{}))

	assert.False(t, p.CancelsLast)
	storetest.SetSettings(t, env.store, env.mine, model.CancelPreviousEvents.Patch([]model.WebhookEvent{model.EventCron}))
	assert.True(t, env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily"}).CancelsLast)

	env.headErr = errors.New("502")
	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily", "schedule_only": true})
	assert.Len(t, p.Next, 5)
	assert.Nil(t, p.Run, "the forge is not asked")
	status, body = env.cron(t, http.MethodPost, "/preview", userAuth(t, env.user), map[string]any{"name": "a", "schedule": "@daily"}, nil)
	assert.Equal(t, http.StatusServiceUnavailable, status, body)
	require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}, nil))
	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily"}) // the forge would not answer
	assert.Equal(t, []view.CronProblem{{Field: "repo", Message: model.CronMissedUnsettled.Text()}}, p.Problems)
	assert.Len(t, p.Next, 5)
	assert.Nil(t, p.Run)
	require.NoError(t, env.store.RepoForgeChecked(env.mine.ID, model.ForgeCheck{}, nil))
	env.headErr = forge_types.ErrTokenRefused
	assert.Equal(t, "repo?", fields(env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily"})))
	env.headErr = nil

	crons, err := env.store.CronList(env.mine, &model.ListOptionsWithAll{All: true})
	require.NoError(t, err)
	assert.Len(t, crons, 1, "nothing is stored")
	assert.Zero(t, env.started)
}

// Without any files every workflow is missing: that is told, not that the one of the name is.
func TestPreviewCronV2WithoutFiles(t *testing.T) {
	env := newRunEnv(t)
	env.configs = nil
	p := env.previewCron(t, map[string]any{"name": "a", "schedule": "@daily", "workflow": "build"})
	assert.Empty(t, p.Run.Workflows)
	assert.NotEmpty(t, p.Run.Errors)
	assert.Empty(t, p.Problems)
}

// What the preview tells is what the cron starts.
func TestPreviewCronV2AsStarted(t *testing.T) {
	env := newRunEnv(t)
	for _, tt := range []struct{ name, workflow string }{{"all", ""}, {"one", "build"}, {"needs", "full"}} {
		t.Run(tt.name, func(t *testing.T) {
			cron := env.seedCron(t, model.Cron{Name: tt.name, Workflow: tt.workflow, Variables: map[string]string{"SAN": "asan"}})
			var told []string
			p := env.previewCron(t, map[string]any{"id": cron.ID})
			require.True(t, p.Run.Starts)
			for _, w := range p.Run.Workflows {
				for range w.Count {
					told = append(told, w.Name)
				}
			}

			repo, tmp, err := cron_scheduler.CreatePipeline(t.Context(), env.store, cron, time.Now().Unix())
			require.NoError(t, err)
			pl, err := pipeline.Create(t.Context(), env.store, repo, tmp)
			require.NoError(t, err)
			var started []string
			for _, w := range pl.Workflows {
				started = append(started, w.Name)
			}
			assert.Equal(t, told, started)
		})
	}
}

// Two changes at once are both kept: the forge is asked in between.
func TestPatchCronV2AtOnce(t *testing.T) {
	env := newRunEnv(t)
	me := userAuth(t, env.user)
	cron := env.seedCron(t, model.Cron{Name: "nightly"})
	one := fmt.Sprintf("/%d", cron.ID)
	meanwhile := func(method string, body any, want int) {
		env.onHead = func(context.Context) error {
			env.onHead = nil
			status, answer := env.cron(t, method, one, me, body, nil) //nolint:contextcheck // a request of its own
			assert.Equal(t, want, status, answer)
			return nil
		}
	}

	meanwhile(http.MethodPatch, map[string]any{"enabled": false, "variables": map[string]string{"A": "1"}}, http.StatusOK)
	var v view.CronView
	status, body := env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "next"}, &v)
	require.Equal(t, http.StatusOK, status, body)
	assert.False(t, v.Enabled)
	stored, err := env.store.CronFind(env.mine, cron.ID)
	require.NoError(t, err)
	assert.False(t, stored.Enabled, "it was turned off meanwhile")
	assert.Equal(t, map[string]string{"A": "1"}, stored.Variables)
	assert.Equal(t, "next", stored.Branch)

	// two change the variables: neither takes away what the other did
	var both view.CronView
	meanwhile(http.MethodPatch, map[string]any{"variables": map[string]any{"A": nil, "B": "2"}}, http.StatusOK)
	status, body = env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "main", "variables": map[string]any{"C": "3"}}, &both)
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, map[string]string{"B": "2", "C": "3"}, both.Variables)
	status, body = env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "next"}, nil)
	require.Equal(t, http.StatusOK, status, body)

	// what it became meanwhile counts, not what it was as the forge was asked
	become := func(change func(*model.Cron)) {
		env.onHead = func(context.Context) error {
			env.onHead = nil
			return env.store.CronUpdate(env.mine, cron.ID, model.ChangedBy{}, func(c *model.Cron) error {
				change(c)
				return nil
			})
		}
	}
	become(func(c *model.Cron) { c.Schedule = "0 0 31 2 *" })
	status, body = env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "main", "timezone": "Europe/Berlin"}, nil)
	assert.Equal(t, http.StatusBadRequest, status, body)
	assert.Contains(t, body, "schedule: it never comes")
	require.NoError(t, env.store.CronUpdate(env.mine, cron.ID, model.ChangedBy{}, func(c *model.Cron) error {
		c.Schedule = "@daily"
		return nil
	}))
	become(func(c *model.Cron) { c.Managed = true })
	status, body = env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "main"}, nil)
	assert.Equal(t, http.StatusConflict, status, body)
	stored, err = env.store.CronFind(env.mine, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, "next", stored.Branch, "neither was saved")
	assert.Equal(t, "UTC", stored.Timezone)
	require.NoError(t, env.store.CronUpdate(env.mine, cron.ID, model.ChangedBy{}, func(c *model.Cron) error {
		c.Managed = false
		return nil
	}))

	meanwhile(http.MethodDelete, nil, http.StatusNoContent)
	status, body = env.cron(t, http.MethodPatch, one, me, map[string]any{"branch": "main"}, nil)
	assert.Equal(t, http.StatusNotFound, status, body)
}

// A forge that does not answer is waited for only so long.
func TestForgeAnswerTime(t *testing.T) {
	env := newRunEnv(t)
	me := userAuth(t, env.user)
	cron := env.seedCron(t, model.Cron{Name: "nightly"})
	previous := forgeAnswerTime
	forgeAnswerTime = 20 * time.Millisecond
	t.Cleanup(func() { forgeAnswerTime = previous })
	env.onHead = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return errors.New("nobody ended it")
		}
	}
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "crons", map[string]any{"name": "a", "schedule": "@daily", "branch": "next"}},
		{http.MethodPatch, fmt.Sprintf("crons/%d", cron.ID), map[string]any{"branch": "next"}},
		{http.MethodPost, "crons/preview", map[string]any{"name": "a", "schedule": "@daily"}},
		{http.MethodPost, "pipelines/preview", RunRequest{}},
		{http.MethodPost, "pipelines", RunRequest{}},
		{http.MethodGet, "branches", nil},
	} {
		status, body := env.call(t, call.method, env.path(call.path), me, call.body)
		assert.Equal(t, http.StatusGatewayTimeout, status, "%s %s: %s", call.method, call.path, body)
		assert.NotContains(t, string(body), "nobody ended it", call.path)
	}
}

// The crons of a repo that is turned off can be set up, and do not run.
func TestCronsV2RepoOff(t *testing.T) {
	env := newRunEnv(t)
	me := userAuth(t, env.user)
	env.mine.IsActive = false
	require.NoError(t, env.store.UpdateRepo(env.mine))
	off := []view.CronProblem{{Field: "repo", Message: "the repository is turned off: its crons do not run"}}

	var made view.CronView
	status, body := env.cron(t, http.MethodPost, "", me, map[string]any{"name": "nightly", "schedule": "@daily"}, &made)
	require.Equal(t, http.StatusCreated, status, body)
	assert.Equal(t, off, made.Problems)
	assert.Empty(t, made.NextAt)
	var patched view.CronView
	status, body = env.cron(t, http.MethodPatch, fmt.Sprintf("/%d", made.ID), me, map[string]any{"schedule": "@hourly"}, &patched)
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, off, patched.Problems)

	env.onHead = func(context.Context) error { t.Error("the forge is asked"); return nil }
	p := env.previewCron(t, map[string]any{"id": made.ID})
	assert.Equal(t, view.CronPreview{Problems: off, Next: []string{}}, p)
	p = env.previewCron(t, map[string]any{"name": "a", "schedule": "often"})
	assert.Len(t, p.Problems, 2, "what else is wrong is told")
}

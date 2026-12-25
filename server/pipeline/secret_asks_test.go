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
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestCreateKeepsSecretAsks: a pipeline of a branch keeps what its config asks for,
// though none of it runs; one that is of another config than the branch has does not.
func TestCreateKeepsSecretAsks(t *testing.T) {
	p := newPlanned(t)
	owner := &model.User{Login: "owner", ForgeRemoteID: "9", Hash: "h"}
	require.NoError(t, p.store.CreateUser(owner))
	p.repo.Branch, p.repo.UserID = "main", owner.ID
	require.NoError(t, p.store.UpdateRepo(p.repo))
	config := func(secret string) []*forge_types.FileMeta {
		return []*forge_types.FileMeta{{Name: ".woodpecker/w.yaml", Data: []byte("when: {event: tag}\nsteps: [{name: a, image: i, settings: {k: {from_secret: '" + secret + "'}}}]\n")}}
	}
	p.files = config("first")
	p.services(t)
	create := func(is *model.Pipeline) {
		t.Helper()
		is.Commit = "c"
		_, err := Create(t.Context(), p.store, p.repo, is)
		require.ErrorIs(t, err, ErrFiltered)
	}
	told := func() (all []string) {
		t.Helper()
		asks, err := p.store.SecretAsks(p.repo)
		require.NoError(t, err)
		for _, a := range asks {
			all = append(all, fmt.Sprint(a.Branch, a.Asks, a.Unsure))
		}
		return all
	}

	create(&model.Pipeline{Event: model.EventPull, Branch: "main", Ref: "refs/pull/1/head"})
	assert.Empty(t, told(), "a pull request only proposes it")
	create(&model.Pipeline{Event: model.EventPush, Branch: "main"})
	assert.Equal(t, []string{"main[{first w [a]}] []"}, told())
	asks, err := p.store.SecretAsks(p.repo)
	require.NoError(t, err)
	assert.Zero(t, asks[0].Pipeline, "deleted, as nothing in it was to run")
	assert.NotZero(t, asks[0].Created)

	p.files = config("second")
	create(&model.Pipeline{Event: model.EventDeploy, Branch: "main"})
	assert.Equal(t, []string{"main[{first w [a]}] []"}, told(), "a deployment may be of an old commit")
	create(&model.Pipeline{Event: model.EventCron, Branch: "main"})
	create(&model.Pipeline{Event: model.EventPush, Branch: "fix"})
	assert.Equal(t, []string{"fix[{second w [a]}] []", "main[{second w [a]}] []"}, told())

	p.files = config("k_${X}")
	create(&model.Pipeline{Event: model.EventCron, Branch: "main", AdditionalVariables: map[string]string{"X": "1"}})
	assert.Equal(t, "main[{second w [a]}] []", told()[1], "a run with variables of its own is not as the others")
	create(&model.Pipeline{Event: model.EventPush, Branch: "main"})
	assert.Equal(t, "main[{k_ w [a]}] [names]", told()[0])
}

// TestNearestSecretIsAlone: a secret closes its name for those of the levels further
// off, for the events and plugins it is not for too: in a build, and in the list.
func TestNearestSecretIsAlone(t *testing.T) {
	p := newPlanned(t)
	p.repo.OrgID = 7
	storetest.SetPlace(t, p.store, p.repo)
	require.NoError(t, p.store.UpdateRepo(p.repo))
	all := []model.WebhookEvent{model.EventPush, model.EventPull}
	for _, s := range []*model.Secret{
		{Name: "TOKEN", Value: "of the server", Events: all},
		{OrgID: 7, Name: "Token", Value: "of the org", Events: all},
		{RepoID: p.repo.ID, Name: "token", Value: "of the repo", Events: []model.WebhookEvent{model.EventPush}},
		{OrgID: 7, Name: "plugin", Value: "of the org", Events: all, Images: []string{"other"}},
		{Name: "Plugin", Value: "of the server", Events: all},
	} {
		require.NoError(t, p.store.SecretCreate(s, model.ChangedBy{}))
	}
	p.secrets = secret.NewDB(p.store)
	p.services(t)
	f, err := server.Config.Services.Manager.ForgeFromRepo(p.repo)
	require.NoError(t, err)
	build := func(event model.WebhookEvent, secret string) (string, error) {
		t.Helper()
		config := "when: {event: [push, pull_request]}\nsteps: [{name: a, image: i, settings: {k: {from_secret: " + secret + "}}}]\n"
		items, err := parsePipeline(t.Context(), f, p.store, &model.Pipeline{Event: event, Branch: "main", Ref: "refs/pull/1/head"}, &model.User{ID: 1}, p.repo,
			storetest.InForce(t), []*forge_types.FileMeta{{Name: "w.yaml", Data: []byte(config)}}, nil)
		if err != nil {
			return "", err
		}
		for _, stage := range items[0].Config.Stages {
			for _, step := range stage.Steps {
				if step.Name == "a" {
					return step.Environment["PLUGIN_K"], nil
				}
			}
		}
		return "", errors.New("no step a")
	}
	value, err := build(model.EventPush, "TOKEN")
	require.NoError(t, err)
	assert.Equal(t, "of the repo", value)
	_, err = build(model.EventPull, "TOKEN")
	assert.ErrorContains(t, err, `secret "token" is not allowed to be used with pipeline event "pull_request"`)
	_, err = build(model.EventPush, "plugin")
	assert.ErrorContains(t, err, `secret "plugin" is not allowed to be used with image`)

	held, err := p.secrets.SecretsHeld(p.repo)
	require.NoError(t, err)
	list := view.NewSecretList(p.repo, held, nil, true)
	require.Len(t, list.Items, 2)
	assert.Equal(t, "plugin", list.Items[0].Name)
	assert.Equal(t, []model.SettingsLevel{model.SettingsServer}, list.Items[0].Overrides)
	assert.Equal(t, "token", list.Items[1].Name)
	assert.Equal(t, []model.WebhookEvent{model.EventPush}, list.Items[1].Events)
	assert.Equal(t, []model.SettingsLevel{model.SettingsOrg, model.SettingsServer}, list.Items[1].Overrides)
}

// TestApproveKeepsSecretAsks: a push that waits for an approval only proposes its
// config; approved, it counts as any other, and a pull request does not.
func TestApproveKeepsSecretAsks(t *testing.T) {
	const asking = "steps: [{name: a, image: i, settings: {k: {from_secret: held}}}]\n"
	for _, event := range []model.WebhookEvent{model.EventPush, model.EventPull} {
		p := newPlannedWith(t, func(*model.Workflow) {}, asking, model.StatusBlocked)
		owner := &model.User{Login: "owner", ForgeRemoteID: "9", Hash: "h"}
		require.NoError(t, p.store.CreateUser(owner))
		p.repo.UserID = owner.ID
		require.NoError(t, p.store.UpdateRepo(p.repo))
		p.pipeline.Status, p.pipeline.Event, p.pipeline.Branch = model.StatusBlocked, event, "main"
		if event == model.EventPull {
			p.pipeline.Ref, p.pipeline.Commit = "refs/pull/1/head", "c"
		}
		require.NoError(t, p.store.UpdatePipeline(p.pipeline))
		p.services(t)
		sched := scheduler_mocks.NewMockScheduler(t)
		sched.EXPECT().PublishPipelineEvent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		withScheduler(t, sched)
		s := atOrg{p.store, func() {}} // it starts nothing
		_, err := Approve(t.Context(), s, p.pipeline, owner, p.repo)
		asks, asksErr := p.store.SecretAsks(p.repo)
		require.NoError(t, asksErr)
		if event == model.EventPull {
			assert.Empty(t, asks)
			continue
		}
		require.NoError(t, err)
		require.Len(t, asks, 1)
		assert.Equal(t, "main", asks[0].Branch)
		assert.Equal(t, p.pipeline.Number, asks[0].Pipeline)
		assert.Equal(t, []model.SecretAsk{{Secret: "held", Workflow: "pkg", Steps: []string{"a"}}}, asks[0].Asks)
	}
}

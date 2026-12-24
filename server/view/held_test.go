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

package view

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestSecretList(t *testing.T) {
	repo := &model.Repo{ID: 1, FullName: "a/b", Branch: "main"}
	held := &model.SecretsHeld{Secrets: model.NearestSecrets([]*model.Secret{
		{Name: "TOKEN", Note: "of the server"},
		{Name: "token", OrgID: 7, Note: "of the org"},
		{Name: "Token", RepoID: 1, Note: "ours", Value: "private"},
		{Name: "org_only", OrgID: 7, Note: "of the org", Images: []string{"plugin"}},
		{Name: "none"},
	})}
	asks := []*model.SecretAsks{
		{Branch: "fix", Pipeline: 9, Asks: []model.SecretAsk{{Secret: "token", Workflow: "mtr", Steps: []string{"x"}}, {Secret: "org_only", Workflow: "mtr", Steps: []string{"x"}}}},
		{Branch: "main", Pipeline: 8, Created: 60, Asks: []model.SecretAsk{{Secret: "token", Workflow: "mtr", Steps: []string{"run", "stop"}}}},
	}
	l := NewSecretList(repo, held, asks, true)
	assert.Equal(t, []SecretView{
		{
			Name: "Token", Source: model.SettingsRepo, Events: []model.WebhookEvent{}, Images: []string{}, Note: "ours",
			Overrides: []model.SettingsLevel{model.SettingsOrg, model.SettingsServer},
			Asked:     "yes", AskedBy: []SecretAskedBy{{Workflow: "mtr", Steps: []string{"run", "stop"}, Branch: "main", Pipeline: 8, PipelineAt: "1970-01-01T00:01:00Z"}},
		},
		{Name: "none", Source: model.SettingsServer, Events: []model.WebhookEvent{}, Images: []string{}, NoteHidden: true, Asked: "no"},
		{
			Name: "org_only", Source: model.SettingsOrg, Events: []model.WebhookEvent{}, Images: []string{"plugin"}, NoteHidden: true,
			Asked: "yes", AskedBy: []SecretAskedBy{{Workflow: "mtr", Steps: []string{"x"}, Branch: "fix", Pipeline: 9}},
		},
	}, l.Items)
	assert.Equal(t, 2, l.ConfigsRead)
	assert.Empty(t, l.Unsure)

	bot := NewSecretList(repo, held, asks, false)
	assert.False(t, bot.CanChange)
	assert.Empty(t, bot.Items[0].Note)
	assert.True(t, bot.Items[0].NoteHidden)

	many := make([]*model.SecretAsks, model.MaxSecretAsks, model.MaxSecretAsks+1)
	for i := range many {
		many[i] = &model.SecretAsks{Branch: fmt.Sprint("b", i)}
	}
	many[50].Branch = "main"
	l = NewSecretList(repo, held, many, true)
	assert.Equal(t, model.MaxSecretAsks, l.ConfigsRead)
	assert.Equal(t, "no", l.Items[1].Asked, "all there are")
	many = append(many, &model.SecretAsks{Branch: "last", Asks: []model.SecretAsk{{Secret: "none"}}})
	l = NewSecretList(repo, held, many, true)
	assert.Equal(t, model.MaxSecretAsks, l.ConfigsRead)
	assert.Equal(t, []SecretAsksUnsure{{Reason: model.SecretAsksBranches}}, l.Unsure)
	assert.Equal(t, "unknown", l.Items[1].Asked)

	for _, tt := range []struct {
		asks   []*model.SecretAsks
		unsure []SecretAsksUnsure
	}{
		{nil, []SecretAsksUnsure{{Reason: model.SecretAsksNotRead, Branch: "main"}}},
		{asks[:1], []SecretAsksUnsure{{Reason: model.SecretAsksNotRead, Branch: "main"}}},
		{[]*model.SecretAsks{{Branch: "main", Unsure: []model.SecretAsksUnsure{model.SecretAsksNames}}, {Branch: "x", Pipeline: 4, Unsure: []model.SecretAsksUnsure{model.SecretAsksNames, model.SecretAsksExtension}}}, []SecretAsksUnsure{{Reason: model.SecretAsksNames, Branch: "main"}, {Reason: model.SecretAsksExtension, Branch: "x", Pipeline: 4}}},
	} {
		l := NewSecretList(repo, held, tt.asks, true)
		assert.Equal(t, tt.unsure, l.Unsure)
		assert.Equal(t, "unknown", l.Items[1].Asked, "not nobody")
	}
}

func TestRegistryList(t *testing.T) {
	l := NewRegistryList(&model.Repo{FullName: "a/b"}, &model.RegistriesHeld{External: true, Registries: model.NearestRegistries([]*model.Registry{
		{Address: "x.io", ReadOnly: true}, {Address: "x.io", Username: "server"}, {Address: "a.io", RepoID: 1, Username: "ours"}, {Address: "z.io", ReadOnly: true, Username: "file"},
	})}, true)
	assert.Equal(t, &RegistryList{Repo: "a/b", CanChange: true, External: true, Items: []RegistryView{
		{Address: "a.io", Source: model.SettingsRepo, Username: "ours"},
		{Address: "x.io", Source: model.SettingsServer, UsernameHidden: true, Overrides: []model.SettingsLevel{model.SettingsServerFile}},
		{Address: "z.io", Source: model.SettingsServerFile, UsernameHidden: true},
	}}, l)
}

// TestRegistryListOfDockerHub: its two names are one registry, as they are to a build.
func TestRegistryListOfDockerHub(t *testing.T) {
	l := NewRegistryList(&model.Repo{}, &model.RegistriesHeld{Registries: model.NearestRegistries([]*model.Registry{
		{Address: "docker.io", ReadOnly: true}, {Address: "https://index.docker.io/v1/", ReadOnly: true}, {Address: "index.docker.io", RepoID: 1},
	})}, true)
	require.Len(t, l.Items, 2)
	assert.True(t, l.Items[0].NeverUsed)
	assert.Equal(t, RegistryView{Address: "index.docker.io", Source: model.SettingsRepo, Overrides: []model.SettingsLevel{model.SettingsServerFile}}, l.Items[1])
}

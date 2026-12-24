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

package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettingsEntries(t *testing.T) {
	level := func(set func(*Settings)) []LevelSettings {
		levels := []LevelSettings{{Level: SettingsRepo}, {Level: SettingsOrg}}
		TimeoutMinutes.Set(&levels[1].Settings, 60)
		set(&levels[0].Settings)
		return levels
	}
	nothing := level(func(*Settings) {})
	assert.Empty(t, SettingsEntries(nothing, nothing))
	own := level(func(s *Settings) { TimeoutMinutes.Set(s, 60) })
	assert.Equal(t, []*SettingsEntry{{Key: TimeoutMinutes.Key(), Action: SettingsSet, Was: "60", Is: "60", WasFrom: SettingsRepo, IsFrom: SettingsOrg}}, SettingsEntries(own, nothing))
	tracker := level(func(s *Settings) { s.Trackers = map[string]Tracker{"ABC": {URL: "https://a.example/{key}"}} })
	made := SettingsEntries(nothing, tracker)
	require.Len(t, made, 1)
	assert.Equal(t, []string{SettingTrackers, "ABC", `{"url":"https://a.example/{key}"}`}, []string{made[0].Key, made[0].Name, made[0].Is})

	// of an address only what holds no key
	for _, tt := range [][5]string{
		{"", "https://u:p@a.example/v1?key=s3cret", `""`, `"https://a.example"`, ""},
		{"https://a.example/v1?key=1", "https://a.example/v1?key=2", `"https://a.example"`, `"https://a.example"`, "another path or key, which is not told"},
		{"https://u:p@a.example/v1", "https://u:q@a.example/v1", `"https://a.example"`, `"https://a.example"`, "another path or key, which is not told"},
		{"https://a.example/v1", "http://b.example/v1", `"https://a.example"`, `"http://b.example"`, ""},
		{"https://a.example/v1", "", `"https://a.example"`, `""`, ""},
	} {
		log := SettingsEntries(level(func(s *Settings) { SecretExtensionURL.Set(s, tt[0]) }), level(func(s *Settings) { SecretExtensionURL.Set(s, tt[1]) }))
		require.Len(t, log, 1, tt)
		assert.Equal(t, tt[2:], []string{log[0].Was, log[0].Is, log[0].Note}, tt)
	}
}

// TestNamedEntries: one save is one entry, with the fields that are others; a value that
// is kept secret is told as new, and a variable by its name.
func TestNamedEntries(t *testing.T) {
	secret := func(change func(*Secret)) *Secret {
		s := &Secret{Name: "token", Value: "s3cret", Events: []WebhookEvent{EventPush}}
		change(s)
		return s
	}
	registry := func(change func(*Registry)) *Registry {
		r := &Registry{Address: "docker.io", Username: "ann", Password: "s3cret"}
		change(r)
		return r
	}
	cron := func(change func(*Cron)) *Cron {
		c := &Cron{Name: "nightly", Schedule: "@daily", Timezone: "UTC", Enabled: true, Variables: map[string]string{"A": "s3cret", "B": "2"}}
		change(c)
		return c
	}
	same := secret(func(*Secret) {})
	for what, tt := range map[string]struct {
		entry   *SettingsEntry
		action  SettingsAction
		was, is string
	}{
		"a secret made":    {SecretEntry(nil, same), SettingsMade, ``, `{"events":["push"],"value":"new"}`},
		"a secret deleted": {SecretEntry(same, nil), SettingsDeleted, `{"events":["push"]}`, ``},
		"a secret opened, with a value": {
			SecretEntry(same, secret(func(s *Secret) { s.Events, s.NewValue = []WebhookEvent{EventPush, EventPull}, true })),
			SettingsSet, `{"events":["push"]}`, `{"events":["pull_request","push"],"value":"new"}`,
		},
		"the same value again":     {SecretEntry(same, secret(func(s *Secret) { s.NewValue = true })), SettingsSet, ``, `{"value":"new"}`},
		"images and a note":        {SecretEntry(same, secret(func(s *Secret) { s.Images, s.Note = []string{"a"}, "s3cret" })), SettingsSet, ``, `{"images":["a"],"note":"new"}`},
		"a registry made":          {RegistryEntry(nil, registry(func(*Registry) {})), SettingsMade, ``, `{"password":"new","username":"ann"}`},
		"a user of a registry":     {RegistryEntry(registry(func(*Registry) {}), registry(func(r *Registry) { r.Username = "bob" })), SettingsSet, `{"username":"ann"}`, `{"username":"bob"}`},
		"an address of a registry": {RegistryEntry(registry(func(*Registry) {}), registry(func(r *Registry) { r.Address = "ghcr.io" })), SettingsSet, `{"address":"docker.io"}`, `{"address":"ghcr.io"}`},
		"a password of a registry": {RegistryEntry(registry(func(*Registry) {}), registry(func(r *Registry) { r.NewPassword = true })), SettingsSet, ``, `{"password":"new"}`},
		"a cron deleted":           {CronEntry(cron(func(*Cron) {}), nil), SettingsDeleted, `{"enabled":true,"schedule":"@daily","timezone":"UTC","variables":["A","B"]}`, ``},
		"variables of a cron": {
			CronEntry(cron(func(*Cron) {}), cron(func(c *Cron) { c.Variables = map[string]string{"A": "s3cret2", "C": "2"} })),
			SettingsSet, `{"variables":["A","B"]}`, `{"variables":["A","C"]}`,
		},
		"the same value of a cron": {
			CronEntry(cron(func(*Cron) {}), cron(func(c *Cron) { c.Given = []string{"A"} })), SettingsSet, `{"variables":["A"]}`, `{"variables":["A"]}`,
		},
		"a cron renamed and off": {CronEntry(cron(func(*Cron) {}), cron(func(c *Cron) { c.Name, c.Enabled = "weekly", false })), SettingsSet, `{"enabled":true,"name":"nightly"}`, `{"enabled":false,"name":"weekly"}`},
	} {
		require.NotNil(t, tt.entry, what)
		assert.Equal(t, tt.action, tt.entry.Action, what)
		assert.Equal(t, []string{tt.was, tt.is}, []string{tt.entry.Was, tt.entry.Is}, what)
		assert.NotContains(t, tt.entry.Was+tt.entry.Is, "s3cret", what)
	}
	assert.Nil(t, SecretEntry(same, secret(func(*Secret) {})))
	assert.Nil(t, RegistryEntry(registry(func(*Registry) {}), registry(func(*Registry) {})))
	assert.Nil(t, CronEntry(cron(func(*Cron) {}), cron(func(c *Cron) { c.NextExec, c.CreatorID = 7, 7 })))
}

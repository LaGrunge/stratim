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
	"cmp"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// SecretList are the secrets that hold in a repo: its own, and those it has of its
// organization and the server. No value is told.
type SecretList struct {
	Repo string `json:"repo"`
	// DefaultBranch is the one whose config counts first for who asks.
	DefaultBranch string `json:"default_branch"`
	// CanChange: who asks may make, change and delete those of the repo.
	CanChange bool `json:"can_change"`
	// External: a service outside is asked for more when a pipeline is made. Those are
	// not told; one of the same name overrides what is told here.
	External bool `json:"external"`
	// ConfigsRead is of how many branches the config was read to tell who asks: the
	// last pipeline of each made by a push, a cron or by hand.
	ConfigsRead int `json:"configs_read"`
	// Unsure is why more steps may ask than are told.
	Unsure []SecretAsksUnsure `json:"unsure,omitempty"`
	// Items are sorted by name.
	Items []SecretView `json:"items"`
} //	@name	SecretList

// SecretAsksUnsure is a reason why more steps may ask for a secret than are told.
type SecretAsksUnsure struct {
	Reason model.SecretAsksUnsure `enums:"not_read,variables,names,broken,extension,branches" json:"reason" swaggertype:"string"`
	// Branch is one whose config is the reason, the default one if that is, else the one
	// built last; empty for branches, which are many. Pipeline is the number of the
	// pipeline that read it, if there is one still.
	Branch   string `json:"branch,omitempty"`
	Pipeline int64  `json:"pipeline,omitempty"`
} //	@name	SecretAsksUnsureView

// SecretView is a secret that holds in a repo.
type SecretView struct {
	Name string `json:"name"`
	// Source is where it is set: repo, org or server.
	Source model.SettingsLevel `enums:"repo,org,server" json:"source" swaggertype:"string"`
	// Events are those of the pipelines that get it.
	Events []model.WebhookEvent `json:"events"`
	// Images are the only plugins that get it; none for every step.
	Images []string `json:"images"`
	// Note is told of one of the repo, to people. NoteHidden: it is not told whether
	// there is one.
	Note       string `json:"note,omitempty"`
	NoteHidden bool   `json:"note_hidden,omitempty"`
	// Overrides is where others of the name are set, the nearest first.
	Overrides []model.SettingsLevel `enums:"org,server" json:"overrides,omitempty" swaggertype:"array,string"`
	// Asked tells whether a step asks for it: yes, no, or unknown when none is known
	// to but the list is unsure.
	Asked string `enums:"yes,no,unknown" json:"asked"`
	// AskedBy are the workflows that do, whether they ran or not.
	AskedBy []SecretAskedBy `json:"asked_by,omitempty"`
} //	@name	SecretView

// SecretAskedBy is a workflow whose steps ask for a secret.
type SecretAskedBy struct {
	Workflow string   `json:"workflow"`
	Steps    []string `json:"steps"`
	// Branch is the one whose config says so: the default one if that does, else the
	// one built last. Pipeline is the number of the pipeline that read it,
	// PipelineAt when that was made. It has no number once deleted, as nothing in it was
	// to run.
	Branch     string `json:"branch"`
	Pipeline   int64  `json:"pipeline,omitempty"`
	PipelineAt string `json:"pipeline_at"`
} //	@name	SecretAskedBy

// RegistryList are the registries whose credentials hold in a repo, as SecretList. No
// password is told.
type RegistryList struct {
	Repo      string `json:"repo"`
	CanChange bool   `json:"can_change"`
	External  bool   `json:"external"`
	// Items are sorted by address.
	Items []RegistryView `json:"items"`
} //	@name	RegistryList

// RegistryView is a registry whose credentials hold in a repo.
type RegistryView struct {
	Address string `json:"address"`
	// Source is where it is set: repo, org, server, or server_file for a file of the
	// server, which nobody changes here.
	Source model.SettingsLevel `enums:"repo,org,server,server_file" json:"source" swaggertype:"string"`
	// Username is told of one of the repo, to people. UsernameHidden: it is not told
	// whether there is one.
	Username       string `json:"username,omitempty"`
	UsernameHidden bool   `json:"username_hidden,omitempty"`
	// NeverUsed: no image is of the address, as of one with a scheme or a path.
	NeverUsed bool `json:"never_used,omitempty"`
	// Overrides is where others of the same host are set, the nearest first.
	Overrides []model.SettingsLevel `enums:"org,server,server_file" json:"overrides,omitempty" swaggertype:"array,string"`
} //	@name	RegistryView

const (
	asked        = "yes"
	askedByNone  = "no"
	askedUnknown = "unknown"
)

// NewSecretList tells the secrets that hold in a repo to one who may push to it, and who
// asks for them; may tells that they may change those of the repo.
func NewSecretList(repo *model.Repo, held *model.SecretsHeld, asks []*model.SecretAsks, may bool) *SecretList {
	l := &SecretList{
		Repo: repo.FullName, DefaultBranch: repo.Branch, CanChange: may, External: held.External,
		Items: make([]SecretView, 0, len(held.Secrets)),
	}
	ofDefault := func(a *model.SecretAsks) bool { return a.Branch == repo.Branch }
	if i := slices.IndexFunc(asks, ofDefault); i < 0 {
		l.unsure(model.SecretAsksNotRead, &model.SecretAsks{Branch: repo.Branch})
	} else { // it counts first
		asks = slices.Concat(asks[i:i+1], asks[:i], asks[i+1:])
	}
	if len(asks) > model.MaxSecretAsks {
		asks = asks[:model.MaxSecretAsks]
		l.unsure(model.SecretAsksBranches, nil)
	}
	by := make(map[string][]SecretAskedBy)
	for _, a := range asks {
		if !slices.Contains(a.Unsure, model.SecretAsksBranches) {
			l.ConfigsRead++
		}
		for _, why := range a.Unsure {
			l.unsure(why, a)
		}
		for _, ask := range a.Asks {
			if !slices.ContainsFunc(by[ask.Secret], func(b SecretAskedBy) bool { return b.Workflow == ask.Workflow }) {
				by[ask.Secret] = append(by[ask.Secret], SecretAskedBy{Workflow: ask.Workflow, Steps: ask.Steps, Branch: a.Branch, Pipeline: a.Pipeline, PipelineAt: TimeAt(a.Created)})
			}
		}
	}
	for _, h := range held.Secrets {
		v := SecretView{
			Name: h.Is.Name, Source: h.Is.Level(), Events: orEmpty(h.Is.Events), Images: orEmpty(h.Is.Images),
			Overrides: levelsOf(h.Overrides), AskedBy: by[strings.ToLower(h.Is.Name)],
		}
		if may && h.Is.IsRepository() {
			v.Note = h.Is.Note
		} else {
			v.NoteHidden = true
		}
		switch {
		case len(v.AskedBy) > 0:
			v.Asked = asked
		case len(l.Unsure) > 0:
			v.Asked = askedUnknown
		default:
			v.Asked = askedByNone
		}
		l.Items = append(l.Items, v)
	}
	slices.SortFunc(l.Items, func(a, b SecretView) int { return cmp.Compare(a.Name, b.Name) })
	return l
}

func (l *SecretList) unsure(why model.SecretAsksUnsure, of *model.SecretAsks) {
	if slices.ContainsFunc(l.Unsure, func(u SecretAsksUnsure) bool { return u.Reason == why }) {
		return
	}
	u := SecretAsksUnsure{Reason: why}
	if why != model.SecretAsksBranches {
		u.Branch, u.Pipeline = of.Branch, of.Pipeline
	}
	l.Unsure = append(l.Unsure, u)
}

// NewRegistryList tells the registries that hold in a repo, as NewSecretList.
func NewRegistryList(repo *model.Repo, held *model.RegistriesHeld, may bool) *RegistryList {
	l := &RegistryList{Repo: repo.FullName, CanChange: may, External: held.External, Items: make([]RegistryView, 0, len(held.Registries))}
	for _, h := range held.Registries {
		v := RegistryView{Address: h.Is.Address, Source: h.Is.Level(), NeverUsed: !utils.HasImages(h.Is.Address), Overrides: levelsOf(h.Overrides)}
		if may && h.Is.IsRepository() {
			v.Username = h.Is.Username
		} else {
			v.UsernameHidden = true
		}
		l.Items = append(l.Items, v)
	}
	slices.SortFunc(l.Items, func(a, b RegistryView) int { return cmp.Compare(a.Address, b.Address) })
	return l
}

func levelsOf[T interface{ Level() model.SettingsLevel }](all []T) []model.SettingsLevel {
	var levels []model.SettingsLevel
	for _, x := range all {
		levels = append(levels, x.Level())
	}
	return slices.Compact(levels)
}

func orEmpty[T any](all []T) []T {
	if all == nil {
		return []T{}
	}
	return all
}

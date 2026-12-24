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
	"slices"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// SettingsView are the settings that hold at a level, each with where it comes
// from.
type SettingsView struct {
	// Level is repo or org.
	Level string `json:"level"`
	// ID is that of the repo or the organization, Name its name.
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// CanChange tells whether who asks may change settings there; each setting tells
	// of itself.
	CanChange bool `json:"can_change"`
	// RightsState is how far what is known of the rights of who asks can be relied
	// on: fresh, stale or unknown. By any but fresh they are told what a reader is,
	// and may change nothing, until the forge is asked again.
	RightsState perm.State `json:"rights_state" swaggertype:"string"`
	// Version names what the level sets itself: a change that gives it is refused
	// once somebody else changed something there. For who may change some.
	Version string `json:"version,omitempty"`
	// Settings are by key, those of /v2/settings/schema; one the user may not see is
	// absent.
	Settings map[string]SettingValue `json:"settings"`
} //	@name	SettingsView

// SettingValue is a setting as it holds, or an entry of one.
type SettingValue struct {
	// Value is what holds, of the type the schema tells; absent of a map.
	Value any `json:"value,omitempty"`
	// From is the level that sets it: repo, org, or default when none does; absent
	// of a map. More may come.
	From string `json:"from,omitempty"`
	// FromID and FromName are the repo or the organization that sets it, absent of
	// the default.
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, absent when it inherits.
	Own any `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it, absent for nothing.
	Inherited any `json:"inherited,omitempty"`
	// CanChange tells whether who asks may change it here.
	CanChange bool `json:"can_change"`
	// Changed is who changed it last, here or where the value comes from; absent when
	// nobody did. Of a map it is of the last of its entries, one that is gone too.
	Changed *SettingChangedBy `json:"changed,omitempty"`
	// Entries are those of a map by key, each as a setting is told.
	Entries map[string]SettingValue `json:"entries,omitempty"`
} //	@name	SettingValue

// SettingChangedBy is who changed something, and when.
type SettingChangedBy struct {
	At string `json:"at"`
	// By is their login then, Token the name of the bot token they did it with.
	By    string `json:"by"`
	Token string `json:"token,omitempty"`
} //	@name	SettingChangedBy

func changedBy(e *model.SettingsEntry) SettingChangedBy {
	return SettingChangedBy{At: TimeAt(e.At), By: e.Login, Token: e.Token}
}

// SettingsChanged are the settings after a change, and what became of it.
type SettingsChanged struct {
	SettingsView
	// Changed are the settings the level sets otherwise than before, in the order
	// they are shown.
	Changed []SettingChange `json:"changed"`
	// DryRun: nothing was written, all is told as it would be.
	DryRun bool `json:"dry_run"`
} //	@name	SettingsChanged

// SettingChange is a setting a level sets otherwise than before.
type SettingChange struct {
	Key string `json:"key"`
	// Entry is that of a map which changed.
	Entry string `json:"entry,omitempty"`
	// Was and Is are what held and what holds: the same when only who sets it is
	// another.
	Was any `json:"was,omitempty"`
	Is  any `json:"is,omitempty"`
	// WasFrom and IsFrom are the levels that set them: repo, org, or default for none.
	WasFrom model.SettingsLevel `json:"was_from" swaggertype:"string"`
	IsFrom  model.SettingsLevel `json:"is_from"  swaggertype:"string"`
} //	@name	SettingChange

// TicketView is a ticket of a tracker, to link to: the server asks the tracker
// nothing of it.
type TicketView struct {
	Key string `json:"key"`
	URL string `json:"url"`
} //	@name	Ticket

func ticketViews(tickets []model.Ticket) []TicketView {
	var v []TicketView
	for _, t := range tickets {
		v = append(v, TicketView(t))
	}
	return v
}

// SettingsUser is who asks for settings, or changes them.
type SettingsUser struct {
	// Sees is what they are to the settings they are told, Changes to those they change:
	// a reader, who changes none, when they may not at all.
	Sees, Changes model.SettingRight
	// ByToken: with a bot token, which changes only the settings that say so.
	ByToken bool
}

// SettingsPerson is somebody who sees and changes what the right lets them.
func SettingsPerson(right model.SettingRight) SettingsUser {
	return SettingsUser{Sees: right, Changes: right}
}

func (u SettingsUser) mayChange(spec *model.SettingSpec, level model.SettingsLevel) bool {
	return spec.Changes(level, u.Changes) && (!u.ByToken || spec.Token && level == model.SettingsRepo)
}

// NewSettingsView tells the settings of the levels, the nearest first: that is
// the one asked of. Those are left out that who asks may not see.
func NewSettingsView(levels []model.LevelSettings, who SettingsUser) *SettingsView {
	of := levels[0]
	v := &SettingsView{
		Level: string(of.Level), ID: of.ID, Name: of.Name,
		CanChange: model.SettingForAdmins.Within(who.Changes), RightsState: perm.Fresh, Settings: make(map[string]SettingValue),
	}
	if v.CanChange {
		v.Version = of.Version
	}
	for _, is := range model.ResolveSettings(levels).All() {
		if !is.Spec.Sees(of.Level, who.Sees) {
			continue
		}
		canChange := who.mayChange(is.Spec, of.Level)
		if is.Entries == nil {
			v.Settings[is.Spec.Key] = settingValue(is.SettingInForce, canChange)
			continue
		}
		entries := make(map[string]SettingValue, len(is.Entries))
		for key, entry := range is.Entries {
			entries[key] = settingValue(entry, canChange)
		}
		v.Settings[is.Spec.Key] = SettingValue{CanChange: canChange, Entries: entries}
	}
	return v
}

func settingValue(is model.SettingInForce[any], canChange bool) SettingValue {
	v := SettingValue{
		Value: is.Value, From: string(is.From.Level), FromID: is.From.ID, FromName: is.From.Name,
		Inherited: is.Inherited, CanChange: canChange,
	}
	if is.Own != nil {
		v.Own = *is.Own
	}
	return v
}

// NewSettingsChanged tells of a change by the levels before and after it. Tried only,
// the version is still that before it: the change itself may name it then.
func NewSettingsChanged(before, after []model.LevelSettings, who SettingsUser, dryRun bool) *SettingsChanged {
	v := &SettingsChanged{SettingsView: *NewSettingsView(after, who), Changed: []SettingChange{}, DryRun: dryRun}
	if dryRun {
		v.Version = before[0].Version
	}
	for _, diff := range model.DiffSettings(before, after) {
		v.Changed = append(v.Changed, SettingChange(diff))
	}
	return v
}

// SettingRightOf is what the rights on a repo are to its settings.
func SettingRightOf(user *model.User, is RepoRights) model.SettingRight {
	switch {
	case is.Admin && user != nil && user.Admin:
		return model.SettingForServerAdmins
	case is.Admin:
		return model.SettingForAdmins
	case is.Push:
		return model.SettingForPushers
	}
	return model.SettingForReaders
}

// settingRight is what who asks is to the settings of the repo: a reader when their
// permission is too old, as ofUser tells it. A bot token reads by the push of its owner,
// as ReadsAsPusher has it, and never as an admin.
func (a *Access) settingRight(repo *model.Repo) (model.SettingRight, perm.State) {
	who, state := a.SettingsUser(repo)
	return who.Sees, state
}

// SettingsUser is who asks, on the repo: settingRight has what they see. A bot token
// changes with the scope settings what its owner may, of the settings open to tokens.
func (a *Access) SettingsUser(repo *model.Repo) (SettingsUser, perm.State) {
	is, state := a.ofUser(repo)
	return a.settingsUser(RepoRights{Push: is.Push, Admin: is.Admin}), state
}

// SettingsAdmin is who asks, on a level they are known to administer.
func (a *Access) SettingsAdmin() SettingsUser {
	return a.settingsUser(RepoRights{Push: true, Admin: true})
}

func (a *Access) settingsUser(is RepoRights) SettingsUser {
	if a.bot == nil {
		return SettingsPerson(SettingRightOf(a.user, is))
	}
	who := SettingsUser{Sees: SettingRightOf(nil, RepoRights{Push: is.Push}), Changes: model.SettingForReaders, ByToken: true}
	if a.bot.HasScope(model.BotScopeSettings) { // of an admin of the server too it is none
		who.Changes = SettingRightOf(nil, is)
	}
	return who
}

// SettingRights are what the user is to the settings of each repo, as settingRight
// tells it; the stored permissions are read at once.
func (a *Access) SettingRights(repos []*model.Repo) []model.SettingRight {
	known := slices.DeleteFunc(slices.Clone(repos), func(repo *model.Repo) bool { return repo.ID == 0 })
	a.primePerms(known)
	rights := make([]model.SettingRight, len(repos))
	for i, repo := range repos {
		rights[i] = model.SettingForReaders
		if repo.ID != 0 { // else it is on its forge alone, and has none
			rights[i], _ = a.settingRight(repo)
		}
	}
	return rights
}

// RepoSettings are the settings of a repo, by id or full name, for whoever may
// read it.
func (s *Service) RepoSettings(a *Access, ref string) (*SettingsView, error) {
	repo, err := a.FindRepo(ref)
	if err != nil {
		return nil, err
	}
	levels, err := a.Store().Settings(model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID})
	if err != nil {
		return nil, notFoundOr(err)
	}
	who, state := a.SettingsUser(repo)
	v := NewSettingsView(levels, who)
	v.RightsState = state
	return v, v.TellLastChanges(a.Store(), levels)
}

// named is what may name tickets of the trackers of a repo.
type named struct {
	repoID        int64
	title, branch string
}

// namedBy is what a pipeline has that may: its title and the branch of the work in
// it.
func namedBy(p *model.Pipeline) named {
	branch := p.Branch
	if p.PullRequest != "" {
		branch, _ = model.PullRequestBranches(p.Event, p.Refspec)
	}
	return named{repoID: p.RepoID, title: firstLine(titleOf(p)), branch: branch}
}

// ticketsOf are the tickets each names. The settings of a repo are read only if one
// of it may name some; what cannot be read is told without links, which are a
// convenience.
func ticketsOf(st store.Store, all ...named) [][]TicketView {
	tickets := make([][]TicketView, len(all))
	var ids []int64
	for _, n := range all {
		if !slices.Contains(ids, n.repoID) && (model.MayNameTicket(n.title) || model.MayNameTicket(n.branch)) {
			ids = append(ids, n.repoID)
		}
	}
	if len(ids) == 0 {
		return tickets
	}
	settings, err := st.RepoSettings(ids...)
	if err != nil {
		log.Error().Err(err).Msg("view: cannot read the settings of repos, for the links to tickets")
		return tickets
	}
	for i, n := range all {
		is := settings[n.repoID]
		tickets[i] = ticketViews(is.Tickets(n.title, n.branch))
	}
	return tickets
}

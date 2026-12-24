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
	// CanChange tells whether who asks may change them, as their permission was
	// last told by the forge.
	CanChange bool           `json:"can_change"`
	Settings  SettingsValues `json:"settings"`
} //	@name	SettingsView

// SettingsValues are the settings by key. More may come; one that only admins of
// the level may see is absent for the others.
type SettingsValues struct {
	// ReviewBeforeMerge is required, or not_required: then a pull request nobody
	// was asked to review waits for its author to merge it, not for a reviewer.
	// One somebody was asked to review waits for them all the same. More values may
	// come.
	ReviewBeforeMerge SettingValue `json:"review_before_merge"`
	// Trackers are where the tickets are that titles and branches name, by the
	// prefix of their keys; absent when there is none. One turned off is told too.
	Trackers map[string]TrackerSetting `json:"trackers,omitempty"`
} //	@name	SettingsValues

// SettingValue is a setting of a single value.
type SettingValue struct {
	// Value is what holds.
	Value string `json:"value"`
	// From is the level that sets it: repo, org, or default when none does. More
	// may come.
	From string `json:"from"`
	// FromID and FromName are the repo or the organization that sets it, absent of
	// the default.
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, absent when it inherits.
	Own *string `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it.
	Inherited string `json:"inherited"`
} //	@name	SettingValue

// TrackerSetting is an entry of the setting trackers, as SettingValue is of a
// single value.
type TrackerSetting struct {
	Value TrackerView `json:"value"`
	// From is repo or org.
	From     string `json:"from"`
	FromID   int64  `json:"from_id,omitempty"`
	FromName string `json:"from_name,omitempty"`
	// Own is what this level sets itself, absent when it inherits.
	Own *TrackerView `json:"own,omitempty"`
	// Inherited is what holds when this level does not set it, absent for none.
	Inherited *TrackerView `json:"inherited,omitempty"`
} //	@name	TrackerSetting

// TrackerView is where the tickets of a prefix are: one of URL and Off is told.
type TrackerView struct {
	// URL is an http or https address with {key} for the key of the ticket, as
	// ABC-12, or {number} for its number.
	URL string `json:"url,omitempty"`
	// Off: the prefix is of no tracker, whatever is inherited.
	Off bool `json:"off,omitempty"`
} //	@name	Tracker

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

// NewSettingsView tells the settings of the levels, the nearest first: that is
// the one asked of.
func NewSettingsView(levels []model.LevelSettings, canChange bool) *SettingsView {
	of, is := levels[0], model.ResolveSettings(levels)
	return &SettingsView{
		Level: string(of.Level), ID: of.ID, Name: of.Name, CanChange: canChange,
		Settings: SettingsValues{ReviewBeforeMerge: settingValue(is.ReviewBeforeMerge), Trackers: trackerSettings(is.Trackers)},
	}
}

func trackerSettings(trackers map[string]model.SettingInForce[model.Tracker]) map[string]TrackerSetting {
	if len(trackers) == 0 {
		return nil
	}
	all := make(map[string]TrackerSetting, len(trackers))
	for prefix, is := range trackers {
		v := TrackerSetting{Value: TrackerView(is.Value), From: string(is.From.Level), FromID: is.From.ID, FromName: is.From.Name}
		if is.Own != nil {
			v.Own = new(TrackerView(*is.Own))
		}
		if !is.Inherited.Off {
			v.Inherited = new(TrackerView(is.Inherited))
		}
		all[prefix] = v
	}
	return all
}

func settingValue[T ~string](is model.SettingInForce[T]) SettingValue {
	v := SettingValue{
		Value: string(is.Value), From: string(is.From.Level), FromID: is.From.ID, FromName: is.From.Name,
		Inherited: string(is.Inherited),
	}
	if is.Own != nil {
		v.Own = new(string(*is.Own))
	}
	return v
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
	return NewSettingsView(levels, a.Rights(repo).Admin), nil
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

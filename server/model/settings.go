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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// SettingsLevel is where a setting is set: of a repo, or of its organization for
// the repos that do not set it.
type SettingsLevel string

const (
	SettingsOrg  SettingsLevel = "org"
	SettingsRepo SettingsLevel = "repo"
	// SettingsDefault is where a value comes from that no level sets.
	SettingsDefault SettingsLevel = "default"
)

// SettingsOf names whose settings are meant.
type SettingsOf struct {
	Level SettingsLevel
	ID    int64
}

// ReviewRule tells whether a pull request is to be reviewed before it is merged.
type ReviewRule string

const (
	// ReviewRequired: somebody is to be asked, and to approve.
	ReviewRequired ReviewRule = "required"
	// ReviewNotRequired: one nobody was asked to review may be merged as it is.
	ReviewNotRequired ReviewRule = "not_required"
)

// Settings are what one level sets: nil is not set, and inherited. What a value
// means, even an empty one, is never that it is inherited.
type Settings struct {
	ReviewBeforeMerge *ReviewRule
	// Trackers are by the prefix of their tickets.
	Trackers map[string]Tracker
}

// SettingsInForce are the settings that hold, by ResolveSettings.
type SettingsInForce struct {
	ReviewBeforeMerge SettingInForce[ReviewRule]
	// Trackers are by the prefix of their tickets, one that a level turned off too.
	Trackers map[string]SettingInForce[Tracker]
}

// SettingInForce is a setting that holds.
type SettingInForce[T any] struct {
	Value T
	// From is who sets it, of the level SettingsDefault when nobody does.
	From SettingsSource
	// Own is what the level asked of sets itself, Inherited what holds without it.
	Own       *T
	Inherited T
}

// SettingsSource is a repo or an organization that sets settings.
type SettingsSource struct {
	Level SettingsLevel
	ID    int64
	Name  string
}

// LevelSettings are the settings one level sets.
type LevelSettings struct {
	SettingsSource
	Settings
}

// ResolveSettings are the settings that hold of levels, the nearest first. It is
// the only place that knows which level wins, and what holds when none sets one.
func ResolveSettings(levels []LevelSettings) SettingsInForce {
	return SettingsInForce{
		ReviewBeforeMerge: nearest(levels, reviewByDefault, func(s *Settings) *ReviewRule { return s.ReviewBeforeMerge }),
		Trackers:          nearestEntries(levels, Tracker{Off: true}, func(s *Settings) map[string]Tracker { return s.Trackers }),
	}
}

// nearestEntries is a setting that is a list: each entry is that of the nearest
// level that sets it.
func nearestEntries[T any](levels []LevelSettings, byDefault T, of func(*Settings) map[string]T) map[string]SettingInForce[T] {
	var is map[string]SettingInForce[T]
	for i := range levels {
		for key := range of(&levels[i].Settings) {
			if _, ok := is[key]; ok {
				continue
			}
			if is == nil {
				is = make(map[string]SettingInForce[T])
			}
			is[key] = nearest(levels, byDefault, func(s *Settings) *T {
				if entry, ok := of(s)[key]; ok {
					return &entry
				}
				return nil
			})
		}
	}
	return is
}

// nearest is the setting of the nearest level that sets it.
func nearest[T any](levels []LevelSettings, byDefault T, of func(*Settings) *T) SettingInForce[T] {
	is := SettingInForce[T]{Value: byDefault, From: SettingsSource{Level: SettingsDefault}, Inherited: byDefault}
	for i := range slices.Backward(levels) {
		is.Inherited = is.Value
		if is.Own = of(&levels[i].Settings); is.Own != nil {
			is.Value, is.From = *is.Own, levels[i].SettingsSource
		}
	}
	return is
}

const (
	// SettingReviewBeforeMerge is the key of Settings.ReviewBeforeMerge.
	SettingReviewBeforeMerge = "review_before_merge"
	// SettingTrackers is the key of Settings.Trackers.
	SettingTrackers = "trackers"
)

// maxStoredSettings are the most bytes of the settings of a level: what a TEXT
// column holds in every database.
const maxStoredSettings = 1<<16 - 1

// SettingError is what is wrong with a change of the settings.
type SettingError struct{ err error }

func (e *SettingError) Error() string { return e.err.Error() }

// setting is how one of Settings is checked, stored and read. A setting that is a
// list is an object of its entries by the key they are merged by, never an array:
//
//	{"<setting>": {"<key>": {…}, "<another key>": {"off": true}}}
//
// Its merge takes the entries of a change one by one, null removing one so that it
// is inherited again, and {"off": true} turning an inherited one off; its load
// leaves out the entries it cannot read, and keeps the others.
type setting struct {
	// spec tells of it: its key, words, levels, default and options are here alone
	spec SettingSpec
	// validate tells what is wrong with a value of a change, which is not null
	validate func(value json.RawMessage) error
	// load takes what is stored, as far as it can be read, and tells what was not
	load func(s *Settings, value json.RawMessage) error
	// merge is what is stored once a change is written, nil for nothing. The
	// change may be refused for what is stored with it.
	merge func(stored, change json.RawMessage) (json.RawMessage, error)
	// judges: what the open pull requests wait for follows from it
	judges bool
}

var settings = []setting{
	oneOf(SettingSpec{
		Key: SettingReviewBeforeMerge, Section: sectionPulls, Title: "Review before merge", Levels: ofPulls, Default: reviewByDefault,
		About: "Whether a pull request nobody was asked to review waits for a reviewer.",
		Words: []string{"approve", "reviewer", "merge", "required"},
		Options: []SettingOption{
			{Value: string(ReviewRequired), Title: "Required", About: "somebody is asked, and approves"},
			{Value: string(ReviewNotRequired), Title: "Not required", About: "its author may merge it"},
		},
	}, true, func(s *Settings) **ReviewRule { return &s.ReviewBeforeMerge }),
	trackersSetting(),
}

// reviewByDefault is the rule nobody set.
const reviewByDefault = ReviewRequired

// oneOf is a setting of one of the options of the spec.
func oneOf[T ~string](spec SettingSpec, judges bool, field func(*Settings) **T) setting {
	spec.Type = SettingOneOf
	values := make([]string, len(spec.Options))
	for i := range spec.Options {
		values[i] = spec.Options[i].Value
	}
	parse := func(value json.RawMessage) (T, bool) {
		var is string
		err := json.Unmarshal(value, &is)
		return T(is), err == nil && slices.Contains(values, is)
	}
	return setting{
		spec: spec,
		validate: func(value json.RawMessage) error {
			if _, ok := parse(value); !ok {
				return fmt.Errorf("want one of %q, or null to inherit it", values)
			}
			return nil
		},
		load: func(s *Settings, value json.RawMessage) error {
			is, ok := parse(value)
			if !ok {
				return fmt.Errorf("not a value this server knows: %.100s", value)
			}
			*field(s) = &is
			return nil
		},
		merge:  replace,
		judges: judges,
	}
}

// replace is the merge of a setting of a single value.
func replace(_, change json.RawMessage) (json.RawMessage, error) {
	if isNull(change) {
		return nil, nil
	}
	return change, nil
}

// mergeEntries is the merge of a setting that is a list, of limit entries at
// most. What a newer server stored of an entry not in the change stays.
func mergeEntries(limit int) func(stored, change json.RawMessage) (json.RawMessage, error) {
	return func(stored, change json.RawMessage) (json.RawMessage, error) {
		if isNull(change) {
			return nil, nil
		}
		var entries, changed map[string]json.RawMessage
		if err := json.Unmarshal(change, &changed); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(stored, &entries) // what is no object holds nothing to keep
		if entries == nil {
			entries = make(map[string]json.RawMessage, len(changed))
		}
		for key, entry := range changed {
			if isNull(entry) {
				delete(entries, key)
			} else {
				entries[key] = entry
			}
		}
		switch {
		case len(entries) == 0:
			return nil, nil
		case len(entries) > limit:
			return nil, fmt.Errorf("want %d at most", limit)
		}
		return json.Marshal(entries)
	}
}

// PullAround is what else than its row a pull request is judged by.
type PullAround struct {
	// MainOwner is who is to repair the default branch for it to pass, empty
	// when nobody is.
	MainOwner string
	// Settings are those of its repo, inherited ones too.
	Settings SettingsInForce
}

func settingOf(key string) *setting {
	i := slices.IndexFunc(settings, func(s setting) bool { return s.spec.Key == key })
	if i < 0 {
		return nil
	}
	return &settings[i]
}

// SettingKeys are the keys of the settings there are.
func SettingKeys() []string {
	keys := make([]string, len(settings))
	for i := range settings {
		keys[i] = settings[i].spec.Key
	}
	return keys
}

// ReadSettings are the settings a level stores, as JSON. One whose value cannot be
// read, as that of a newer server, is not set, and the error tells of it; a key
// this server does not know is passed over.
func ReadSettings(stored string) (Settings, error) {
	var s Settings
	values, err := storedSettings(stored)
	errs := []error{err}
	for i := range settings {
		if value := values[settings[i].spec.Key]; !isNull(value) {
			if err := settings[i].load(&s, value); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", settings[i].spec.Key, err))
			}
		}
	}
	return s, errors.Join(errs...)
}

func storedSettings(stored string) (map[string]json.RawMessage, error) {
	var values map[string]json.RawMessage
	if stored == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(stored), &values); err != nil {
		return nil, fmt.Errorf("not an object of settings: %w", err)
	}
	return values, nil
}

// SettingsPatch are the settings a level is to have, by key: null for one to be
// inherited again. Those not in it stay.
type SettingsPatch map[string]json.RawMessage

// ErrSettingRight is of a setting that somebody with more rights changes.
var ErrSettingRight = errors.New("you may not change it")

// Validate tells what is wrong with the first, by key, that cannot be taken at the
// level from somebody with the right there.
func (p SettingsPatch) Validate(level SettingsLevel, right SettingRight) error {
	for _, key := range sortedKeys(p) {
		of := settingOf(key)
		if of == nil {
			return fmt.Errorf("%.100q: no such setting, there are: %s", key, strings.Join(SettingKeys(), ", "))
		}
		at := slices.IndexFunc(of.spec.Levels, func(l SettingsAt) bool { return l.Level == level })
		switch {
		case at < 0:
			return fmt.Errorf("%s: is not set of %s", key, level)
		case !of.spec.Levels[at].Change.Within(right):
			return fmt.Errorf("%s: %w", key, ErrSettingRight)
		case isNull(p[key]):
			continue
		}
		if err := of.validate(p[key]); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// Judges tells whether what the open pull requests wait for may be another with
// it.
func (p SettingsPatch) Judges() bool {
	for key := range p {
		if of := settingOf(key); of != nil && of.judges {
			return true
		}
	}
	return false
}

// Apply gives what a level stores with the patch in it, "" for nothing. What a
// newer server stored there stays.
func (p SettingsPatch) Apply(stored string) (string, error) {
	values, _ := storedSettings(stored) // what is no object holds nothing to keep
	if values == nil {
		values = make(map[string]json.RawMessage, len(p))
	}
	for key, change := range p {
		merge := replace
		if of := settingOf(key); of != nil {
			merge = of.merge
		}
		next, err := merge(values[key], change)
		if err != nil {
			return "", &SettingError{fmt.Errorf("%s: %w", key, err)}
		}
		if next != nil {
			values[key] = next
		} else {
			delete(values, key)
		}
	}
	if len(values) == 0 {
		return "", nil
	}
	next, err := json.Marshal(values)
	if len(next) > maxStoredSettings {
		return "", &SettingError{fmt.Errorf("the settings would take %d bytes, want %d bytes at most", len(next), maxStoredSettings)}
	}
	return string(next), err
}

func sortedKeys[M ~map[string]V, V any](m M) []string { return slices.Sorted(maps.Keys(m)) }

func isNull(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) == 0 || bytes.Equal(value, []byte("null"))
}

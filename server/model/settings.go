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
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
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

// Settings are what one level sets; one it does not set is inherited. What a value
// means, even an empty one, is never that it is inherited. Setting reads and sets
// one of a single value.
type Settings struct {
	// values are by key, each of the type of its Setting
	values map[string]any
	// Trackers are by the prefix of their tickets.
	Trackers map[string]Tracker
}

func (s *Settings) set(key string, value any) {
	if s.values == nil {
		s.values = make(map[string]any)
	}
	s.values[key] = value
}

// SettingsInForce are the settings that hold, by ResolveSettings: those of a single
// value are read by their Setting.
type SettingsInForce struct {
	values map[string]SettingInForce[any]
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

// Setting is a setting of a single value, of the type T.
type Setting[T any] struct{ *setting }

// Is is the setting as it holds, and from where. Of settings nobody resolved it is
// what holds when nobody sets it.
func (s Setting[T]) Is(in SettingsInForce) SettingInForce[T] {
	is, ok := in.values[s.spec.Key]
	if !ok {
		value, _ := s.byDefault.(T)
		return SettingInForce[T]{Value: value, From: SettingsSource{Level: SettingsDefault}, Inherited: value}
	}
	typed := SettingInForce[T]{From: is.From}
	typed.Value, _ = is.Value.(T)
	typed.Inherited, _ = is.Inherited.(T)
	if is.Own != nil {
		own, _ := (*is.Own).(T)
		typed.Own = &own
	}
	return typed
}

// In is the value that holds.
func (s Setting[T]) In(in SettingsInForce) T { return s.Is(in).Value }

// Told is the value that holds for a repo, nil for somebody with the right given on it
// who may not see the setting.
func (s Setting[T]) Told(in SettingsInForce, right SettingRight) *T {
	if !s.spec.Sees(SettingsRepo, right) {
		return nil
	}
	return new(s.In(in))
}

// Own is what a level sets itself, nil for nothing.
func (s Setting[T]) Own(level *Settings) *T {
	if own, ok := level.values[s.spec.Key].(T); ok {
		return &own
	}
	return nil
}

// Set has the level set it.
func (s Setting[T]) Set(level *Settings, value T) { level.set(s.spec.Key, value) }

// Patch is the change that sets it.
func (s Setting[T]) Patch(value T) SettingsPatch {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err) //nolint:forbidigo // no setting is of a type that has no JSON
	}
	return SettingsPatch{s.spec.Key: raw}
}

// Key names the setting.
func (s Setting[T]) Key() string { return s.spec.Key }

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
	// Version is another once the level sets others. Of the level asked for alone, and
	// never made of what is set: who is told it may not see all of that.
	Version string
}

// ResolveSettings are the settings that hold of levels, the nearest first. It is
// the only place that knows which level wins, and what holds when none sets one.
func ResolveSettings(levels []LevelSettings) SettingsInForce {
	is := SettingsInForce{
		values:   make(map[string]SettingInForce[any], len(settings)),
		Trackers: nearestEntries(levels, Tracker{Off: true}, func(s *Settings) map[string]Tracker { return s.Trackers }),
	}
	for _, of := range settings {
		if of.entries != nil {
			continue
		}
		key := of.spec.Key
		is.values[key] = nearest(levels, of.byDefault, func(s *Settings) *any {
			if value, ok := s.values[key]; ok {
				return &value
			}
			return nil
		})
	}
	return is
}

// HeldSetting is a setting as it holds, whatever the type of its value.
type HeldSetting struct {
	Spec *SettingSpec
	SettingInForce[any]
	// Entries are those of one of the type SettingMap, by key; it has no value itself.
	Entries map[string]SettingInForce[any]
}

// All are the settings as they hold, in the order they are shown.
func (s SettingsInForce) All() []HeldSetting {
	all := make([]HeldSetting, len(settings))
	for i, of := range settings {
		all[i] = HeldSetting{Spec: &of.spec, SettingInForce: s.values[of.spec.Key]}
		if of.entries != nil {
			all[i].Entries = of.entries(s)
		}
	}
	return all
}

// SettingDiff is a setting, or an entry of one, that a level sets otherwise than
// before. Was and Is are what held and what holds: the same when only who sets it is
// another, which WasFrom and IsFrom tell.
type SettingDiff struct {
	Key, Entry      string
	Was, Is         any
	WasFrom, IsFrom SettingsLevel
}

// DiffSettings is what the nearest level sets otherwise after a change than before
// it, in the order the settings are shown.
func DiffSettings(before, after []LevelSettings) []SettingDiff {
	var diff []SettingDiff
	add := func(key, entry string, was, is SettingInForce[any]) {
		if !reflect.DeepEqual(was.Own, is.Own) {
			diff = append(diff, SettingDiff{
				Key: key, Entry: entry, Was: was.Value, Is: is.Value,
				// an entry no level sets is not there, and has no level
				WasFrom: cmp.Or(was.From.Level, SettingsDefault), IsFrom: cmp.Or(is.From.Level, SettingsDefault),
			})
		}
	}
	was, is := ResolveSettings(before).All(), ResolveSettings(after).All()
	for i := range is {
		key := is[i].Spec.Key
		add(key, "", was[i].SettingInForce, is[i].SettingInForce)
		entries := maps.Clone(was[i].Entries)
		maps.Copy(entries, is[i].Entries)
		for _, entry := range sortedKeys(entries) {
			add(key, entry, was[i].Entries[entry], is[i].Entries[entry])
		}
	}
	return diff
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

// SettingTrackers is the key of Settings.Trackers.
const SettingTrackers = "trackers"

// maxStoredSettings are the most bytes of the settings of a level: what a TEXT
// column holds in every database.
const maxStoredSettings = 1<<16 - 1

// maxStoredAlike are the most bytes of those of them that a bot token may change, and of
// all others.
const maxStoredAlike = maxStoredSettings / 2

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
	// hides: its values may hold a password, and are not logged
	hides bool
	// unread is what is set where the value stored cannot be read: the strictest there
	// is, nil for as if it were not set
	unread any
	// entries are those in force of a setting that is a list, nil for another
	entries func(SettingsInForce) map[string]SettingInForce[any]
	// most is what others than the admins of the server set at most, nil for no such
	// limit
	most func(*ServerSettings) int64
	// byDefault is what holds when nobody sets it, of the type of the Setting
	byDefault any
	// needs is who may set the value given, where not everybody may who changes the
	// setting
	needs func(value any, server *ServerSettings) (SettingRight, error)
}

// single is a setting of a single value, which read tells of the JSON of a change,
// or what is wrong with it.
func single[T any](spec SettingSpec, byDefault T, read func(json.RawMessage) (T, error)) Setting[T] {
	return Setting[T]{register(&setting{
		spec:      spec,
		byDefault: byDefault,
		validate: func(value json.RawMessage) error {
			_, err := read(value)
			return err
		},
		load: func(s *Settings, value json.RawMessage) error {
			is, err := read(value)
			if err != nil {
				return fmt.Errorf("not a value this server knows: %w", err)
			}
			s.set(spec.Key, is)
			return nil
		},
		// stored as it is read, not as it was written: it is of one version then
		merge: func(_, change json.RawMessage) (json.RawMessage, error) {
			if isNull(change) {
				return nil, nil
			}
			is, err := read(change)
			if err != nil {
				return nil, err
			}
			return json.Marshal(is)
		},
	})}
}

// replace is the merge of a setting this server does not know.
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
	// Failing: its head pipeline runs, and will end red by what failed of it
	// already, see MainBreak.Excuses.
	Failing bool
	// Settings are those of its repo, inherited ones too.
	Settings SettingsInForce
}

func settingOf(key string) *setting {
	i := slices.IndexFunc(settings, func(s *setting) bool { return s.spec.Key == key })
	if i < 0 {
		return nil
	}
	return settings[i]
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
// read, as that of a newer server, is not set, or as strict as it can be, and the error
// tells of it; a key this server does not know is passed over.
func ReadSettings(level SettingsLevel, stored string) (Settings, error) {
	var s Settings
	values, err := storedSettings(stored)
	errs := []error{err}
	for _, of := range settings {
		if err != nil {
			of.setUnread(&s, level)
		} else if value := values[of.spec.Key]; !isNull(value) {
			if err := of.load(&s, value); err != nil {
				of.setUnread(&s, level)
				errs = append(errs, fmt.Errorf("%s: %w", of.spec.Key, err))
			}
		}
	}
	return s, errors.Join(errs...)
}

// setUnread sets it as it is where it is set and cannot be read.
func (of *setting) setUnread(s *Settings, level SettingsLevel) {
	if of.unread != nil && of.spec.at(level) != nil {
		s.set(of.spec.Key, of.unread)
	}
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

// SettingsStale is of a change made for other settings than those the level has now.
type SettingsStale struct {
	// Now are the levels as they are.
	Now []LevelSettings
}

func (e *SettingsStale) Error() string { return "the settings were changed meanwhile" }

// ErrSettingRight is of a setting that somebody with more rights changes.
var ErrSettingRight = errors.New("you may not change it")

// Validate tells what is wrong with the first, by key, that cannot be taken at the
// level of the server from somebody with the right there.
func (p SettingsPatch) Validate(level SettingsLevel, right SettingRight, server *ServerSettings) error {
	for _, key := range sortedKeys(p) {
		of := settingOf(key)
		if of == nil {
			return fmt.Errorf("%.100q: no such setting, there are: %s", key, strings.Join(SettingKeys(), ", "))
		}
		at := of.spec.at(level)
		switch {
		case at == nil && level == SettingsOrg:
			return fmt.Errorf("%s: is set for each repository, not for an organization", key)
		case at == nil:
			return fmt.Errorf("%s: is not set of %s", key, level)
		case !at.Change.Within(right):
			return fmt.Errorf("%s: %w", key, ErrSettingRight)
		case isNull(p[key]):
			continue
		}
		if err := of.validate(p[key]); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if of.needs == nil {
			continue
		}
		var is Settings
		if err := of.load(&is, p[key]); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if needed, err := of.needs(is.values[key], server); !needed.Within(right) {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// ErrSettingToken is of a setting only people change.
var ErrSettingToken = errors.New("no bot token changes it")

// ForToken tells whether a bot token may change all of the settings, of a repo, and
// whom to ask when not. The rest Validate tells.
func (p SettingsPatch) ForToken() error {
	for _, key := range sortedKeys(p) {
		of := settingOf(key)
		if of == nil || of.spec.Token {
			continue
		}
		admin := "repo"
		if at := of.spec.at(SettingsRepo); at != nil && at.Change == SettingForServerAdmins {
			admin = "server"
		}
		return fmt.Errorf("%s: %w: ask an admin of the %s", key, ErrSettingToken, admin)
	}
	return nil
}

// Told is the patch as it may be logged.
func (p SettingsPatch) Told() map[string]string {
	told := make(map[string]string, len(p))
	for key, value := range p {
		told[key] = string(value)
		if of := settingOf(key); of != nil && of.hides && !isNull(value) {
			told[key] = "(not told)"
		}
	}
	return told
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
// newer server stored there stays. Where what is stored cannot be read nothing is
// changed: the other settings there would be lost.
func (p SettingsPatch) Apply(stored string) (string, error) {
	values, err := storedSettings(stored)
	if err != nil {
		return "", &SettingError{fmt.Errorf("the settings stored cannot be read, and changing one would lose the others: %w", err)}
	}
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
	if err := p.checkSize(values); err != nil {
		return "", err
	}
	next, err := json.Marshal(values)
	return string(next), err
}

// checkSize limits what the settings take that a bot token may change, and all others,
// each on its own, so that both fit: a refusal tells who asks nothing of settings they
// do not see. Only what the patch changes is checked.
func (p SettingsPatch) checkSize(values map[string]json.RawMessage) error {
	byToken := func(key string) bool {
		of := settingOf(key)
		return of != nil && of.spec.Token
	}
	for _, token := range []bool{true, false} {
		if !slices.ContainsFunc(sortedKeys(p), func(key string) bool { return byToken(key) == token }) {
			continue
		}
		some := make(map[string]json.RawMessage, len(values))
		for key, value := range values {
			if byToken(key) == token {
				some[key] = value
			}
		}
		if stored, err := json.Marshal(some); err != nil {
			return err
		} else if len(stored) > maxStoredAlike {
			return &SettingError{fmt.Errorf("%s: too long: want %d bytes at most, with the settings like it", strings.Join(sortedKeys(p), ", "), maxStoredAlike)}
		}
	}
	return nil
}

func sortedKeys[M ~map[string]V, V any](m M) []string { return slices.Sorted(maps.Keys(m)) }

func isNull(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) == 0 || bytes.Equal(value, []byte("null"))
}

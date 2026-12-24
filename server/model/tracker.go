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
	"iter"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxTrackers are the most trackers one level sets.
	MaxTrackers = 50
	// MaxTickets are the most tickets told of one title and branch.
	MaxTickets = 8

	maxTrackerURL   = 512
	minTicketPrefix = 2
	maxTicketPrefix = 10
	maxTicketNumber = 7 // digits

	trackerKey    = "{key}"
	trackerNumber = "{number}"
)

// Tracker is where the tickets of a prefix are. The server only makes links of
// it, it asks a tracker nothing.
type Tracker struct {
	// URL is the address of a ticket, with {key} for the whole key or {number} for
	// its number.
	URL string `json:"url,omitempty"`
	// Off: the prefix is of no tracker, whatever is inherited.
	Off bool `json:"off,omitempty"`
}

// trackersInForce are the trackers as All tells them: one that is off by default is
// inherited of nobody.
func trackersInForce(in SettingsInForce) map[string]SettingInForce[any] {
	all := make(map[string]SettingInForce[any], len(in.Trackers))
	for prefix, is := range in.Trackers {
		told := SettingInForce[any]{Value: is.Value, From: is.From}
		if is.Own != nil {
			told.Own = new(any(*is.Own))
		}
		if !is.Inherited.Off {
			told.Inherited = is.Inherited
		}
		all[prefix] = told
	}
	return all
}

// Ticket is a ticket a title or the name of a branch names.
type Ticket struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

// trackersSetting is the list of the trackers, by the prefix of their tickets.
func trackersSetting() *setting {
	return &setting{
		spec: SettingSpec{
			Key: SettingTrackers, Section: sectionPulls, Title: "Task links", Type: SettingMap, Levels: ofPulls, Holds: HoldsAtOnce, Token: true,
			About: "A ticket named in the title or the branch of a pull request becomes a link: the address of the tracker by the prefix of its keys.",
			Words: []string{"tracker", "jira", "ticket", "issue", "link"},
		},
		judges:  true,
		entries: trackersInForce,
		validate: func(value json.RawMessage) error {
			entries, err := trackerEntries(value)
			if err != nil {
				return err
			}
			for _, prefix := range sortedKeys(entries) {
				if isTicketPrefix(prefix) && isNull(entries[prefix]) {
					continue
				}
				if _, err := readTracker(prefix, entries[prefix], true); err != nil {
					return err
				}
			}
			return nil
		},
		load: func(s *Settings, value json.RawMessage) error {
			entries, err := trackerEntries(value)
			if err != nil {
				return err
			}
			var errs []error
			s.Trackers = make(map[string]Tracker, len(entries))
			for _, prefix := range sortedKeys(entries) {
				t, err := readTracker(prefix, entries[prefix], false)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				s.Trackers[prefix] = t
			}
			return errors.Join(errs...)
		},
		merge: mergeEntries(MaxTrackers),
	}
}

func trackerEntries(value json.RawMessage) (map[string]json.RawMessage, error) {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(value, &entries); err != nil {
		return nil, errors.New(`want an object of trackers by the prefix of their tickets: {"ABC": {"url": "https://…/{key}"}}, or null to inherit them all`)
	}
	return entries, nil
}

// readTracker reads one of the list. A strict read takes no field it does not
// know, as a mistake in one is not to be stored.
func readTracker(prefix string, value json.RawMessage, strict bool) (Tracker, error) {
	var t Tracker
	if !isTicketPrefix(prefix) {
		return t, fmt.Errorf("%.100q: want a prefix of %d to %d capitals and digits, a capital first", prefix, minTicketPrefix, maxTicketPrefix)
	}
	d := json.NewDecoder(bytes.NewReader(value))
	if strict {
		d.DisallowUnknownFields()
	}
	if err := d.Decode(&t); err != nil || t.Off == (t.URL != "") {
		return Tracker{}, fmt.Errorf(`%s: want {"url": "https://…/{key}"}, {"off": true} for no tracker, or null to inherit it`, prefix)
	}
	if t.Off {
		return t, nil
	}
	if err := checkTrackerURL(t.URL); err != nil {
		return Tracker{}, fmt.Errorf("%s: url: %w", prefix, err)
	}
	return t, nil
}

func isTicketPrefix(prefix string) bool {
	if len(prefix) < minTicketPrefix || len(prefix) > maxTicketPrefix || !isCapital(prefix[0]) {
		return false
	}
	for i := range len(prefix) {
		if !isCapital(prefix[i]) && !isDigit(prefix[i]) {
			return false
		}
	}
	return true
}

func isCapital(b byte) bool { return b >= 'A' && b <= 'Z' }
func isDigit(b byte) bool   { return b >= '0' && b <= '9' }

// checkTrackerURL tells what is wrong with the address of a tracker: whoever sees
// the repo is given it to open. The host is all in it, only what follows depends
// on the ticket.
func checkTrackerURL(address string) error {
	if len(address) > maxTrackerURL {
		return fmt.Errorf("want %d bytes at most", maxTrackerURL)
	}
	// a browser takes a backslash for a slash, and may drop what is not seen
	if strings.ContainsFunc(address, func(r rune) bool { return r == '\\' || !unicode.IsGraphic(r) || unicode.IsSpace(r) }) {
		return errors.New("want no spaces, control characters or backslashes")
	}
	rest := strings.NewReplacer(trackerKey, "", trackerNumber, "").Replace(address)
	if rest == address {
		return fmt.Errorf("want %s where the key of the ticket goes, or %s for its number", trackerKey, trackerNumber)
	}
	if strings.ContainsAny(rest, "{}") {
		return fmt.Errorf("want no braces but %s and %s", trackerKey, trackerNumber)
	}
	u, err := url.Parse(address)
	if err != nil {
		return errors.New("not an address")
	}
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return errors.New("want an http or https address")
	case u.Hostname() == "":
		return errors.New("want an address with a host")
	case u.User != nil:
		return errors.New("want no user or password in it")
	case strings.ContainsAny(u.Host, "{}"):
		return errors.New("want the ticket after the host, not in it")
	}
	return nil
}

func (t *Tracker) ticket(key, number string) Ticket {
	return Ticket{Key: key, URL: strings.NewReplacer(trackerKey, key, trackerNumber, number).Replace(t.URL)}
}

// Tickets are those of the trackers that hold which the title or the branch
// names, each once, those of the title first, MaxTickets at most. A title is
// prose, where only a key in capitals is meant as one; the name of a branch is
// often all in small letters.
func (s *SettingsInForce) Tickets(title, branch string) []Ticket {
	if len(s.Trackers) == 0 {
		return nil
	}
	var tickets []Ticket
	take := func(text string, anyCase bool) {
		for prefix, number := range ticketsIn(text) {
			if anyCase {
				prefix = strings.ToUpper(prefix)
			}
			t := s.Trackers[prefix].Value
			key := prefix + "-" + number
			if t.URL == "" || len(tickets) == MaxTickets || slices.ContainsFunc(tickets, func(t Ticket) bool { return t.Key == key }) {
				continue
			}
			tickets = append(tickets, t.ticket(key, number))
		}
	}
	take(title, false)
	take(branch, true)
	return tickets
}

// MayNameTicket tells whether the text names a ticket if there is a tracker of
// its prefix: of one that does not no settings are to be read.
func MayNameTicket(text string) bool {
	for range ticketsIn(text) {
		return true
	}
	return false
}

// ticketsIn are what looks like the key of a ticket in the text, by prefix, as it
// is written, and number: a word, a dash and a number that ends there. A date, a
// version and the like go on with more digits: they name no ticket.
func ticketsIn(text string) iter.Seq2[string, string] {
	return func(yield func(prefix, number string) bool) {
		for i := range len(text) {
			if text[i] != '-' {
				continue
			}
			start, end := i, i+1
			for start > 0 && isWordByte(text[start-1]) {
				start--
			}
			for end < len(text) && isDigit(text[end]) {
				end++
			}
			prefix, number := text[start:i], text[i+1:end]
			if len(prefix) < minTicketPrefix || len(prefix) > maxTicketPrefix || isDigit(prefix[0]) ||
				number == "" || number[0] == '0' || len(number) > maxTicketNumber {
				continue
			}
			before, _ := utf8.DecodeLastRuneInString(text[:start])
			after, _ := utf8.DecodeRuneInString(text[end:])
			if unicode.IsLetter(before) || unicode.IsLetter(after) || goesOn(text[end:]) {
				continue
			}
			if !yield(prefix, number) {
				return
			}
		}
	}
}

func goesOn(rest string) bool {
	return len(rest) > 1 && (rest[0] == '-' || rest[0] == '.') && isDigit(rest[1])
}

func isWordByte(b byte) bool { return isCapital(b) || isDigit(b) || b >= 'a' && b <= 'z' }

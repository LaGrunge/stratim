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

package constraint

import (
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
)

// UnmetKind is the condition a when fails on.
type UnmetKind string

// The kinds, the one furthest from a match first.
const (
	UnmetEvent    UnmetKind = "event"
	UnmetBranch   UnmetKind = "branch"
	UnmetCron     UnmetKind = "cron"
	UnmetOther    UnmetKind = "other"
	UnmetEvaluate UnmetKind = "evaluate"
)

var unmetOrder = []UnmetKind{UnmetEvent, UnmetBranch, UnmetCron, UnmetOther, UnmetEvaluate}

// Unmet is why a when does not match: the condition its closest constraints
// fail on, and what those ask for.
type Unmet struct {
	Kind UnmetKind
	// Want are the events, branches or names of crons asked for, or the
	// expressions of evaluate: one of them would do.
	Want []string
	// Except are the branches or names of crons left out.
	Except []string
}

// Closer tells whether u is closer to a match than the other: a nil one is
// the furthest.
func (u *Unmet) Closer(other *Unmet) bool {
	return u != nil && (other == nil || slices.Index(unmetOrder, u.Kind) > slices.Index(unmetOrder, other.Kind))
}

// Add takes what the other of the same kind asks for, too.
func (u *Unmet) Add(other *Unmet) {
	add := func(to *[]string, from []string) {
		for _, s := range from {
			if !slices.Contains(*to, s) {
				*to = append(*to, s)
			}
		}
	}
	add(&u.Want, other.Want)
	add(&u.Except, other.Except)
}

// Closest is the reason closest to a match, with those of its kind.
func Closest(reasons []*Unmet) *Unmet {
	var closest *Unmet
	for _, u := range reasons {
		switch {
		case u.Closer(closest):
			closest = &Unmet{Kind: u.Kind}
			closest.Add(u)
		case u != nil && u.Kind == closest.Kind:
			closest.Add(u)
		}
	}
	return closest
}

// Unmet tells why Match is false; nil when it matches.
func (when *When) Unmet(m metadata.Metadata, global bool, env map[string]string) (*Unmet, error) {
	if match, err := when.Match(m, global, env); match || err != nil {
		return nil, err
	}
	reasons := make([]*Unmet, 0, len(when.Constraints))
	for _, c := range when.Constraints {
		u, err := c.unmet(m, global, env)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, u)
	}
	if closest := Closest(reasons); closest != nil {
		return closest, nil
	}
	return &Unmet{Kind: UnmetOther}, nil
}

func (c *Constraint) unmet(m metadata.Metadata, global bool, env map[string]string) (*Unmet, error) {
	if len(c.Event) > 0 && !slices.Contains(c.Event, string(m.Curr.Event)) {
		return &Unmet{Kind: UnmetEvent, Want: c.Event}, nil
	}
	if m.Curr.Event != metadata.EventTag && !c.Branch.Match(m.Curr.Commit.Branch) {
		return &Unmet{Kind: UnmetBranch, Want: c.Branch.Include, Except: c.Branch.Exclude}, nil
	}
	if m.Curr.Event == metadata.EventCron && !c.Cron.Match(m.Curr.Cron) {
		return &Unmet{Kind: UnmetCron, Want: c.Cron.Include, Except: c.Cron.Exclude}, nil
	}
	if match, err := c.match(m, global, env, true); err != nil {
		return nil, err
	} else if !match {
		return &Unmet{Kind: UnmetOther}, nil
	}
	return &Unmet{Kind: UnmetEvaluate, Want: []string{c.Evaluate}}, nil
}

// Crons are the names of crons the when asks for, as they are written, patterns
// too.
func (when *When) Crons() []string {
	var names []string
	for _, c := range when.Constraints {
		if len(c.Event) > 0 && !slices.Contains(c.Event, string(metadata.EventCron)) {
			continue
		}
		for _, name := range c.Cron.Include {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

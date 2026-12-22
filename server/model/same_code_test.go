// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameCode(t *testing.T) {
	var (
		head  = strings.Repeat("a", 40)
		head2 = strings.Repeat("b", 40)
		// the head merged with two states of the target branch
		merge  = strings.Repeat("c", 40)
		merge2 = strings.Repeat("d", 40)
	)
	built := func(commit string) *Workflow { return &Workflow{BuiltCommit: commit} }

	runs := map[string]struct {
		a, b string
		want SameCodeAnswer
	}{
		"same commit":                   {head, head, SameCodeYes},
		"another commit":                {head, head2, SameCodeNo},
		"merged with the same base":     {merge, merge, SameCodeYes},
		"merged with a base that moved": {merge, merge2, SameCodeNo},
		"the head and a merge":          {head, merge, SameCodeNo},
		"SHA-256":                       {strings.Repeat("a", 64), strings.Repeat("a", 64), SameCodeYes},
		"none told, as of old rows":     {"", "", SameCodeUnknown},
		"one not told":                  {"", head, SameCodeUnknown},
		"both unknown":                  {BuiltCommitUnknown, BuiltCommitUnknown, SameCodeUnknown},
		"one unknown":                   {BuiltCommitUnknown, head, SameCodeUnknown},
	}
	// the event changes nothing: no commit told is unknown on each
	pipelines := map[string]*Pipeline{
		"fork":            {Event: EventPull, Commit: head, FromFork: true},
		"restart of pull": {Event: EventPull, Commit: head, Parent: 1},
	}
	for _, event := range []WebhookEvent{
		EventPush, EventCron, EventDeploy, EventManual, EventTag, EventRelease, EventPull, EventPullClosed, EventPullMetadata,
	} {
		pipelines[string(event)] = &Pipeline{Event: event, Commit: head}
	}
	for pipelineName, p := range pipelines {
		for runName, c := range runs {
			t.Run(pipelineName+"/"+runName, func(t *testing.T) {
				assert.Equal(t, c.want, SameCode(p, built(c.a), p, built(c.b)))
				assert.Equal(t, c.want, SameCode(p, built(c.b), p, built(c.a)), "the other way round")
			})
		}
	}
}

func TestBuiltCodeCommit(t *testing.T) {
	keys := make(map[string]string)
	for _, commit := range []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("a", 64)} {
		key, known := BuiltCode(&Pipeline{}, &Workflow{BuiltCommit: commit})
		assert.True(t, known, commit)
		assert.Len(t, key, 64)
		assert.Empty(t, keys[key], "the key of another")
		keys[key] = commit
	}
	for _, commit := range []string{
		"", BuiltCommitUnknown, strings.Repeat("a", 39), strings.Repeat("a", 41), strings.Repeat("a", 63), strings.Repeat("a", 65),
		strings.Repeat("g", 40), strings.Repeat("a", 40) + "\n",
	} {
		key, known := BuiltCode(&Pipeline{Event: EventPush, Commit: strings.Repeat("a", 40)}, &Workflow{BuiltCommit: commit})
		assert.False(t, known, "%q", commit)
		assert.Empty(t, key, "%q", commit)
	}
}

func TestBuiltCodeCheckouts(t *testing.T) {
	sha, sha2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	x := CheckoutRepo{Name: "X", Repo: "o/x", Ref: "main", Fallback: "dev", SHA: sha}
	y := CheckoutRepo{Name: "Y", Repo: "o/y", Ref: "main", SHA: sha2}
	changed := func(c CheckoutRepo, change func(*CheckoutRepo)) *CheckoutRepo {
		change(&c)
		return &c
	}
	run := &Workflow{BuiltCommit: strings.Repeat("a", 40)}
	list := func(c ...*CheckoutRepo) *Pipeline { return &Pipeline{Checkout: c} }
	of := list(&x, &y)

	for name, c := range map[string]struct {
		p    *Pipeline
		want SameCodeAnswer
	}{
		"the same":           {list(&x, &y), SameCodeYes},
		"in another order":   {list(&y, &x), SameCodeYes},
		"named otherwise":    {list(changed(x, func(c *CheckoutRepo) { c.Name = "Z" }), &y), SameCodeYes},
		"another revision":   {list(changed(x, func(c *CheckoutRepo) { c.SHA = sha2 }), &y), SameCodeNo},
		"another repository": {list(changed(x, func(c *CheckoutRepo) { c.Repo = "o/z" }), &y), SameCodeNo},
		"another ref":        {list(changed(x, func(c *CheckoutRepo) { c.Ref = "stable" }), &y), SameCodeNo},
		"another fallback":   {list(changed(x, func(c *CheckoutRepo) { c.Fallback = "" }), &y), SameCodeNo},
		"revisions swapped": {list(changed(x, func(c *CheckoutRepo) { c.SHA = sha2 }),
			changed(y, func(c *CheckoutRepo) { c.SHA = sha })), SameCodeNo},
		"one less":         {list(&x), SameCodeNo},
		"none":             {list(), SameCodeNo},
		"without revision": {list(&x, changed(y, func(c *CheckoutRepo) { c.SHA = "" })), SameCodeUnknown},
		"nil":              {list(&x, nil), SameCodeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			before := slices.Clone(c.p.Checkout)
			assert.Equal(t, c.want, SameCode(of, run, c.p, run))
			assert.Equal(t, before, c.p.Checkout, "not sorted in place")
		})
	}
}

// Keys are stored: one that changes here needs another builtCodeVersion.
func TestBuiltCodeStays(t *testing.T) {
	key, known := BuiltCode(
		&Pipeline{Checkout: []*CheckoutRepo{{Repo: "o/x", Ref: "main", Fallback: "dev", SHA: strings.Repeat("1", 40)}}},
		&Workflow{BuiltCommit: strings.Repeat("a", 40)},
	)
	assert.True(t, known)
	assert.Equal(t, "6d0211859e336623e26e904845ea2b672f792f507915b08174a397d27190cc16", key)
}

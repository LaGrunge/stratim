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
	push := func(commit string) *Pipeline { return &Pipeline{Event: EventPush, Commit: commit} }
	cron := func(commit string) *Pipeline { return &Pipeline{Event: EventCron, Commit: commit} }
	pull := func(commit string) *Pipeline {
		return &Pipeline{Event: EventPull, Commit: commit, Ref: "refs/pull/7/merge"}
	}
	fork := func(commit string) *Pipeline {
		return &Pipeline{Event: EventPull, Commit: commit, Ref: "refs/pull/7/merge", FromFork: true}
	}
	restartOf := func(p *Pipeline) *Pipeline {
		restarted := *p
		restarted.Parent = 1
		return &restarted
	}
	checkout := func(p *Pipeline, sha string) *Pipeline {
		p.Checkout = []*CheckoutRepo{{Repo: "a/b", Ref: "main", SHA: sha}}
		return p
	}
	built := func(commit string) *Workflow { return &Workflow{BuiltCommit: commit} }

	for name, c := range map[string]struct {
		a    *Pipeline
		aRun *Workflow
		b    *Pipeline
		bRun *Workflow
		want SameCodeAnswer
	}{
		"push":                                   {push(head), built(head), push(head), built(head), SameCodeYes},
		"push, another commit":                   {push(head), built(head), push(head2), built(head2), SameCodeNo},
		"push, old rows":                         {push(head), built(""), push(head), built(""), SameCodeYes},
		"push, an old row and a new one":         {push(head), built(""), push(head), built(head), SameCodeYes},
		"push, its clone took a later commit":    {push(head), built(head), push(head), built(head2), SameCodeNo},
		"push and cron of one commit":            {push(head), built(""), cron(head), built(""), SameCodeYes},
		"push, no commit":                        {push(""), built(""), push(""), built(""), SameCodeUnknown},
		"push, a short commit":                   {push(head[:8]), built(""), push(head), built(""), SameCodeUnknown},
		"pull request, same base":                {pull(head), built(merge), pull(head), built(merge), SameCodeYes},
		"pull request, base moved":               {pull(head), built(merge), pull(head), built(merge2), SameCodeNo},
		"pull request, restarted":                {pull(head), built(merge), restartOf(pull(head)), built(merge), SameCodeYes},
		"pull request, restarted, base moved":    {pull(head), built(merge), restartOf(pull(head)), built(merge2), SameCodeNo},
		"pull request, its head built":           {pull(head), built(head), pull(head), built(head), SameCodeYes},
		"pull request, head and merge":           {pull(head), built(head), pull(head), built(merge), SameCodeNo},
		"pull request, old rows":                 {pull(head), built(""), pull(head), built(""), SameCodeUnknown},
		"pull request, an old row and a new one": {pull(head), built(""), pull(head), built(head), SameCodeUnknown},
		"pull request and push of its head":      {pull(head), built(head), push(head), built(""), SameCodeYes},
		"fork, same base":                        {fork(head), built(merge), fork(head), built(merge), SameCodeYes},
		"fork, base moved":                       {fork(head), built(merge), fork(head), built(merge2), SameCodeNo},
		"fork, old rows":                         {fork(head), built(""), fork(head), built(""), SameCodeUnknown},
		"same checkout":                          {checkout(push(head), merge), built(head), checkout(push(head), merge), built(head), SameCodeYes},
		"a checkout moved":                       {checkout(push(head), merge), built(head), checkout(push(head), merge2), built(head), SameCodeUnknown},
		"a checkout only one has":                {push(head), built(head), checkout(push(head), merge), built(head), SameCodeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, SameCode(c.a, c.aRun, c.b, c.bRun))
			assert.Equal(t, c.want, SameCode(c.b, c.bRun, c.a, c.aRun), "the other way round")
		})
	}
}

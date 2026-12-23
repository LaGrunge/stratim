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
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestScopePathsRandom: whatever pushes, restarts, approvals, deletions and
// webhooks lost, late or sent twice come in whatever order, a pipeline that
// passes tells that each directory passed its workflow as it is at that commit.
func TestScopePathsRandom(t *testing.T) {
	for _, of := range []struct {
		tells bool // the forge tells the commit before a push
		steps int
		fails float64 // of the workflows; 0 for another share each time
		runs  uint64
	}{
		{true, 60, 0, 1600},
		{true, 400, 0.93, 15},
		{false, 60, 0, 1600},
		{false, 400, 0.93, 15},
	} {
		runs := of.runs
		if testing.CoverMode() != "" {
			runs = max(1, runs/10) // the counters make it many times slower
		}
		for seed := range runs {
			b := newRandomBranch(seed, of.tells, of.fails)
			for range of.steps {
				b.step()
				require.Empty(t, b.wrong, "forge tells %v, seed %d: %v", of.tells, seed, b.log)
			}
		}
	}
}

// Three directories have a workflow each, the last one has none.
const (
	testedDirs = 3
	dirs       = testedDirs + 1
)

// tree is the version of each directory at a commit.
type tree [dirs]int

type randomRun struct {
	*Pipeline
	workflows, failed []int
	ended             bool
}

type randomPush struct {
	commit, before string
	files          []string
	unknown, skip  bool
}

type randomBranch struct {
	*rand.Rand
	tells   bool
	fails   float64
	trees   map[string]tree
	commits []string
	head    string
	clock   int64
	number  int64
	tested  map[[2]int]bool // the versions of a directory that passed
	runs    []*randomRun
	unrun   []*UnrunPush
	late    []randomPush
	log     []string
	wrong   string
}

func newRandomBranch(seed uint64, tells bool, fails float64) *randomBranch {
	b := &randomBranch{
		Rand: rand.New(rand.NewPCG(seed, 0)), tells: tells, fails: fails, //nolint:gosec // the same each time
		head: "c0", trees: map[string]tree{"c0": {}}, commits: []string{"c0"}, tested: make(map[[2]int]bool),
	}
	if fails == 0 {
		b.fails = 0.15 + b.Float64()/2
	}
	return b
}

func (b *randomBranch) chance(p float64) bool { return b.Float64() < p }

func (b *randomBranch) logf(format string, args ...any) {
	b.log = append(b.log, fmt.Sprintf(format, args...))
}

func (b *randomBranch) step() {
	if b.chance(0.7) {
		b.clock++ // else in the same second
	}
	switch x := b.Float64(); {
	case x < 0.45:
		b.push()
	case x < 0.5 && len(b.late) > 0:
		p := b.late[0]
		b.late = b.late[1:]
		b.webhook(p)
	case len(b.runs) == 0:
	case x < 0.8:
		b.end(b.runs[len(b.runs)-1-b.IntN(min(len(b.runs), 4))])
	case x < 0.93:
		b.restart(b.runs[b.IntN(len(b.runs))])
	case b.chance(0.6):
		b.delete(b.IntN(len(b.runs)))
	}
}

func (b *randomBranch) push() {
	p := randomPush{before: b.head, skip: b.chance(0.12)}
	if b.tells && b.chance(0.06) {
		p.unknown = true
		b.head = b.commits[b.IntN(len(b.commits))] // forced, back to an old one
	} else {
		at := b.trees[b.head]
		for range 1 + b.IntN(2) {
			d := b.IntN(dirs)
			at[d] = len(b.commits)
			p.files = append(p.files, fmt.Sprint(d))
		}
		b.head = fmt.Sprintf("c%d", len(b.commits))
		b.commits, b.trees[b.head] = append(b.commits, b.head), at
	}
	p.commit = b.head
	if !b.tells {
		p.before = "" // nor is it known then that a webhook is missing
		b.webhook(p)
		return
	}
	switch x := b.Float64(); {
	case x < 0.04:
		b.logf("%s lost", p.commit)
	case x < 0.1:
		b.logf("%s late", p.commit)
		b.late = append(b.late, p)
	case x < 0.13:
		b.webhook(p)
		b.webhook(p)
	default:
		b.webhook(p)
	}
}

func (b *randomBranch) keepUnrun(p randomPush, passed bool) {
	id := int64(1)
	if n := len(b.unrun); n > 0 {
		id = b.unrun[n-1].ID + 1
	}
	b.unrun = append(b.unrun, &UnrunPush{ID: id, Commit: p.commit, Before: p.before, FilesUnknown: p.unknown, ChangedFiles: p.files, Created: b.clock, Passed: passed})
	b.unrun = b.unrun[max(0, len(b.unrun)-MaxUnrunPushes):]
}

func (b *randomBranch) webhook(p randomPush) {
	if p.skip {
		b.logf("%s skipped", p.commit)
		b.keepUnrun(p, false)
		return
	}
	var before []*Pipeline
	for _, r := range slices.Backward(b.runs) {
		if len(before) <= MaxOpenPushes {
			before = append(before, r.Pipeline)
		}
	}
	b.number++
	run := &randomRun{Pipeline: &Pipeline{Number: b.number, Created: b.clock, Commit: p.commit, ChangedFiles: p.files, Status: StatusRunning}}
	run.PathScope = ScopePaths(PathScope{Before: p.before, FilesUnknown: p.unknown}, before, b.unrun)
	b.filter(run)
	b.logf("#%d of %s on %q changes %v runs %v: %+v", run.Number, p.commit, p.before, p.files, run.workflows, *run.PathScope)
	if len(run.workflows) == 0 {
		b.keepUnrun(p, true)
		b.passed(p.commit)
		return
	}
	if b.chance(0.1) {
		run.Status = StatusBlocked
	}
	b.runs = append(b.runs, run)
}

// filter sets the workflows whose path matches.
func (b *randomBranch) filter(r *randomRun) {
	var pushes []*Pipeline
	for _, p := range b.runs {
		if slices.Contains(r.PathScope.Since, p.Number) {
			pushes = append(pushes, p.Pipeline)
		}
	}
	var unrun []*UnrunPush
	for _, p := range b.unrun {
		if slices.Contains(r.PathScope.Unrun, p.ID) {
			unrun = append(unrun, p)
		}
	}
	scope := *r.PathScope
	open := scope.Open(pushes, unrun)
	r.PathScope, r.workflows = &scope, nil
	for d := range testedDirs {
		f := fmt.Sprint(d)
		if open.Everything || slices.Contains(r.ChangedFiles, f) || slices.Contains(open.ChangedFiles, f) {
			r.workflows = append(r.workflows, d)
		}
	}
}

func (b *randomBranch) end(r *randomRun) {
	if r.ended {
		return
	}
	if r.Status == StatusBlocked {
		b.filter(r) // approved
	}
	r.ended, r.Status = true, StatusSuccess
	for _, d := range r.workflows {
		if b.chance(b.fails) {
			r.Status, r.failed = StatusFailure, append(r.failed, d)
		} else {
			b.tested[[2]int{d, b.trees[r.Commit][d]}] = true
		}
	}
	b.logf("#%d %s", r.Number, r.Status)
	if r.Status == StatusSuccess {
		b.passed(r.Commit)
	}
}

func (b *randomBranch) restart(r *randomRun) {
	if !r.ended || r.Status == StatusSuccess {
		return
	}
	b.number++
	p := *r.Pipeline
	p.Number, p.Parent, p.Created, p.Status = b.number, r.Number, b.clock, StatusRunning
	again := &randomRun{Pipeline: &p}
	b.filter(again)
	if b.chance(0.5) && again.PathScope.Everything == "" {
		again.workflows = r.failed // of the failed ones only
	}
	b.runs = append(b.runs, again)
	b.logf("#%d restarts #%d: %v", p.Number, r.Number, again.workflows)
}

func (b *randomBranch) delete(i int) {
	r := b.runs[i]
	if !b.tells && !slices.ContainsFunc(b.runs, func(o *randomRun) bool { return o != r && o.Commit == r.Commit }) {
		return // that such a push is missing does not show
	}
	b.logf("#%d deleted", r.Number)
	b.runs = slices.Delete(b.runs, i, i+1)
}

// passed checks that all of the commit was tested.
func (b *randomBranch) passed(commit string) {
	for d := range testedDirs {
		if version := b.trees[commit][d]; version != 0 && !b.tested[[2]int{d, version}] {
			b.wrong = fmt.Sprintf("%s passed, directory %d was not tested", commit, d)
		}
	}
}

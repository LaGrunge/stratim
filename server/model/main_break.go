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
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// MainBreakRuns are the runs of a default branch, at most, that are read to
// tell whether it is broken.
const MainBreakRuns = 20

// MainGreenRuns are the runs of a broken default branch, at most, that its last
// green one is looked for in.
const MainGreenRuns = 1000

// MainBreak is a default branch that is broken: its last run is red, and one
// before it since it was green failed one of the same steps. A single red run
// may be a flake.
//
// It is kept of each repo whose default branch is broken, of the others nothing.
type MainBreak struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// Branch is the default branch it tells of: the repo may have another since.
	Branch string `xorm:"NOT NULL VARCHAR(255) 'branch'"`
	// Owner is who is to repair it, who pushed to it last: not always who broke
	// it, but somebody.
	Owner string `xorm:"NOT NULL VARCHAR(255) 'owner'"`
	// GreenAt is when its last green run was made, 0 when none was: a pipeline
	// made before may have had none of it. With none among the last MainGreenRuns
	// it is when the oldest of these was: broken at least since then.
	GreenAt int64 `xorm:"NOT NULL DEFAULT 0 'green_at'"`
	// Failed are the steps its last run failed, by FailedStep.Key, in order.
	Failed []string `xorm:"json LONGTEXT 'failed'"`
}

// TableName returns the database table name for xorm.
func (MainBreak) TableName() string {
	return "main_breaks"
}

// Equal tells whether both tell the same; nil is a branch that is not broken.
func (b *MainBreak) Equal(o *MainBreak) bool {
	if b == nil || o == nil {
		return b == o
	}
	return b.RepoID == o.RepoID && b.Branch == o.Branch && b.Owner == o.Owner && b.GreenAt == o.GreenAt && slices.Equal(b.Failed, o.Failed)
}

// FailedStep is a step that failed, and not one whose failure is ignored.
type FailedStep struct {
	PipelineID int64
	Workflow   string
	Environ    map[string]string
	Step       string
}

// Key names the step alike in every pipeline, by its workflow, of a matrix the
// one with the same variables.
func (s *FailedStep) Key() string {
	return fmt.Sprintf("%q %q %q", s.Workflow, s.Environ, s.Step)
}

// FailedSteps are the keys of the steps pipelines failed, by their ids.
type FailedSteps map[int64]map[string]bool

// Add takes a step.
func (f FailedSteps) Add(s *FailedStep) {
	if f[s.PipelineID] == nil {
		f[s.PipelineID] = make(map[string]bool)
	}
	f[s.PipelineID][s.Key()] = true
}

// RedRuns are the runs since the last green one, of those that ended green or
// red, the newest first.
func RedRuns(runs []*Pipeline) []*Pipeline {
	for i, p := range runs {
		if p.Status == StatusSuccess {
			return runs[:i]
		}
	}
	return runs
}

// NewMainBreak tells how a default branch is broken by its last runs that
// ended green or red, the newest first, MainBreakRuns at most, and the steps
// each of its RedRuns failed: nil when it is not, or nobody is to repair it.
// GreenAt is 0 when all of them are red.
func NewMainBreak(runs []*Pipeline, failed FailedSteps) *MainBreak {
	red := RedRuns(runs)
	if len(red) < 2 { //nolint:mnd
		return nil
	}
	last := failed[red[0].ID]
	b := &MainBreak{RepoID: red[0].RepoID, Branch: red[0].Branch, Failed: slices.Sorted(maps.Keys(last))}
	if len(red) < len(runs) {
		b.GreenAt = runs[len(red)].Created
	}
	confirmed := false
	for i, p := range red {
		if i > 0 {
			for step := range failed[p.ID] {
				confirmed = confirmed || last[step]
			}
		}
		// a restart is no push, and a bot repairs nothing
		if by := cmp.Or(p.Sender, p.Author); b.Owner == "" && p.Parent == 0 && !IsBot(by) {
			b.Owner = by
		}
	}
	if !confirmed || b.Owner == "" {
		return nil
	}
	return b
}

// MayBlameMain tells whether the default branch of the repo may be why the pull
// request is red.
func (p *Pull) MayBlameMain(repo *Repo) bool {
	return p.State == PullOpen && p.BaseRef != "" && p.BaseRef == repo.Branch && p.HeadStatus.Failed()
}

// OwnerFor is who is to repair the default branch for the pull request to pass,
// one that MayBlameMain: it failed only steps, given by their keys, that the
// branch fails too, in a pipeline that may have had that of it. Else empty.
func (b *MainBreak) OwnerFor(p *Pull, failed map[string]bool) string {
	if b == nil || len(failed) == 0 || p.HeadCreatedAt <= b.GreenAt {
		return ""
	}
	for step := range failed {
		if _, of := slices.BinarySearch(b.Failed, step); !of {
			return ""
		}
	}
	return b.Owner
}

// IsBot tells whether the login is one a forge gives its bots.
func IsBot(login string) bool {
	return strings.HasSuffix(login, "[bot]")
}

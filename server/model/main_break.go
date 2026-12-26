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
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// MainBreakRuns are the last runs of a branch or a cron, at most, that are
	// read to tell whether it is broken; MainBreakLook those looked back through
	// for the first one of the break, when all of these are of it.
	MainBreakRuns = 20
	MainBreakLook = 200
	// MainGreenRuns are the last pipelines of a broken one, at most, that its last
	// green one is looked for in.
	MainGreenRuns = 1000
	// MaxSuspects are the pushes told of as those that may have broken it.
	MaxSuspects = 20

	maxSuspectTitle = 200
)

// MainBreakKind is what a MainBreak is of.
type MainBreakKind string

const (
	MainBreakBranch MainBreakKind = "branch"
	MainBreakCron   MainBreakKind = "cron"
)

// MainBreak is a default branch, or an enabled cron, whose last run that ended
// green or red is red: how it is broken, who is to repair it and what may have
// broken it.
//
// It is kept of each that is red, of the others nothing.
type MainBreak struct {
	RepoID int64         `xorm:"pk 'repo_id'"`
	Kind   MainBreakKind `xorm:"pk VARCHAR(10) 'kind'"`
	// Name is the branch's or the cron's. The repo may have another default
	// branch since.
	Name string `xorm:"pk VARCHAR(255) 'name'"`
	// Branch is the branch it runs of.
	Branch string `xorm:"NOT NULL VARCHAR(255) 'branch'"`
	// Owner is who is to repair it, who pushed to the branch last: not always who
	// broke it, but somebody; empty when only bots pushed.
	Owner string `xorm:"NOT NULL VARCHAR(255) 'owner'"`
	// Confirmed tells that a run before, since the last green one, failed the same
	// as the last: a single red run may be a flake.
	Confirmed bool `xorm:"NOT NULL DEFAULT FALSE 'confirmed'"`
	// Red is the first run of those in a row up to the last that failed the same,
	// the oldest of the MainBreakLook looked at when all did.
	Red *BreakRun `xorm:"json TEXT 'red'"`
	// Green is the last green run before, nil when none is among the last
	// MainGreenRuns.
	Green *BreakRun `xorm:"json TEXT 'green'"`
	// GreenAt is when Green was made, 0 when none was: a pipeline made before may
	// have had none of the break. With none among the last MainGreenRuns it is when
	// the oldest of these was: broken at least since then.
	GreenAt int64 `xorm:"NOT NULL DEFAULT 0 'green_at'"`
	// Suspects are the pushes to the branch after Green up to Red, the newest
	// first, MaxSuspects of the SuspectsTotal at most; none when both ran the same
	// commit.
	Suspects      []*Suspect `xorm:"json LONGTEXT 'suspects'"`
	SuspectsTotal int64      `xorm:"NOT NULL DEFAULT 0 'suspects_total'"`
	// Failed are the steps its last run failed, by FailedStep.Key, in order.
	Failed []string `xorm:"json LONGTEXT 'failed'"`
}

// TableName returns the database table name for xorm.
func (MainBreak) TableName() string {
	return "main_breaks"
}

// BreakRun is a run a MainBreak tells of.
type BreakRun struct {
	ID         int64  `json:"id"`
	Number     int64  `json:"number"`
	Commit     string `json:"commit"`
	FinishedAt int64  `json:"finished_at"`
}

func newBreakRun(p *Pipeline) *BreakRun {
	return &BreakRun{ID: p.ID, Number: p.Number, Commit: p.Commit, FinishedAt: p.Finished}
}

// Suspect is a push that may have broken a branch, by the pipeline it made.
type Suspect struct {
	PipelineID int64  `json:"pipeline_id"`
	Number     int64  `json:"number"`
	Commit     string `json:"commit"`
	Author     string `json:"author"`
	// Title is the first line of the message of its commit, PullRequest the
	// number of the pull request the message says it is of, else 0.
	Title       string `json:"title"`
	PullRequest int64  `json:"pull_request"`
	CreatedAt   int64  `json:"created_at"`
}

// NewSuspect is the suspect that is the push of the pipeline.
func NewSuspect(p *Pipeline) *Suspect {
	title, _, _ := strings.Cut(strings.TrimSpace(p.Message), "\n")
	title = strings.TrimSpace(title)
	s := &Suspect{
		PipelineID: p.ID, Number: p.Number, Commit: p.Commit, Author: cmp.Or(p.Author, p.Sender), Title: title,
		PullRequest: mergedPull(title, p.Message), CreatedAt: p.Created,
	}
	if r := []rune(title); len(r) > maxSuspectTitle {
		s.Title = string(r[:maxSuspectTitle]) + "…"
	}
	return s
}

var (
	// "Fix the join (#12)", as a squash is named, and "Merge pull request #12 from …".
	mergedPullTitle = regexp.MustCompile(`\(#(\d+)\)$|^Merge pull request #(\d+)\b`)
	// The last line of a merge of GitLab.
	mergedPullBody = regexp.MustCompile(`(?m)^See merge request \S*!(\d+)\s*$`)
)

// mergedPull is the number of the pull request the message of a commit, with the
// title, says it merged, else 0.
func mergedPull(title, message string) int64 {
	m := mergedPullTitle.FindStringSubmatch(title)
	if m == nil {
		m = mergedPullBody.FindStringSubmatch(message)
	}
	if m == nil {
		return 0
	}
	number, err := strconv.ParseInt(strings.Join(m[1:], ""), 10, 64)
	if err != nil {
		return 0
	}
	return number
}

// FailedStep is a step that failed, and not one whose failure is ignored.
type FailedStep struct {
	PipelineID int64
	// WorkflowID is the workflow it ran in: that of another pipeline when
	// PipelineID took it over.
	WorkflowID int64
	Workflow   string
	Environ    map[string]string
	Step       string
}

// Key names the step alike in every pipeline, by its workflow, of a matrix the
// one with the same variables.
func (s *FailedStep) Key() string {
	return fmt.Sprintf("%q %q %q", s.Workflow, s.Environ, s.Step)
}

// FailedSteps are the keys of the steps pipelines failed, by the ids of these,
// each with the id of the workflow it ran in.
type FailedSteps map[int64]map[string]int64

// Add takes a step.
func (f FailedSteps) Add(s *FailedStep) {
	if f[s.PipelineID] == nil {
		f[s.PipelineID] = make(map[string]int64)
	}
	f[s.PipelineID][s.Key()] = s.WorkflowID
}

// InOrder gives the runs of a branch or a cron in the order of what they ran, the
// newest first: a restart runs what the pipeline did that it restarts, whatever was
// pushed since. Origins are the numbers of the first pipelines of the restarts, by
// the ids of these.
//
// Of runs that are the last ones by their ids, one not among them may be newer than
// a restart: only the first sure of those given are known to be the newest. That is by
// the runs that are no restarts, whose numbers and ids are in one order: a restart has its
// number before it is planned, and its id after.
func InOrder(runs []*Pipeline, origins map[int64]int64) (ordered []*Pipeline, sure int) {
	if len(runs) == 0 {
		return nil, 0
	}
	origin := func(p *Pipeline) int64 { return cmp.Or(origins[p.ID], p.Parent, p.Number) }
	ordered = slices.Clone(runs)
	slices.SortStableFunc(ordered, func(a, b *Pipeline) int {
		return cmp.Or(cmp.Compare(origin(b), origin(a)), cmp.Compare(b.ID, a.ID))
	})
	oldest := int64(math.MaxInt64)
	for _, p := range runs {
		if p.Parent == 0 {
			oldest = min(oldest, p.Number)
		}
	}
	for sure < len(ordered) && origin(ordered[sure]) >= oldest {
		sure++
	}
	return ordered, sure
}

// RedRuns are the runs since the last green one, of those that ended green or
// red, InOrder.
func RedRuns(runs []*Pipeline) []*Pipeline {
	for i, p := range runs {
		if p.Status == StatusSuccess {
			return runs[:i]
		}
	}
	return runs
}

// BreakStart is the index of the first run of the break the newest of the red
// runs, InOrder, is of: of those in a row that failed one of its steps. One that
// failed only others is another break, over by then.
func BreakStart(red []*Pipeline, failed FailedSteps) int {
	i := 0
	for i+1 < len(red) && failedSame(red[0], red[i+1], failed) {
		i++
	}
	return i
}

// failedSame tells whether both runs failed the same step, or neither got to have
// any, as their configs are wrong.
func failedSame(a, b *Pipeline, failed FailedSteps) bool {
	if len(failed[a.ID]) == 0 && len(failed[b.ID]) == 0 {
		return a.Status == StatusError && b.Status == StatusError
	}
	for step := range failed[b.ID] {
		if _, too := failed[a.ID][step]; too {
			return true
		}
	}
	return false
}

// BreakConfirmed tells whether one of the red runs, InOrder, failed the same as the
// newest: ran one of its failed steps too, not only took over how it had ended.
// Those between may have failed otherwise.
func BreakConfirmed(red []*Pipeline, failed FailedSteps) bool {
	if len(red) == 0 {
		return false
	}
	last := failed[red[0].ID]
	return slices.ContainsFunc(red[1:], func(p *Pipeline) bool {
		if len(last) == 0 {
			return failedSame(red[0], p, failed)
		}
		for step, workflow := range failed[p.ID] {
			if of, too := last[step]; too && of != workflow {
				return true
			}
		}
		return false
	})
}

// NewMainBreak tells how a default branch or a cron is broken by its RedRuns and
// the steps each failed, green being the run before them, nil
// when none is known: nil when none is red. Its name, its owner and its suspects
// are not told.
func NewMainBreak(kind MainBreakKind, red []*Pipeline, green *Pipeline, failed FailedSteps) *MainBreak {
	if len(red) == 0 {
		return nil
	}
	start := BreakStart(red, failed)
	b := &MainBreak{
		RepoID: red[0].RepoID, Kind: kind, Branch: red[0].Branch, Confirmed: BreakConfirmed(red, failed),
		Red: newBreakRun(red[start]), Failed: slices.Sorted(maps.Keys(failed[red[0].ID])),
	}
	if green != nil {
		b.Green, b.GreenAt = newBreakRun(green), green.Created
	}
	return b
}

// LastPusher is who made the first of the pushes, given the newest first: a restart is
// no push, and a bot repairs nothing. Empty when nobody did.
func LastPusher(pushes []*Pipeline) string {
	for _, p := range pushes {
		if by := cmp.Or(p.Sender, p.Author); p.Parent == 0 && !IsBot(by) && by != "" {
			return by
		}
	}
	return ""
}

// BreakOwner is who is to repair a branch broken as its last runs, InOrder, tell: who pushed last of those that made it red. When all of these are restarts,
// it is who pushed before them.
func BreakOwner(runs []*Pipeline) string {
	red := RedRuns(runs)
	if !slices.ContainsFunc(red, func(p *Pipeline) bool { return p.Parent == 0 }) {
		red = runs
	}
	return LastPusher(red)
}

// MayBlameMain tells whether the default branch of the repo may be why the pull
// request is red.
func (p *Pull) MayBlameMain(repo *Repo) bool {
	return p.intoMain(repo) && p.HeadStatus.Failed()
}

func (p *Pull) intoMain(repo *Repo) bool {
	return p.State == PullOpen && p.BaseRef != "" && p.BaseRef == repo.Branch
}

// MayExcuse tells whether the default branch of the repo may be why the head of the
// pull request, which runs, fails. Not once it was told to fail, was being the row
// before: the move does not go back and forth while a pipeline runs.
func (p *Pull) MayExcuse(repo *Repo, was *Pull) bool {
	return p.intoMain(repo) && (p.HeadFailingAt == 0 || p.HeadPipelineID != was.HeadPipelineID)
}

// Excuses tells whether the head of the pull request, one that MayExcuse, failed so
// far only what the branch fails too: more may fail, so nobody is called until it
// ended, or failed more.
func (b *MainBreak) Excuses(p *Pull, failed map[string]int64) bool {
	return b.OwnerFor(p, failed) != ""
}

// OwnerFor is who is to repair the default branch for the pull request to pass,
// one that MayBlameMain: it failed only steps, given by their keys, that the
// branch is confirmed to fail too, in a pipeline that may have had that of it. Else
// empty, as when a workflow of it failed without a step: that the branch never has.
func (b *MainBreak) OwnerFor(p *Pull, failed map[string]int64) string {
	if b == nil || !b.Confirmed || len(failed) == 0 || p.HeadCreatedAt <= b.GreenAt {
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

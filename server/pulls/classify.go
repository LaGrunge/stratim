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

// Package pulls tells what each open pull request waits for and whose move
// it is.
//
// Fold makes the review of a pull request, its timeline and threads as the
// forge has them, into an Activity. Classify makes the facts about it and
// the time into a Verdict. Both are pure: no store, no forge, no clock.
//
// Times are unix seconds, 0 when unknown.
package pulls

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// DormantAfter is how long an author may be silent before the pull
	// request is dormant.
	DormantAfter = 14 * 24 * time.Hour
	// SilentAfter is how long requested reviewers may be silent before the
	// author is to ping them.
	SilentAfter = 2 * 24 * time.Hour
)

// Group is what an open pull request waits for. Each is in one group.
type Group string

const (
	// GroupMainRed: CI is red only on what the default branch fails too.
	GroupMainRed Group = "main_red"
	// GroupDraftRed: a draft whose CI is red.
	GroupDraftRed Group = "draft_red"
	// GroupReadyRed: CI is red.
	GroupReadyRed Group = "ready_red"
	// GroupCIBlocked: the pipeline waits for an approval.
	GroupCIBlocked Group = "ci_blocked"
	// GroupNoCI: CI has no verdict on the head commit.
	GroupNoCI Group = "no_ci"
	// GroupDormant: nothing from the author for DormantAfter.
	GroupDormant Group = "dormant"
	// GroupDraftGreen: a draft whose CI is green.
	GroupDraftGreen Group = "draft_green"
	// GroupDraftNoCI: a draft without a verdict of CI.
	GroupDraftNoCI Group = "draft_noci"
	// GroupDNM: marked as not to be merged.
	GroupDNM Group = "dnm"
	// GroupPending: its review is not read yet.
	GroupPending Group = "pending"
	// GroupRetarget: the branch it is stacked on is gone.
	GroupRetarget Group = "retarget"
	// GroupConflicts: it conflicts with its base.
	GroupConflicts Group = "conflicts"
	// GroupApprovedBehind: approved, but behind its base.
	GroupApprovedBehind Group = "approved_behind"
	// GroupApprovedMerge: approved, green and mergeable.
	GroupApprovedMerge Group = "approved_merge"
	// GroupApprovedBlocked: approved and green, but the forge wants more.
	GroupApprovedBlocked Group = "approved_blocked"
	// GroupAwaitingAuthor: the reviewers wait for an answer.
	GroupAwaitingAuthor Group = "awaiting_author"
	// GroupNoReviewer: nobody was asked for a review.
	GroupNoReviewer Group = "no_reviewer"
	// GroupReviewersSilent: no requested reviewer answered for SilentAfter.
	GroupReviewersSilent Group = "reviewers_silent"
	// GroupAwaitingReview: a reviewer is to review.
	GroupAwaitingReview Group = "awaiting_review"
	// GroupWaiting: CI runs, or the forge computes whether it can be merged.
	GroupWaiting Group = "waiting"
)

// Role is who has the move.
type Role string

const (
	RoleAuthor   Role = "author"
	RoleReviewer Role = "reviewer"
	// RoleAdmin is who may approve pipelines.
	RoleAdmin Role = "admin"
	// RoleMain is who has to repair the default branch.
	RoleMain Role = "main"
	// RoleNone: nobody's, it is parked or passes by itself.
	RoleNone Role = "none"
)

// Role is who has the move in the group.
func (g Group) Role() Role {
	switch g {
	case GroupMainRed:
		return RoleMain
	case GroupCIBlocked:
		return RoleAdmin
	case GroupAwaitingReview:
		return RoleReviewer
	case GroupDNM, GroupPending, GroupWaiting:
		return RoleNone
	default:
		return RoleAuthor
	}
}

// CI is the verdict of CI on a pull request.
type CI string

const (
	CIGreen CI = "green"
	CIRed   CI = "red"
	// CIRunning: it runs or waits to.
	CIRunning CI = "running"
	// CIBlocked: it waits for an approval.
	CIBlocked CI = "blocked"
	// CINone: nothing ran, or what did ended without a verdict.
	CINone CI = "none"
)

// CIOf is the verdict of a pipeline by its status, "" when there is none. A
// killed one has no verdict: who stopped it says nothing about the code.
func CIOf(status model.StatusValue) CI {
	switch {
	case summary.Failed(status):
		return CIRed
	case status == model.StatusSuccess:
		return CIGreen
	case status == model.StatusBlocked:
		return CIBlocked
	case status == model.StatusCreated || status == model.StatusPending || status == model.StatusRunning:
		return CIRunning
	default: // killed, canceled, declined, skipped
		return CINone
	}
}

// Mergeable is whether a pull request merges into its base without
// conflicts.
type Mergeable string

const (
	// MergeableUnknown: the forge is computing it.
	MergeableUnknown Mergeable = "unknown"
	MergeableYes     Mergeable = "yes"
	MergeableNo      Mergeable = "no"
)

// The merge states of the forge that matter here.
const (
	// MergeStateBehind: its branch lacks commits of the base.
	MergeStateBehind = "behind"
	// MergeStateBlocked: a rule of the base branch is not met.
	MergeStateBlocked = "blocked"
)

// ReviewState is the verdict of a reviewer.
type ReviewState string

const (
	ReviewApproved         ReviewState = "approved"
	ReviewChangesRequested ReviewState = "changes_requested"
	ReviewCommented        ReviewState = "commented"
	ReviewDismissed        ReviewState = "dismissed"
)

// Reviewer is a person who was asked to review a pull request, or did.
type Reviewer struct {
	Login string
	// Requested: a review of theirs is requested now, since RequestedAt.
	Requested   bool
	RequestedAt int64
	// State is their verdict, "" without a review. ReviewedAt is their last
	// review; StateAt the one that gave the verdict.
	State      ReviewState
	ReviewedAt int64
	StateAt    int64
}

// Activity is what happened in the review of a pull request.
type Activity struct {
	// Reviewers are people, each once, neither bots nor teams.
	Reviewers []Reviewer
	LastPush  int64
	// LastAuthor is the last push, comment or review of the author.
	LastAuthor int64
	// LastFeedback is the last comment or review of anybody else.
	LastFeedback int64
	// ReadySince is when it stopped being a draft, 0 when it never was one.
	ReadySince int64
	Threads    int
	// OpenThreads wait for the author, the first since FirstOpenThreadAt.
	OpenThreads       int
	FirstOpenThreadAt int64
}

// Facts are what Classify judges a pull request by.
type Facts struct {
	Author string
	Draft  bool
	// DNM: marked as not to be merged, see DoNotMerge.
	DNM bool

	CI CI
	// Stale: the pipeline CI tells of ran on an older head.
	Stale bool
	// HeadFinished is when that pipeline finished, or began while it runs.
	HeadFinished int64
	// MainRed: CI is red only on what the default branch fails too, which
	// MainOwner is to repair.
	MainRed   bool
	MainOwner string

	// BaseGone: its base is a branch no open pull request has any more.
	BaseGone   bool
	Mergeable  Mergeable
	MergeState string

	// ReviewKnown: the Activity was read. Without it, it does not count.
	ReviewKnown bool
	Activity

	// Updated is when anything of it changed on the forge.
	Updated int64
}

// TaskKind is what a reviewer owes.
type TaskKind string

const (
	// TaskReview: asked, and has not reviewed yet.
	TaskReview TaskKind = "review"
	// TaskReReview: the author moved since their review, or it gave no
	// verdict.
	TaskReReview TaskKind = "re_review"
)

// Task is what a reviewer owes, since when.
type Task struct {
	Login string
	Kind  TaskKind
	Since int64
}

// Tag is what the author will meet after the move of the group.
type Tag string

const (
	TagOpenThreads Tag = "open_threads"
	TagBehind      Tag = "behind"
	TagStale       Tag = "stale"
	TagNoReviewer  Tag = "no_reviewer"
	TagBaseGone    Tag = "base_gone"
	TagDormant     Tag = "dormant"
)

// Verdict is what Classify tells of a pull request.
type Verdict struct {
	Group Group
	Role  Role
	// Movers are the logins of who has the move, sorted. An admin is not
	// named.
	Movers []string
	// Since is when it came to wait for that.
	Since int64
	Also  []Tag
	// Tasks are what reviewers owe, by login. They may owe a review while
	// the move is another's.
	Tasks []Task
	// Orphan is why nobody will ever move it, "" when somebody will.
	Orphan string
	// FlipAt is the first second at which the verdict is another though the
	// facts are the same, 0 when time does not change it.
	FlipAt int64
}

// Why a pull request is nobody's.
const (
	OrphanNoAuthor    = "the author has no account any more"
	OrphanNoMainOwner = "nobody is to repair the default branch"
	OrphanNoReviewer  = "it waits for a review nobody owes"
	OrphanParked      = "it is parked, and nothing tells since when"
)

var doNotMerge = regexp.MustCompile(`(?i)\b(?:DNM|DO NOT MERGE|WIP)\b`)

// DoNotMerge tells whether a title marks its pull request as not to be
// merged.
func DoNotMerge(title string) bool {
	return doNotMerge.MatchString(title)
}

// Classify tells what an open pull request waits for at a time: the first
// rule that matches it.
func Classify(f Facts, now time.Time) Verdict {
	f.Reviewers = reviewersOf(&f)
	at := now.Unix()
	v := decide(&f, at)
	// time counts only in dormantAt and silentAt
	flips := []int64{f.dormantAt(), f.silentAt()}
	slices.Sort(flips)
	for _, flip := range flips {
		if flip > at && !v.equal(decide(&f, flip)) {
			v.FlipAt = flip
			break
		}
	}
	return v
}

// reviewersOf are the reviewers who can owe a review, by login: neither the
// author nor who has no account any more.
func reviewersOf(f *Facts) []Reviewer {
	if !f.ReviewKnown {
		return nil
	}
	reviewers := make([]Reviewer, 0, len(f.Reviewers))
	for _, r := range f.Reviewers {
		if r.Login != "" && r.Login != f.Author && (r.Requested || r.State != "") {
			reviewers = append(reviewers, r)
		}
	}
	slices.SortFunc(reviewers, func(a, b Reviewer) int { return strings.Compare(a.Login, b.Login) })
	return reviewers
}

// decide is the verdict at a time, without when it changes.
func decide(f *Facts, now int64) Verdict {
	group := groupOf(f, now)
	v := Verdict{
		Group: group,
		Role:  group.Role(),
		Since: sinceOf(f, group),
		Also:  alsoOf(f, group, now),
		Tasks: tasksOf(f, group, now),
	}
	switch v.Role {
	case RoleAuthor:
		if f.Author == "" {
			v.Orphan = OrphanNoAuthor
		} else {
			v.Movers = []string{f.Author}
		}
	case RoleMain:
		if f.MainOwner == "" {
			v.Orphan = OrphanNoMainOwner
		} else {
			v.Movers = []string{f.MainOwner}
		}
	case RoleReviewer:
		for _, t := range v.Tasks {
			v.Movers = append(v.Movers, t.Login)
		}
		if len(v.Movers) == 0 {
			v.Orphan = OrphanNoReviewer
		}
	}
	if group == GroupDNM && f.ReviewKnown && f.dormantAt() == 0 {
		v.Orphan = OrphanParked
	}
	return v
}

func (v Verdict) equal(o Verdict) bool {
	return v.Group == o.Group && v.Role == o.Role && v.Since == o.Since && v.Orphan == o.Orphan &&
		slices.Equal(v.Movers, o.Movers) && slices.Equal(v.Also, o.Also) && slices.Equal(v.Tasks, o.Tasks)
}

// groupOf is the first group whose rule matches.
func groupOf(f *Facts, now int64) Group {
	if f.CI == CIRed && f.MainRed {
		return GroupMainRed
	}
	if f.Draft {
		return draftGroupOf(f, now)
	}
	switch {
	case f.CI == CIRed:
		return GroupReadyRed
	case f.CI == CIBlocked:
		return GroupCIBlocked
	case f.Stale || f.noVerdict():
		return GroupNoCI
	case f.dormant(now): // before dnm, so that nothing is parked for longer
		return GroupDormant
	case f.DNM:
		return GroupDNM
	case !f.ReviewKnown:
		return GroupPending
	case f.BaseGone:
		return GroupRetarget
	case f.Mergeable == MergeableNo:
		return GroupConflicts
	case f.approved():
		return approvedGroupOf(f)
	case f.awaitsAuthor():
		return GroupAwaitingAuthor
	case len(f.Reviewers) == 0:
		return GroupNoReviewer
	case f.silent(now):
		return GroupReviewersSilent
	default:
		return GroupAwaitingReview
	}
}

func draftGroupOf(f *Facts, now int64) Group {
	switch {
	case f.CI == CIRed:
		return GroupDraftRed
	case f.dormant(now):
		return GroupDormant
	case f.CI == CIGreen && !f.DNM:
		return GroupDraftGreen
	case f.noVerdict():
		return GroupDraftNoCI
	case f.DNM:
		return GroupDNM
	default:
		return GroupWaiting
	}
}

func approvedGroupOf(f *Facts) Group {
	switch {
	case f.MergeState == MergeStateBehind:
		return GroupApprovedBehind
	case f.OpenThreads > 0:
		return GroupAwaitingAuthor
	case f.CI != CIGreen || f.Mergeable != MergeableYes:
		return GroupWaiting
	case f.MergeState != MergeStateBlocked:
		return GroupApprovedMerge
	case slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.Requested && r.State != ReviewApproved }):
		// the approval the forge wants may be the one still asked for
		return GroupAwaitingReview
	default:
		return GroupApprovedBlocked
	}
}

// noVerdict: any CI not known here has none.
func (f *Facts) noVerdict() bool {
	return f.CI != CIGreen && f.CI != CIRed && f.CI != CIRunning && f.CI != CIBlocked
}

// approved: somebody approved, and nobody requests changes.
func (f *Facts) approved() bool {
	approved := false
	for _, r := range f.Reviewers {
		if r.State == ReviewChangesRequested {
			return false
		}
		approved = approved || r.State == ReviewApproved
	}
	return approved
}

// awaitsAuthor: a thread is open, the last word is not the author's, or
// changes were requested and the author has not moved since. A forge keeps a
// request for changes until the next review, so it alone tells nothing.
func (f *Facts) awaitsAuthor() bool {
	if f.OpenThreads > 0 || f.LastFeedback > f.LastAuthor {
		return true
	}
	return slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool {
		return r.State == ReviewChangesRequested && f.LastAuthor <= cmp.Or(r.StateAt, r.ReviewedAt)
	})
}

// moved is when the author last moved.
func (f *Facts) moved() int64 {
	return max(f.LastPush, f.LastAuthor)
}

// dormantAt is the first second it is dormant, 0 when that is not known.
func (f *Facts) dormantAt() int64 {
	if !f.ReviewKnown || f.LastAuthor == 0 {
		return 0
	}
	return after(f.LastAuthor, DormantAfter)
}

func (f *Facts) dormant(now int64) bool {
	at := f.dormantAt()
	return at != 0 && now >= at
}

// silentAt is the first second the requested reviewers are silent, 0 when
// one has reviewed or it is not known since when they are asked.
func (f *Facts) silentAt() int64 {
	var first int64
	for _, r := range f.Reviewers {
		if r.State != "" {
			return 0
		}
		asked := cmp.Or(r.RequestedAt, f.ReadySince, f.moved(), f.Updated)
		if asked != 0 && (first == 0 || asked < first) {
			first = asked
		}
	}
	if first == 0 {
		return 0
	}
	return after(first, SilentAfter)
}

func (f *Facts) silent(now int64) bool {
	at := f.silentAt()
	return at != 0 && now >= at
}

// askedAt is since when a reviewer has something to review.
func (f *Facts) askedAt(r Reviewer) int64 {
	return cmp.Or(r.RequestedAt, f.ReadySince, f.LastPush)
}

// after is the first second more than d after t.
func after(t int64, d time.Duration) int64 {
	return t + int64(d/time.Second) + 1
}

// sinceOf is when a pull request came to its group, as near as the facts
// tell.
func sinceOf(f *Facts, group Group) int64 {
	var since int64
	switch group {
	case GroupMainRed, GroupDraftRed, GroupReadyRed, GroupDraftGreen, GroupDraftNoCI, GroupNoCI, GroupCIBlocked:
		since = f.HeadFinished
	case GroupDormant:
		since = f.LastAuthor
	case GroupRetarget, GroupConflicts, GroupApprovedBehind:
		since = max(f.LastPush, f.Updated)
	case GroupApprovedMerge, GroupApprovedBlocked:
		for _, r := range f.Reviewers {
			if r.State == ReviewApproved {
				since = max(since, r.ReviewedAt)
			}
		}
	case GroupAwaitingAuthor:
		since = cmp.Or(f.FirstOpenThreadAt, f.LastFeedback)
	case GroupNoReviewer:
		since = cmp.Or(f.ReadySince, f.LastPush)
	case GroupReviewersSilent:
		since = f.askedAt(f.Reviewers[0])
		for _, r := range f.Reviewers {
			since = min(since, f.askedAt(r))
		}
	case GroupAwaitingReview:
		since = f.moved()
	}
	return cmp.Or(since, f.Updated)
}

// alsoOf are the obstacles the group does not tell of.
func alsoOf(f *Facts, group Group, now int64) []Tag {
	var also []Tag
	add := func(tag Tag, told Group, is bool) {
		if is && group != told {
			also = append(also, tag)
		}
	}
	add(TagOpenThreads, GroupAwaitingAuthor, f.ReviewKnown && f.OpenThreads > 0)
	add(TagBehind, GroupApprovedBehind, f.MergeState == MergeStateBehind)
	add(TagStale, GroupNoCI, f.Stale)
	add(TagNoReviewer, GroupNoReviewer, f.ReviewKnown && !f.Draft && !f.DNM && len(f.Reviewers) == 0)
	add(TagBaseGone, GroupRetarget, f.BaseGone)
	add(TagDormant, GroupDormant, f.dormant(now))
	return also
}

// tasksOf are the reviews owed, none while the author has to move first.
func tasksOf(f *Facts, group Group, now int64) []Task {
	if f.Draft || len(f.Reviewers) == 0 {
		return nil
	}
	if group == GroupDNM {
		// not to be merged is still to be reviewed
		unmarked := *f
		unmarked.DNM = false
		group = groupOf(&unmarked, now)
	}
	switch group {
	case GroupReadyRed, GroupNoCI, GroupCIBlocked, GroupDormant, GroupRetarget, GroupConflicts,
		GroupApprovedBlocked, GroupAwaitingAuthor, GroupApprovedBehind:
		return nil
	}
	var tasks []Task
	for _, r := range f.Reviewers {
		switch {
		case r.State == "":
			tasks = append(tasks, Task{Login: r.Login, Kind: TaskReview, Since: cmp.Or(f.askedAt(r), f.Updated)})
		case r.State != ReviewApproved && (group == GroupAwaitingReview || r.ReviewedAt < f.moved()),
			// an approval outlives a push, unless another is asked for
			r.State == ReviewApproved && r.Requested && r.ReviewedAt < f.LastPush:
			tasks = append(tasks, Task{Login: r.Login, Kind: TaskReReview, Since: cmp.Or(f.moved(), f.Updated)})
		}
	}
	return tasks
}

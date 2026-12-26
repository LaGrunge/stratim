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

package pulls

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// DormantAfter is how long an author may have the move before the pull
	// request is dormant.
	DormantAfter = 14 * 24 * time.Hour
	// SilentAfter is how long requested reviewers may be silent before the
	// author is to ping them.
	SilentAfter = 2 * 24 * time.Hour
	// RunsWithin is how long a pipeline is waited for after what may start one:
	// a push, or that it is opened, made ready or opened again. With none by then,
	// none is expected.
	RunsWithin = 10 * time.Minute
)

// CI is the verdict of CI on a pull request.
type CI string

const (
	CIGreen CI = "green"
	CIRed   CI = "red"
	// CIRunning: it runs or waits to.
	CIRunning CI = "running"
	// CIBlocked: it waits for an approval.
	CIBlocked CI = "blocked"
	// CINone: nothing ran, or what did ended without a verdict. Any other
	// value is taken for it.
	CINone CI = "none"
)

// CIOf is the verdict of a pipeline by its status, "" when there is none. A
// killed one has no verdict: who stopped it says nothing about the code.
func CIOf(status model.StatusValue) CI {
	switch {
	case status.Failed():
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

// Reviewer is a person who was asked to review a pull request, or did, or
// whose word waits for the author. What stands between them and the author is
// told of each by itself: an answer to one is none to another.
type Reviewer struct {
	Login string
	// Requested: a review of theirs is requested now. RequestedAt is when one
	// last was, also when they gave one since; 0 when it was withdrawn.
	Requested   bool
	RequestedAt int64
	// WithdrawnAt is when the last request was withdrawn, 0 when it was not.
	WithdrawnAt int64
	// State is their verdict, "" without a review. ReviewedAt is their last
	// review; StateAt the one that gave the verdict.
	State      model.PullReviewState
	ReviewedAt int64
	StateAt    int64
	// UnansweredSince is their first word the author has yet to answer, 0
	// when there is none: a request for changes, a question or a comment in a
	// thread that is open. Another request to them answers what was before.
	UnansweredSince int64
	// AnsweredAt is when the author last answered them. A push and a comment
	// answer everybody.
	AnsweredAt int64
}

// reviews tells whether they are a reviewer, not only somebody with a
// question.
func (r *Reviewer) reviews() bool { return r.Requested || r.State != "" }

// asked tells whether a review is requested of them that they have yet to
// give. Who approved before the request, or before the last push while one
// is still requested, is to approve again: what else they said since is not
// that, though a forge takes any review for the one it asked for.
func (r *Reviewer) asked(lastPush int64) bool {
	if r.State == model.PullReviewApproved {
		return r.StateAt < r.RequestedAt || r.Requested && r.StateAt < lastPush
	}
	return r.Requested && (r.State == "" || r.RequestedAt > r.ReviewedAt)
}

// Activity is what happened in the review of a pull request.
type Activity struct {
	// Reviewers are people, each once, neither bots nor teams.
	Reviewers []Reviewer
	// LastPush is the last push of anybody.
	LastPush int64
	// LastAuthor is the last move of the author, whoever it was for: opening
	// it, a push, a comment, a review, a request for one or making it ready.
	LastAuthor int64
	// ReadySince is when it stopped being a draft, 0 when it never was one.
	ReadySince int64
	// WithdrawnAt is when a request for a review was last withdrawn.
	WithdrawnAt int64
	Threads     int
	// OpenThreads are not resolved, and the last word is not the author's.
	OpenThreads int
}

const (
	// ReviewsUnread: they will be read; the Activity does not count. So is any
	// value but the others.
	ReviewsUnread = model.PullReviewsUnread
	// ReviewsRead: the Activity tells of them.
	ReviewsRead = model.PullReviewsRead
	// ReviewsUnsupported: the forge does not tell of them. The pull request
	// is judged by its CI and its base alone: it is never approved, dormant
	// or awaiting anybody, and in PullGroupCIOnly once green.
	ReviewsUnsupported = model.PullReviewsUnsupported
)

// Facts are what Classify judges a pull request by.
//
// Who writes them on a push has to set Stale until CI knows the new head,
// Mergeable to unknown until the forge computed it anew, and the Activity to
// what Fold makes of the review with the push in it; on a push to its base,
// Mergeable. No time may be later than the time it is judged at.
type Facts struct {
	Author string
	// AuthorBot: the author is a bot, which will not make a move.
	AuthorBot bool
	Draft     bool
	// DNM: marked as not to be merged, see DoNotMerge.
	DNM bool

	CI CI
	// Stale: the pipeline CI tells of ran on an older head. Then CI has no
	// verdict on this one.
	Stale bool
	// NoRun: no pipeline ran on the head at all.
	NoRun bool
	// HeadFinished is when that pipeline finished, else when it started,
	// else when it was created, HeadCreated always that.
	HeadFinished int64
	HeadCreated  int64
	// FailingAt is since when that pipeline was seen to fail, 0 when it was not:
	// CI is red from then on, though it runs.
	FailingAt int64
	// MainRed: CI is red only on what the default branch fails too. It is
	// set only with MainOwner, who is to repair that, or, once it is not so any
	// more, was: MainOwnerAt is since when.
	MainRed     bool
	MainOwner   string
	MainOwnerAt int64

	// BaseGone: its base is not the default branch, and no open pull request
	// has that branch any more. BaseGoneSince is when that was first seen.
	BaseGone      bool
	BaseGoneSince int64
	// Mergeable and MergeState are told together: while Mergeable is
	// unknown, MergeState does not count. ConflictSince is when Mergeable was
	// first seen to be no.
	Mergeable     model.PullMergeable
	MergeState    model.PullMergeState
	ConflictSince int64
	// BehindSince is as ConflictSince, of when MergeState was first seen to be
	// behind.
	BehindSince int64

	Reviews model.PullReviews
	Activity
	// TeamAsked: a review is asked of a team.
	TeamAsked bool
	// ReviewNotRequired: the repo asks for no review before a merge.
	ReviewNotRequired bool

	// Updated is when anything of it changed on the forge.
	Updated int64
	// Opened is when it was opened: its last push may be of long before.
	Opened int64
	// Reopened is when it was last opened again, 0 when it never was: nobody
	// had the move before.
	Reopened int64

	// Was is the group it was last told to be in, WasSince since when: that
	// stays, where nothing tells since when it is in that group. A comment
	// changes Updated, and does not end a wait.
	Was      model.PullGroup
	WasSince int64

	// failing: it is red though it runs, as settle found.
	failing bool
}

// Task is what a reviewer owes, since when.
type Task = model.PullTask

// Verdict is what Classify tells of a pull request.
type Verdict struct {
	Group model.PullGroup
	Role  model.PullRole
	// Movers are the logins of who has the move, by login. An admin is not
	// named.
	Movers []string
	// Since is when it came to wait for that.
	Since int64
	Also  []model.PullTag
	// Tasks are what reviewers owe, by login. They may owe a review while
	// the move is another's.
	Tasks []Task
	// Orphan is why nobody will ever move it, "" when somebody will.
	Orphan model.PullOrphan
	// Unreviewed: it is in a group of the approved, and nobody approved it, as
	// nobody has to.
	Unreviewed bool
	// FlipAt is the first second at which the verdict is another though the
	// facts are the same. 0 is never: who looks for the verdicts to judge
	// again has to leave those out.
	FlipAt int64
}

var doNotMerge = regexp.MustCompile(`(?i)\b(?:DNM|DO NOT MERGE|WIP)\b`)

// DoNotMerge tells whether a title marks its pull request as not to be
// merged.
func DoNotMerge(title string) bool {
	return doNotMerge.MatchString(title)
}

// sleep is what the silence of the author does to a group.
type sleep int

const (
	_          sleep = iota // nothing: the move is not theirs
	sleepTag                // it is told by the way
	sleepGroup              // the pull request is dormant
)

// groupRule is what is told of a group.
type groupRule struct {
	group model.PullGroup
	role  model.PullRole
	// tasks: who owes a review can give it. Otherwise the author, or another,
	// has to clear the way first.
	tasks bool
	sleep sleep
	// since is when it came to the group, 0 when that is not known.
	since func(*Facts) int64
	// came is when the author came to have the move, if not at since.
	came func(*Facts) int64
}

const (
	authorRole   = model.PullRoleAuthor
	reviewerRole = model.PullRoleReviewer
	nobodyRole   = model.PullRoleNone
)

// groupRules have a row for each group.
var groupRules = []groupRule{
	{group: model.PullGroupMainRed, role: model.PullRoleMainOwner, tasks: true, sleep: sleepTag, since: ciBlamed},
	{group: model.PullGroupDraftRed, role: authorRole, sleep: sleepTag, since: ciBlamed},
	{group: model.PullGroupReadyRed, role: authorRole, sleep: sleepTag, since: ciBlamed},
	{group: model.PullGroupCIBlocked, role: model.PullRoleAdmin, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupNoCI, role: authorRole, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupDraftGreen, role: authorRole, sleep: sleepGroup, since: ciEnded},
	{group: model.PullGroupDraftNoCI, role: authorRole, sleep: sleepGroup, since: ciEnded},
	// since when, and what is owed, is that of the group it fell asleep in
	{group: model.PullGroupDormant, role: authorRole, since: unknown},
	// what is owed is judged as if it were not marked
	{group: model.PullGroupDNM, role: nobodyRole, sleep: sleepGroup, since: unknown},
	{group: model.PullGroupReviewsUnread, role: nobodyRole, since: unknown},
	{group: model.PullGroupRetarget, role: authorRole, sleep: sleepGroup, since: baseGone, came: baseGoneOrAnswer},
	{group: model.PullGroupConflicts, role: authorRole, sleep: sleepGroup, since: conflict, came: conflictOrAnswer},
	{group: model.PullGroupCIOnly, role: nobodyRole, since: ciEnded},
	{group: model.PullGroupApprovedBehind, role: authorRole, tasks: true, sleep: sleepGroup, since: behind, came: behindOrApproval},
	{group: model.PullGroupApprovedMerge, role: authorRole, tasks: true, sleep: sleepGroup, since: approvedAt},
	{group: model.PullGroupApprovedBlocked, role: authorRole, tasks: true, sleep: sleepGroup, since: approvedAt},
	{group: model.PullGroupAwaitingAuthor, role: authorRole, tasks: true, sleep: sleepGroup, since: firstWord, came: lastAnswer},
	{group: model.PullGroupNoReviewer, role: authorRole, sleep: sleepGroup, since: reviewable},
	{
		group: model.PullGroupReviewersSilent, role: authorRole, tasks: true, sleep: sleepGroup, since: firstTask,
		came: (*Facts).silentAt,
	},
	{group: model.PullGroupAwaitingReview, role: reviewerRole, tasks: true, since: firstTask},
	// soon passes
	{group: model.PullGroupInProgress, role: nobodyRole, tasks: true, since: ciRuns},
}

// Groups are all groups, in the order pull requests are told in: those CI
// judged, the parked, then the way from the review to the merge.
func Groups() []model.PullGroup {
	groups := make([]model.PullGroup, len(groupRules))
	for i := range groupRules {
		groups[i] = groupRules[i].group
	}
	return groups
}

func ruleOf(group model.PullGroup) groupRule {
	return groupRules[slices.IndexFunc(groupRules, func(r groupRule) bool { return r.group == group })]
}

// Classify tells what an open pull request waits for at a time: the first
// rule that matches it.
func Classify(f Facts, now time.Time) Verdict {
	f.settle()
	at := now.Unix()
	v := decide(&f, at)
	for _, flip := range f.flips(at) {
		if flip > at && !v.equal(decide(&f, flip)) {
			v.FlipAt = flip
			break
		}
	}
	return v
}

// settle leaves out what does not count.
func (f *Facts) settle() {
	if f.Stale {
		f.CI = CINone
	}
	if f.failing = f.CI == CIRunning && f.FailingAt != 0; f.failing {
		f.CI = CIRed
	}
	if f.Mergeable != model.PullMergeableYes && f.Mergeable != model.PullMergeableNo {
		f.Mergeable, f.MergeState = model.PullMergeableUnknown, model.PullMergeStateUnknown
	}
	if f.MergeState == model.PullMergeStateConflicts || f.Mergeable == model.PullMergeableNo {
		f.Mergeable, f.MergeState = model.PullMergeableNo, model.PullMergeStateConflicts
	}
	if f.Reviews != ReviewsRead && f.Reviews != ReviewsUnsupported {
		f.Reviews = ReviewsUnread
	}
	if f.Reviews != ReviewsRead {
		f.Activity = Activity{}
		return
	}
	reviewers := make([]Reviewer, 0, len(f.Reviewers))
	for _, r := range f.Reviewers {
		if another(r.Login, f.Author) && (r.reviews() || r.UnansweredSince != 0) {
			reviewers = append(reviewers, r)
		}
	}
	sortReviewers(reviewers)
	f.Reviewers = reviewers
	f.LastAuthor = max(f.LastAuthor, f.Reopened)
}

// another tells whether the login is of somebody else than the author: neither
// they nor who has no account any more can owe a review, or await an answer.
func another(login, author string) bool {
	return login != "" && !sameLogin(login, author)
}

// Unanswered are the reviewers of the row whose word waits for the author, the
// longest waiting first.
func Unanswered(row *model.Pull) []model.PullReviewer {
	var waiting []model.PullReviewer
	for _, r := range row.Reviewers {
		if r.UnansweredSince != 0 && another(r.Login, row.Author) {
			waiting = append(waiting, r)
		}
	}
	slices.SortStableFunc(waiting, func(a, b model.PullReviewer) int { return cmp.Compare(a.UnansweredSince, b.UnansweredSince) })
	return waiting
}

// flips are the only times from which on decide may next tell another
// verdict, in order. That a group begun later falls asleep comes after it
// began.
func (f *Facts) flips(now int64) []int64 {
	flips := []int64{f.unexpectedAt(), f.silentAt(), f.asleepAt(awakeGroupOf(f.judgedAt(now), now))}
	slices.Sort(flips)
	return flips
}

// decide is the verdict at a time, without when it changes.
func decide(f *Facts, now int64) Verdict {
	f = f.judgedAt(now)
	awake := awakeGroupOf(f, now)
	group, since := awake, ruleOf(awake).since(f)
	asleep := false
	if at := f.asleepAt(awake); at != 0 && now >= at {
		asleep = true
		if ruleOf(awake).sleep != sleepTag {
			group, since = model.PullGroupDormant, f.authorSince(awake)
		}
	}
	v := Verdict{
		Group: group,
		Role:  ruleOf(group).role,
		Since: max(cmp.Or(since, f.wasIn(group), f.Updated), f.Reopened),
		Also:  alsoOf(f, group, asleep),
		// the author may sleep: that takes nothing from the reviewers
		Tasks: tasksOf(f, awake, now),
	}
	v.Unreviewed = hasApprovedGroup(group) && f.unreviewed()
	switch v.Role {
	case model.PullRoleAuthor:
		if v.Orphan = f.orphanOfAuthor(); v.Orphan == "" {
			v.Movers = []string{f.Author}
		}
	case model.PullRoleMainOwner:
		if f.MainOwner == "" {
			v.Orphan = model.PullOrphanNoMainOwner
		} else {
			v.Movers = []string{f.MainOwner}
		}
	case model.PullRoleReviewer:
		for _, r := range f.awaited() {
			v.Movers = append(v.Movers, r.Login)
		}
		if len(v.Movers) == 0 {
			v.Orphan = model.PullOrphanNoReviewer
		}
	}
	switch group {
	case model.PullGroupDNM:
		// the author is to take the mark away; while the reviews are not read
		// it is not known when they fell asleep
		v.Orphan = f.orphanOfAuthor()
		if v.Orphan == "" && f.Reviews != ReviewsUnread && f.asleepAt(group) == 0 {
			v.Orphan = model.PullOrphanParked
		}
	case model.PullGroupCIOnly:
		// what is left to do CI does not know: the author does
		v.Orphan = f.orphanOfAuthor()
	}
	return v
}

// orphanOfAuthor is why the author will make no move, "" when they may.
func (f *Facts) orphanOfAuthor() model.PullOrphan {
	switch {
	case f.Author == "":
		return model.PullOrphanNoAuthor
	case f.AuthorBot:
		return model.PullOrphanBotAuthor
	}
	return ""
}

// unexpectedAt is the first second at which no pipeline is expected any more of
// a head that has none, 0 when that never comes. Of a draft, or where the reviews
// are not known, it makes no difference: nobody but the author can move it.
func (f *Facts) unexpectedAt() int64 {
	if !f.NoRun || f.Draft || f.Reviews != ReviewsRead {
		return 0
	}
	return after(max(f.LastPush, f.Opened, f.ReadySince, f.Reopened), RunsWithin)
}

// judgedAt are the facts as they are judged at a time: with no pipeline to wait
// for, CI holds nobody.
func (f *Facts) judgedAt(now int64) *Facts {
	at := f.unexpectedAt()
	if at == 0 || now < at {
		return f
	}
	judged := *f
	judged.CI = CIGreen
	return &judged
}

// wasIn is since when it was told to be in the group, 0 if it was in another.
func (f *Facts) wasIn(group model.PullGroup) int64 {
	if f.Was != group {
		return 0
	}
	return f.WasSince
}

func (v Verdict) equal(o Verdict) bool {
	return v.Group == o.Group && v.Role == o.Role && v.Since == o.Since && v.Orphan == o.Orphan && v.Unreviewed == o.Unreviewed &&
		slices.Equal(v.Movers, o.Movers) && slices.Equal(v.Also, o.Also) && slices.Equal(v.Tasks, o.Tasks)
}

// awakeGroupOf is the first group whose rule matches, however long the
// author is silent.
func awakeGroupOf(f *Facts, now int64) model.PullGroup {
	if f.CI == CIRed && f.MainRed {
		return model.PullGroupMainRed
	}
	if f.CI == CIBlocked {
		return model.PullGroupCIBlocked
	}
	if f.Draft {
		return draftGroupOf(f)
	}
	switch {
	case f.CI == CIRed:
		return model.PullGroupReadyRed
	case f.CI != CIGreen && f.CI != CIRunning:
		return model.PullGroupNoCI
	case f.DNM:
		return model.PullGroupDNM
	case f.Reviews == ReviewsUnread:
		return model.PullGroupReviewsUnread
	case f.BaseGone:
		return model.PullGroupRetarget
	case f.Mergeable == model.PullMergeableNo:
		return model.PullGroupConflicts
	case f.Reviews != ReviewsRead && f.CI == CIRunning:
		return model.PullGroupInProgress
	case f.Reviews != ReviewsRead:
		return model.PullGroupCIOnly
	case slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.UnansweredSince != 0 }):
		return model.PullGroupAwaitingAuthor
	case len(f.awaited()) > 0:
		if at := f.silentAt(); at != 0 && now >= at {
			return model.PullGroupReviewersSilent
		}
		return model.PullGroupAwaitingReview
	case f.approved(), f.unreviewed():
		return approvedGroupOf(f)
	default:
		return model.PullGroupNoReviewer
	}
}

func draftGroupOf(f *Facts) model.PullGroup {
	switch {
	case f.CI == CIRed:
		return model.PullGroupDraftRed
	case f.CI == CIGreen && !f.DNM:
		return model.PullGroupDraftGreen
	case f.CI != CIGreen && f.CI != CIRunning:
		return model.PullGroupDraftNoCI
	case f.DNM:
		return model.PullGroupDNM
	default:
		return model.PullGroupInProgress
	}
}

func approvedGroupOf(f *Facts) model.PullGroup {
	switch {
	case f.MergeState == model.PullMergeStateBehind:
		return model.PullGroupApprovedBehind
	case f.CI != CIGreen:
		return model.PullGroupInProgress
	case f.MergeState == model.PullMergeStateReady:
		return model.PullGroupApprovedMerge
	case f.MergeState == model.PullMergeStateBlocked:
		return model.PullGroupApprovedBlocked
	default:
		return model.PullGroupInProgress // not known, so nobody is told to merge
	}
}

// hasApprovedGroup tells whether the group is one of those no review holds.
func hasApprovedGroup(group model.PullGroup) bool {
	return group == model.PullGroupApprovedBehind || group == model.PullGroupApprovedMerge || group == model.PullGroupApprovedBlocked
}

// approves tells whether the approval of a reviewer stands: it outlives a
// push, unless another was asked for.
func (f *Facts) approves(r *Reviewer) bool {
	return r.State == model.PullReviewApproved && !r.asked(f.LastPush)
}

// approved: somebody approves, and nobody requests changes.
func (f *Facts) approved() bool {
	approved := false
	for i := range f.Reviewers {
		if f.Reviewers[i].State == model.PullReviewChangesRequested {
			return false
		}
		approved = approved || f.approves(&f.Reviewers[i])
	}
	return approved
}

// unreviewed: nobody approves, and nobody has to: the repo asks for no review,
// and no person does for this one. Who was asked for one, a team too, is waited
// for in any repo until they approve, whatever else they said, unless the request
// was withdrawn; so is who requests changes.
func (f *Facts) unreviewed() bool {
	return f.ReviewNotRequired && !f.TeamAsked && !f.approved() && !slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool {
		return r.State == model.PullReviewChangesRequested || r.Requested || r.RequestedAt != 0
	})
}

// owes tells whether a reviewer owes a review: one is asked for, or the
// author answered all they said and they do not approve yet. Not who only
// commented, and is not asked any more.
func (f *Facts) owes(r *Reviewer) bool {
	if r.asked(f.LastPush) {
		return true
	}
	let := r.State == model.PullReviewCommented && r.WithdrawnAt > r.ReviewedAt
	return r.State != "" && r.State != model.PullReviewApproved && r.UnansweredSince == 0 && !let
}

// awaited are the reviewers it waits for. Once it is approved, or need not be,
// and may be merged, those are only the ones asked for a review: who once had a question
// and got the answer does not hold it.
func (f *Facts) awaited() []Reviewer {
	enough := (f.approved() || f.unreviewed()) && f.MergeState != model.PullMergeStateBlocked
	var awaited []Reviewer
	for _, r := range f.Reviewers {
		if r.asked(f.LastPush) || !enough && f.owes(&r) {
			awaited = append(awaited, r)
		}
	}
	return awaited
}

// authorSince is since when the author has the move in a group, or was last
// seen if that is later; 0 when neither is known.
func (f *Facts) authorSince(group model.PullGroup) int64 {
	rule := ruleOf(group)
	came := rule.since
	if rule.came != nil {
		came = rule.came
	}
	return max(f.LastAuthor, came(f))
}

// asleepAt is the first second the author has had the move in a group for too
// long, 0 when that never comes.
func (f *Facts) asleepAt(group model.PullGroup) int64 {
	if ruleOf(group).sleep == 0 || f.Reviews != ReviewsRead {
		return 0
	}
	return after(f.authorSince(group), DormantAfter)
}

// silentAt is the first second one of who was asked for a review is silent, 0
// when none was: the author can remind them. They have the time from the last
// request, the last move of the author and their own last review; that of
// another does not speak for them.
func (f *Facts) silentAt() int64 {
	since, asked := f.LastAuthor, false
	var reviewed int64
	for _, r := range f.Reviewers {
		if !r.asked(f.LastPush) {
			continue
		}
		since = max(since, f.owesSince(&r))
		if !asked || r.ReviewedAt < reviewed {
			reviewed = r.ReviewedAt
		}
		asked = true
	}
	if !asked {
		return 0
	}
	return after(max(since, reviewed), SilentAfter)
}

// owesSince is since when a reviewer owes a review. Nobody has to review a
// draft.
func (f *Facts) owesSince(r *Reviewer) int64 {
	if r.asked(f.LastPush) {
		if r.State != "" && r.RequestedAt <= r.StateAt { // given once, before the push
			return max(f.LastPush, f.ReadySince)
		}
		return cmp.Or(max(r.RequestedAt, f.ReadySince), f.LastPush, f.LastAuthor, f.Updated)
	}
	return cmp.Or(max(r.AnsweredAt, r.ReviewedAt, f.ReadySince), f.Updated)
}

// after is the first second more than d after t, 0 when t is not known.
func after(t int64, d time.Duration) int64 {
	if t == 0 {
		return 0
	}
	return t + int64(d/time.Second) + 1
}

// earlier is the earlier of the times that are known.
func earlier(a, b int64) int64 {
	if a == 0 || b == 0 {
		return max(a, b)
	}
	return min(a, b)
}

func unknown(*Facts) int64 { return 0 }

// ciEnded is when CI had its last word: of the head, none since it was pushed.
func ciEnded(f *Facts) int64 {
	if f.Stale {
		return cmp.Or(f.LastPush, f.HeadFinished)
	}
	return f.HeadFinished
}

// ciBlamed is since when a red CI is for who has to repair it: the owner of
// the default branch, or the author once it is theirs again. That it ends changes
// nothing for who repairs what failed before.
func ciBlamed(f *Facts) int64 { return max(cmp.Or(f.FailingAt, ciEnded(f)), f.MainOwnerAt) }

// ciRuns is since when CI runs or waits to, 0 when it does not.
func ciRuns(f *Facts) int64 {
	if f.CI != CIRunning {
		return 0
	}
	return f.HeadCreated
}

// changed is all that is known of a base that moved before it was looked at.
func changed(f *Facts) int64 { return max(f.LastPush, f.Updated) }

func baseGone(f *Facts) int64 { return cmp.Or(f.BaseGoneSince, changed(f)) }

func baseGoneOrAnswer(f *Facts) int64 { return max(f.BaseGoneSince, lastAnswer(f)) }

func conflict(f *Facts) int64 { return cmp.Or(f.ConflictSince, changed(f)) }

func conflictOrAnswer(f *Facts) int64 { return max(f.ConflictSince, lastAnswer(f)) }

// behind is since when an approved one has to have the newest commits of its
// base: before the approval that held nobody.
func behind(f *Facts) int64 {
	if f.BehindSince == 0 {
		return changed(f)
	}
	return max(f.BehindSince, reviewedAt(f), f.WithdrawnAt)
}

func behindOrApproval(f *Facts) int64 { return max(f.BehindSince, approvedAt(f)) }

// reviewable is since when somebody is to be asked for a review.
func reviewable(f *Facts) int64 { return max(cmp.Or(f.ReadySince, f.LastPush), f.WithdrawnAt) }

// firstWord is since when the first word waits for an answer.
func firstWord(f *Facts) int64 {
	var first int64
	for _, r := range f.Reviewers {
		first = earlier(first, r.UnansweredSince)
	}
	return first
}

// lastAnswer is when a reviewer last gave the author the move.
func lastAnswer(f *Facts) int64 {
	last := lastApproval(f)
	for _, r := range f.Reviewers {
		last = max(last, r.UnansweredSince)
	}
	return last
}

func lastApproval(f *Facts) int64 {
	var last int64
	for _, r := range f.Reviewers {
		if f.approves(&r) {
			last = max(last, cmp.Or(r.StateAt, r.ReviewedAt))
		}
	}
	return last
}

// reviewedAt is since when no review holds it: the last approval, or, where it
// needs none, since it was ready for one, or the last word of a reviewer: the author
// had the move from then on, to answer it and to merge.
func reviewedAt(f *Facts) int64 {
	if !f.unreviewed() {
		return lastApproval(f)
	}
	at := reviewable(f)
	for _, r := range f.Reviewers {
		at = max(at, r.ReviewedAt)
	}
	return at
}

// approvedAt is when it was approved, or needed no approval, and green, and no
// other review was asked for any more.
func approvedAt(f *Facts) int64 {
	approved := reviewedAt(f)
	if approved == 0 && !f.unreviewed() {
		return 0
	}
	return max(approved, f.HeadFinished, f.WithdrawnAt)
}

// firstTask is since when the first of who it waits for owes a review.
func firstTask(f *Facts) int64 {
	var first int64
	for _, r := range f.awaited() {
		first = earlier(first, f.owesSince(&r))
	}
	return first
}

// alsoOf are the obstacles the group does not tell of.
func alsoOf(f *Facts, group model.PullGroup, asleep bool) []model.PullTag {
	var also []model.PullTag
	add := func(tag model.PullTag, is bool, told ...model.PullGroup) {
		if is && !slices.Contains(told, group) {
			also = append(also, tag)
		}
	}
	add(model.PullTagOpenThreads, f.OpenThreads > 0, model.PullGroupAwaitingAuthor)
	add(model.PullTagConflicts, f.Mergeable == model.PullMergeableNo, model.PullGroupConflicts)
	add(model.PullTagBehind, f.MergeState == model.PullMergeStateBehind, model.PullGroupApprovedBehind)
	add(model.PullTagCIOutdated, f.Stale, model.PullGroupNoCI, model.PullGroupDraftNoCI)
	add(model.PullTagNoCI, f.NoRun && !f.Stale && f.CI == CIGreen)
	add(model.PullTagNoReviewer, f.Reviews == ReviewsRead && !f.Draft && !f.DNM && !f.TeamAsked && !f.ReviewNotRequired &&
		!slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.reviews() }),
		model.PullGroupNoReviewer)
	add(model.PullTagBaseGone, f.BaseGone, model.PullGroupRetarget)
	add(model.PullTagDormant, asleep, model.PullGroupDormant)
	add(model.PullTagDoNotMerge, f.DNM, model.PullGroupDNM)
	add(model.PullTagCIRunning, f.failing)
	return also
}

// tasksOf are the reviews owed in a group.
func tasksOf(f *Facts, group model.PullGroup, now int64) []Task {
	if f.Draft || len(f.Reviewers) == 0 {
		return nil
	}
	if group == model.PullGroupDNM {
		// not to be merged is still to be reviewed
		unmarked := *f
		unmarked.DNM = false
		group = awakeGroupOf(&unmarked, now)
	}
	if !ruleOf(group).tasks {
		return nil
	}
	var tasks []Task
	for _, r := range f.Reviewers {
		if !f.owes(&r) {
			continue
		}
		task := Task{Login: r.Login, Kind: model.PullTaskReReview, Since: max(f.owesSince(&r), f.Reopened)}
		if r.State == "" {
			task.Kind = model.PullTaskReview
		}
		tasks = append(tasks, task)
	}
	return tasks
}

func sortReviewers(reviewers []Reviewer) {
	slices.SortFunc(reviewers, func(a, b Reviewer) int { return strings.Compare(loginKey(a.Login), loginKey(b.Login)) })
}

// loginKey is what the logins of one account have in common: a forge keeps
// the case one was made with, and takes any.
func loginKey(login string) string {
	return model.LoginKey(login)
}

func sameLogin(a, b string) bool {
	return loginKey(a) == loginKey(b)
}

func hasLogin(logins []string, login string) bool {
	return slices.ContainsFunc(logins, func(l string) bool { return sameLogin(l, login) })
}

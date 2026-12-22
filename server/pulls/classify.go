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

// What each open pull request waits for and whose move it is.
//
// Fold makes the review of a pull request, its timeline and threads as the
// forge has them, into an Activity. Classify makes the facts about it and
// the time into a Verdict. Both are pure: no store, no forge, no clock.
//
// Times are unix seconds, 0 when unknown. Logins are compared by sameLogin
// and told as they are given.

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

// Reviewer is a person who was asked to review a pull request, or did.
type Reviewer struct {
	Login string
	// Requested: a review of theirs is requested now, since RequestedAt.
	Requested   bool
	RequestedAt int64
	// State is their verdict, "" without a review. ReviewedAt is their last
	// review; StateAt the one that gave the verdict.
	State      model.PullReviewState
	ReviewedAt int64
	StateAt    int64
}

// Activity is what happened in the review of a pull request.
type Activity struct {
	// Reviewers are people, each once, neither bots nor teams.
	Reviewers []Reviewer
	// LastPush is the last push of anybody.
	LastPush int64
	// LastAuthor is the last move of the author: opening it, a push, a
	// comment, a review, a request for one or an answer in a thread.
	LastAuthor int64
	// LastFeedback is the last word of a reviewer or a maintainer that asks
	// something of the author, but for those in threads.
	LastFeedback int64
	// ReadySince is when it stopped being a draft, 0 when it never was one.
	ReadySince int64
	Threads    int
	// OpenThreads wait for the author, the first since FirstOpenThreadAt.
	OpenThreads       int
	FirstOpenThreadAt int64
}

// Reviews is whether the reviews of a pull request are known.
type Reviews string

const (
	// ReviewsUnread: they will be read; the Activity does not count.
	ReviewsUnread Reviews = ""
	// ReviewsRead: the Activity tells of them.
	ReviewsRead Reviews = "read"
	// ReviewsUnsupported: the forge does not tell of them. The pull request
	// is judged by its CI and its base alone: it is never approved, dormant
	// or awaiting anybody, and in PullGroupCIOnly once green.
	ReviewsUnsupported Reviews = "unsupported"
)

// Facts are what Classify judges a pull request by.
//
// Who writes them on a push has to set Stale until CI knows the new head,
// Mergeable to unknown until the forge computed it anew, and LastPush, with
// LastAuthor if the author pushed; on a push to its base, Mergeable. No time
// may be later than the time it is judged at.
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
	// HeadFinished is when that pipeline finished, else when it started,
	// else when it was created.
	HeadFinished int64
	// MainRed: CI is red only on what the default branch fails too. It is
	// set only with MainOwner, who is to repair that.
	MainRed   bool
	MainOwner string

	// BaseGone: its base is not the default branch, and no open pull request
	// has that branch any more.
	BaseGone bool
	// Mergeable and MergeState are told together: while Mergeable is
	// unknown, MergeState does not count.
	Mergeable  model.PullMergeable
	MergeState model.PullMergeState

	Reviews Reviews
	Activity

	// Updated is when anything of it changed on the forge.
	Updated int64
}

// Task is what a reviewer owes, since when.
type Task struct {
	Login string
	Kind  model.PullTaskKind
	Since int64
}

// Verdict is what Classify tells of a pull request.
type Verdict struct {
	Group model.PullGroup
	Role  model.PullRole
	// Movers are the logins of who has the move, sorted. An admin is not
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

// owed is what the reviewers owe in a group.
type owed int

const (
	owedNothing owed = iota // the author has to move first
	owedAsked               // who was asked still owes the first review
	owedMoved               // and who reviewed before the last move another
	owedVerdict             // and who gave no verdict one
)

// groupRule is what is told of a group.
type groupRule struct {
	group model.PullGroup
	role  model.PullRole
	owed  owed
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
	{group: model.PullGroupMainRed, role: model.PullRoleMainOwner, owed: owedMoved, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupDraftRed, role: authorRole, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupReadyRed, role: authorRole, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupCIBlocked, role: model.PullRoleAdmin, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupNoCI, role: authorRole, sleep: sleepTag, since: ciEnded},
	{group: model.PullGroupDraftGreen, role: authorRole, sleep: sleepGroup, since: ciEnded},
	{group: model.PullGroupDraftNoCI, role: authorRole, sleep: sleepGroup, since: ciEnded},
	// since when, and what is owed, is that of the group it fell asleep in
	{group: model.PullGroupDormant, role: authorRole, since: unknown},
	// what is owed is judged as if it were not marked
	{group: model.PullGroupDNM, role: nobodyRole, sleep: sleepGroup, since: unknown},
	{group: model.PullGroupPending, role: nobodyRole, since: unknown},
	{group: model.PullGroupRetarget, role: authorRole, sleep: sleepGroup, since: changed, came: lastAnswer},
	{group: model.PullGroupConflicts, role: authorRole, sleep: sleepGroup, since: changed, came: lastAnswer},
	{group: model.PullGroupCIOnly, role: nobodyRole, since: ciEnded},
	{group: model.PullGroupApprovedBehind, role: authorRole, sleep: sleepGroup, since: changed, came: approvedAt},
	{group: model.PullGroupApprovedMerge, role: authorRole, owed: owedMoved, sleep: sleepGroup, since: approvedAt},
	{group: model.PullGroupApprovedBlocked, role: authorRole, sleep: sleepGroup, since: approvedAt},
	{group: model.PullGroupAwaitingAuthor, role: authorRole, owed: owedAsked, sleep: sleepGroup, since: askedAuthor},
	{group: model.PullGroupNoReviewer, role: authorRole, sleep: sleepGroup, since: reviewable},
	{
		group: model.PullGroupReviewersSilent, role: authorRole, owed: owedMoved, sleep: sleepGroup, since: firstReview,
		came: (*Facts).silentAt,
	},
	{group: model.PullGroupAwaitingReview, role: reviewerRole, owed: owedVerdict, since: firstReview},
	// a ready one soon passes; a draft may wait for an approval of its
	// pipeline for ever, see dormantAt
	{group: model.PullGroupWaiting, role: nobodyRole, owed: owedMoved, since: unknown},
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
	if f.Mergeable != model.PullMergeableYes && f.Mergeable != model.PullMergeableNo {
		f.Mergeable, f.MergeState = model.PullMergeableUnknown, model.PullMergeStateUnknown
	}
	if f.MergeState == model.PullMergeStateConflicts {
		f.Mergeable = model.PullMergeableNo
	}
	if f.Reviews != ReviewsRead {
		f.Activity = Activity{}
		return
	}
	reviewers := make([]Reviewer, 0, len(f.Reviewers))
	for _, r := range f.Reviewers {
		// neither the author nor who has no account any more can owe a review
		if r.Login != "" && !sameLogin(r.Login, f.Author) && (r.Requested || r.State != "") {
			reviewers = append(reviewers, r)
		}
	}
	sortReviewers(reviewers)
	f.Reviewers = reviewers
}

// flips are the only times from which on decide may next tell another
// verdict, in order. That a group begun later falls asleep comes after it
// began.
func (f *Facts) flips(now int64) []int64 {
	flips := []int64{f.silentAt(), after(f.LastAuthor, DormantAfter), f.dormantAt(awakeGroupOf(f, now))}
	slices.Sort(flips)
	return flips
}

// decide is the verdict at a time, without when it changes.
func decide(f *Facts, now int64) Verdict {
	awake := awakeGroupOf(f, now)
	group, since := awake, ruleOf(awake).since(f)
	if at := f.dormantAt(awake); at != 0 && now >= at {
		group, since = model.PullGroupDormant, f.authorSince(awake)
	}
	v := Verdict{
		Group: group,
		Role:  ruleOf(group).role,
		Since: cmp.Or(since, f.Updated),
		Also:  alsoOf(f, group, now),
		// the author may sleep: that takes nothing from the reviewers
		Tasks: tasksOf(f, awake, now),
	}
	switch v.Role {
	case model.PullRoleAuthor:
		switch {
		case f.Author == "":
			v.Orphan = model.PullOrphanNoAuthor
		case f.AuthorBot:
			v.Orphan = model.PullOrphanBotAuthor
		default:
			v.Movers = []string{f.Author}
		}
	case model.PullRoleMainOwner:
		if f.MainOwner == "" {
			v.Orphan = model.PullOrphanNoMainOwner
		} else {
			v.Movers = []string{f.MainOwner}
		}
	case model.PullRoleReviewer:
		for _, t := range v.Tasks {
			v.Movers = append(v.Movers, t.Login)
		}
		if len(v.Movers) == 0 {
			v.Orphan = model.PullOrphanNoReviewer
		}
	}
	if group == model.PullGroupDNM && f.Reviews == ReviewsRead && f.dormantAt(group) == 0 {
		v.Orphan = model.PullOrphanParked
	}
	return v
}

func (v Verdict) equal(o Verdict) bool {
	return v.Group == o.Group && v.Role == o.Role && v.Since == o.Since && v.Orphan == o.Orphan &&
		slices.Equal(v.Movers, o.Movers) && slices.Equal(v.Also, o.Also) && slices.Equal(v.Tasks, o.Tasks)
}

// awakeGroupOf is the first group whose rule matches, however long the
// author is silent.
func awakeGroupOf(f *Facts, now int64) model.PullGroup {
	if f.CI == CIRed && f.MainRed {
		return model.PullGroupMainRed
	}
	if f.Draft {
		return draftGroupOf(f)
	}
	switch {
	case f.CI == CIRed:
		return model.PullGroupReadyRed
	case f.CI == CIBlocked:
		return model.PullGroupCIBlocked
	case f.CI != CIGreen && f.CI != CIRunning:
		return model.PullGroupNoCI
	case f.DNM:
		return model.PullGroupDNM
	case f.Reviews == ReviewsUnread:
		return model.PullGroupPending
	case f.BaseGone:
		return model.PullGroupRetarget
	case f.Mergeable == model.PullMergeableNo:
		return model.PullGroupConflicts
	case f.Reviews != ReviewsRead && f.CI == CIRunning:
		return model.PullGroupWaiting
	case f.Reviews != ReviewsRead:
		return model.PullGroupCIOnly
	case f.approved():
		return approvedGroupOf(f)
	case f.OpenThreads > 0 || f.objected() || f.LastFeedback > f.LastAuthor:
		return model.PullGroupAwaitingAuthor
	case len(f.Reviewers) == 0:
		return model.PullGroupNoReviewer
	}
	if at := f.silentAt(); at != 0 && now >= at {
		return model.PullGroupReviewersSilent
	}
	return model.PullGroupAwaitingReview
}

func draftGroupOf(f *Facts) model.PullGroup {
	switch {
	case f.CI == CIRed:
		return model.PullGroupDraftRed
	case f.CI == CIGreen && !f.DNM:
		return model.PullGroupDraftGreen
	case f.CI != CIGreen && f.CI != CIRunning && f.CI != CIBlocked:
		return model.PullGroupDraftNoCI
	case f.DNM:
		return model.PullGroupDNM
	default:
		return model.PullGroupWaiting
	}
}

func approvedGroupOf(f *Facts) model.PullGroup {
	switch {
	case f.MergeState == model.PullMergeStateBehind:
		return model.PullGroupApprovedBehind
	case f.OpenThreads > 0:
		return model.PullGroupAwaitingAuthor
	case f.CI != CIGreen:
		return model.PullGroupWaiting
	case f.MergeState == model.PullMergeStateReady:
		return model.PullGroupApprovedMerge
	case f.MergeState != model.PullMergeStateBlocked:
		return model.PullGroupWaiting // not known, so nobody is told to merge
	case slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool { return r.Requested && !f.approves(r) }):
		// the approval the forge wants may be the one still asked for
		return model.PullGroupAwaitingReview
	default:
		return model.PullGroupApprovedBlocked
	}
}

// approves tells whether the approval of a reviewer stands: it outlives a
// push, unless another is asked for.
func (f *Facts) approves(r Reviewer) bool {
	return r.State == model.PullReviewApproved && (!r.Requested || r.ReviewedAt >= f.LastPush)
}

// approved: somebody approves, and nobody requests changes.
func (f *Facts) approved() bool {
	return slices.ContainsFunc(f.Reviewers, f.approves) && !slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool {
		return r.State == model.PullReviewChangesRequested
	})
}

// objected: changes were requested, and the author has not moved since. A
// forge keeps a request for changes until the next review, so it alone tells
// nothing.
func (f *Facts) objected() bool {
	return slices.ContainsFunc(f.Reviewers, func(r Reviewer) bool {
		return r.State == model.PullReviewChangesRequested && f.LastAuthor <= cmp.Or(r.StateAt, r.ReviewedAt)
	})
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

// dormantAt is the first second a pull request in a group is dormant, 0 when
// it never is.
func (f *Facts) dormantAt(group model.PullGroup) int64 {
	sleeps := ruleOf(group).sleep == sleepGroup || f.Draft && group == model.PullGroupWaiting
	if !sleeps || f.Reviews != ReviewsRead {
		return 0
	}
	return after(f.authorSince(group), DormantAfter)
}

// silentAt is the first second the requested reviewers are silent, 0 when
// one has reviewed or it is not known since when they are asked.
func (f *Facts) silentAt() int64 {
	var first int64
	for _, r := range f.Reviewers {
		if r.State != "" {
			return 0
		}
		first = earlier(first, f.reviewSince(r))
	}
	return after(first, SilentAfter)
}

// moved is when the pull request last moved, by its author or a push.
func (f *Facts) moved() int64 {
	return max(f.LastPush, f.LastAuthor)
}

// reviewSince is since when a reviewer could have given the review asked of
// them: nobody has to review a draft.
func (f *Facts) reviewSince(r Reviewer) int64 {
	return cmp.Or(max(r.RequestedAt, f.ReadySince), f.moved(), f.Updated)
}

// reReviewSince is since when a reviewer owes another review.
func (f *Facts) reReviewSince(r Reviewer) int64 {
	since := max(f.moved(), r.ReviewedAt)
	if r.Requested {
		since = max(since, r.RequestedAt)
	}
	return cmp.Or(since, f.Updated)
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

func ciEnded(f *Facts) int64 { return f.HeadFinished }

// changed: nothing tells when a base moved.
func changed(f *Facts) int64 { return max(f.LastPush, f.Updated) }

func reviewable(f *Facts) int64 { return cmp.Or(f.ReadySince, f.LastPush) }

func askedAuthor(f *Facts) int64 { return cmp.Or(f.FirstOpenThreadAt, f.LastFeedback) }

// approvedAt is when it was both approved and green.
func approvedAt(f *Facts) int64 {
	var approved int64
	for _, r := range f.Reviewers {
		if f.approves(r) {
			approved = max(approved, cmp.Or(r.StateAt, r.ReviewedAt))
		}
	}
	if approved == 0 {
		return 0
	}
	return max(approved, f.HeadFinished)
}

// lastAnswer is when a reviewer last gave the author the move.
func lastAnswer(f *Facts) int64 { return max(approvedAt(f), f.LastFeedback) }

// firstReview is since when the first of the reviews owed is.
func firstReview(f *Facts) int64 {
	var first int64
	for _, t := range reviewsOwed(f, owedVerdict) {
		first = earlier(first, t.Since)
	}
	return first
}

// alsoOf are the obstacles the group does not tell of.
func alsoOf(f *Facts, group model.PullGroup, now int64) []model.PullTag {
	var also []model.PullTag
	add := func(tag model.PullTag, is bool, told ...model.PullGroup) {
		if is && !slices.Contains(told, group) {
			also = append(also, tag)
		}
	}
	add(model.PullTagOpenThreads, f.OpenThreads > 0, model.PullGroupAwaitingAuthor)
	add(model.PullTagConflicts, f.Mergeable == model.PullMergeableNo, model.PullGroupConflicts)
	add(model.PullTagBehind, f.MergeState == model.PullMergeStateBehind, model.PullGroupApprovedBehind)
	add(model.PullTagStale, f.Stale, model.PullGroupNoCI, model.PullGroupDraftNoCI)
	add(model.PullTagNoReviewer, f.Reviews == ReviewsRead && !f.Draft && !f.DNM && len(f.Reviewers) == 0,
		model.PullGroupNoReviewer)
	add(model.PullTagBaseGone, f.BaseGone, model.PullGroupRetarget)
	asleep := after(f.LastAuthor, DormantAfter)
	add(model.PullTagDormant, ruleOf(group).sleep == sleepTag && asleep != 0 && now >= asleep)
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
	if group == model.PullGroupAwaitingAuthor && (f.OpenThreads > 0 || f.objected()) {
		// a question is no reason not to review, a flaw is
		return nil
	}
	return reviewsOwed(f, ruleOf(group).owed)
}

func reviewsOwed(f *Facts, owes owed) []Task {
	if owes == owedNothing {
		return nil
	}
	var tasks []Task
	for _, r := range f.Reviewers {
		switch {
		case r.State == "":
			tasks = append(tasks, Task{Login: r.Login, Kind: model.PullTaskReview, Since: f.reviewSince(r)})
		case owes == owedAsked || f.approves(r):
		case owes == owedVerdict || r.ReviewedAt < f.moved():
			tasks = append(tasks, Task{Login: r.Login, Kind: model.PullTaskReReview, Since: f.reReviewSince(r)})
		}
	}
	return tasks
}

func sortReviewers(reviewers []Reviewer) {
	slices.SortFunc(reviewers, func(a, b Reviewer) int { return strings.Compare(loginKey(a.Login), loginKey(b.Login)) })
}

// loginKey is what the logins of one account have in common: a forge keeps
// the case one was made with, and takes any.
func loginKey(login string) string {
	return strings.ToLower(login)
}

func sameLogin(a, b string) bool {
	return loginKey(a) == loginKey(b)
}

func hasLogin(logins []string, login string) bool {
	return slices.ContainsFunc(logins, func(l string) bool { return sameLogin(l, login) })
}

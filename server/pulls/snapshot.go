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
	"slices"
	"time"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// mergeSettle is how long after a push to its head or its base the forge may
// still tell whether a pull request merged before it.
const mergeSettle = 10 * time.Second

// snapshot is what the forge told of a pull request, asked for at began.
type snapshot struct {
	told  *forge_types.PullSnapshot
	began time.Time
	now   time.Time
	// automation are the logins CI is known to report with.
	automation []string
	// threads are those kept of it.
	threads []*model.PullThread
}

// write is the change of the row to the snapshot. It gives the threads to
// keep in place of those kept, nil when they are the same. False when the
// snapshot is of before the row.
func (s *snapshot) write(row *model.Pull) (threads []*model.PullThread, ok bool) {
	told := s.told
	if told.UpdatedAt < row.ForgeUpdatedAt && s.now.Sub(time.Unix(row.SyncedAt, 0)) < askLag || unproven(row, &told.PullRequest) {
		return nil, false
	}
	asked := row.ReviewAskedAt
	merge(&told.PullRequest, s.now)(row)
	row.ReviewAskedAt = asked // that it ended asks for no other read than this

	kept := make(map[string]*model.PullThread, len(s.threads))
	for _, t := range s.threads {
		kept[t.ForgeID] = t
	}
	review := Review{
		Author: row.Author, AuthorBot: told.AuthorBot, Opened: row.CreatedAt, Automation: s.automation,
		Events: s.events(row),
	}
	avatars := make(map[string]string)
	seen := func(u forge_types.PullUser) User {
		avatars[loginKey(u.Login)] = cmp.Or(avatars[loginKey(u.Login)], u.Avatar)
		return userOf(u)
	}
	for _, r := range told.Requested {
		if !r.Team {
			review.Requested = append(review.Requested, seen(r.PullUser))
		}
	}
	for i := range told.Events {
		e := &told.Events[i]
		seen(e.Actor)
		if e.Maintainer && e.Kind == forge_types.PullEventComment {
			review.Maintainers = append(review.Maintainers, e.Actor.Login)
		}
	}
	for i := range told.Threads {
		t := &told.Threads[i]
		thread := Thread{Resolved: t.Resolved, ResolvedBy: t.ResolvedBy}
		if t.Resolved {
			before := kept[t.ID]
			switch {
			case before != nil && before.Resolved:
				thread.ResolvedAt = before.ResolvedAt
			case row.ReviewOf != 0: // since the last read
				thread.ResolvedAt = s.now.Unix()
			}
		}
		for _, c := range t.Comments {
			thread.Comments = append(thread.Comments, Comment{Author: seen(c.Author), At: c.At})
		}
		review.Threads = append(review.Threads, thread)
		threads = append(threads, threadRow(row, t, thread))
	}

	a, _ := Fold(review, s.now)
	row.AuthorBot = told.AuthorBot
	row.LastPushAt, row.LastAuthorAt = a.LastPush, a.LastAuthor
	row.ReadySince, row.WithdrawnAt = a.ReadySince, a.WithdrawnAt
	row.Threads, row.OpenThreads = a.Threads, a.OpenThreads
	row.Reviewers = nil
	for _, r := range a.Reviewers {
		row.Reviewers = append(row.Reviewers, model.PullReviewer{
			Login: r.Login, Avatar: avatars[loginKey(r.Login)], Requested: r.Requested, RequestedAt: r.RequestedAt, WithdrawnAt: r.WithdrawnAt,
			State: r.State, StateAt: r.StateAt, ReviewedAt: r.ReviewedAt,
			UnansweredSince: r.UnansweredSince, AnsweredAt: r.AnsweredAt,
		})
	}
	for _, r := range told.Requested {
		if r.Team {
			row.Reviewers = append(row.Reviewers, model.PullReviewer{Login: r.Login, Avatar: r.Avatar, Team: true, Requested: true})
		}
	}
	if row.State == model.PullOpen {
		mergeable(row, &told.PullMerge, s.began, s.now)
	}
	// one of before the row all the same is taken for it, the forge late for long
	row.ReviewOf = max(told.UpdatedAt, row.ForgeUpdatedAt)
	row.ReviewReadAt = s.began.Unix()
	row.ReviewFailedAt, row.ReviewRetryAt, row.ReviewTries = 0, 0, 0
	if row.State != model.PullOpen {
		row.History, row.HistoryOf, row.HistoryVersion = historyOf(told.Events), row.ReviewOf, model.PullHistoryVersion
	}
	if sameThreads(s.threads, threads) {
		threads = nil
	} else if threads == nil {
		threads = []*model.PullThread{}
	}
	return threads, true
}

// reporters are the logins the snapshots show CI to report with, besides those
// known.
func reporters(told []*forge_types.PullSnapshot, known []string) []string {
	r := Review{Automation: known}
	for _, t := range told {
		for i := range t.Events {
			if e := &t.Events[i]; e.Kind == forge_types.PullEventComment {
				r.Events = append(r.Events, Event{Kind: EventComment, Actor: userOf(e.Actor), Body: e.Body})
			}
		}
	}
	return learnAutomation(r)
}

// events are those of the timeline, with the push of the head among them: a
// forge tells the time of a forced one only.
func (s *snapshot) events(row *model.Pull) []Event {
	events := make([]Event, 0, len(s.told.Events)+1)
	for i := range s.told.Events {
		e := &s.told.Events[i]
		kind := EventKind(e.Kind)
		if e.Kind == forge_types.PullEventForcePush {
			kind = EventPush
		}
		if e.Subject.Team {
			continue // nobody's own turn
		}
		events = append(events, Event{
			Kind: kind, At: e.At, Actor: userOf(e.Actor), Subject: userOf(e.Subject.PullUser),
			State: e.State, Dismissed: e.Dismissed, Body: e.Body,
		})
	}
	at := cmp.Or(row.HeadPushedAt, s.told.HeadCommittedAt)
	if at == 0 {
		return events
	}
	after := slices.IndexFunc(events, func(e Event) bool { return e.At > at })
	if after < 0 {
		after = len(events)
	}
	return slices.Insert(events, after, Event{Kind: EventPush, At: at})
}

func userOf(u forge_types.PullUser) User { return User{Login: u.Login, Bot: u.Bot} }

// threadRow is what is kept of a thread.
func threadRow(row *model.Pull, told *forge_types.PullThread, t Thread) *model.PullThread {
	_, open := t.Open(row.Author)
	kept := &model.PullThread{
		RepoID: row.RepoID, Number: row.Number, ForgeID: told.ID, Path: told.Path, Line: told.Line, URL: told.URL,
		Comments: told.Total, Open: open, Resolved: t.Resolved, ResolvedAt: t.ResolvedAt, ResolvedBy: told.ResolvedBy,
	}
	if n := len(told.Comments); n > 0 {
		last := told.Comments[n-1]
		kept.RootAuthor, kept.LastAuthor, kept.LastAt = told.Comments[0].Author.Login, last.Author.Login, last.At
	}
	return kept
}

func sameThreads(kept, told []*model.PullThread) bool {
	if len(kept) != len(told) {
		return false
	}
	byID := make(map[string]model.PullThread, len(kept))
	for _, t := range kept {
		of := *t
		of.ID = 0
		byID[t.ForgeID] = of
	}
	for _, t := range told {
		if byID[t.ForgeID] != *t {
			return false
		}
	}
	return true
}

// mergeable changes whether the row merges to what the forge told of its head,
// asked at began, and tells whether that is new. What it told right after a push
// may be of before it. While it computes, what is not known is asked for again,
// see mergesDue.
func mergeable(row *model.Pull, told *forge_types.PullMerge, began, now time.Time) bool {
	was := *row
	switch {
	case !told.BaseGone:
		row.BaseGoneSince = 0
	case row.BaseGoneSince == 0:
		row.BaseGoneSince = now.Unix()
	}
	switch {
	case told.Mergeable == model.PullMergeableUnknown:
		if row.MergeResetAt == 0 { // else asked for since the push
			held := row.MergeHeld
			switch row.Mergeable {
			case model.PullMergeableYes:
				held = row.MergeState
			case model.PullMergeableNo:
				held = model.PullMergeStateConflicts
			}
			unmergeable(row, now)
			row.MergeHeld = held
		}
	case row.MergeResetAt != 0 && began.Before(time.Unix(row.MergeResetAt, 0).Add(mergeSettle)):
		// may be of before the push
	default:
		row.Mergeable, row.MergeState, row.MergeResetAt, row.MergeHeld = told.Mergeable, told.MergeState, 0, ""
		if told.Mergeable == model.PullMergeableYes {
			row.ConflictSince = 0
		} else {
			row.ConflictSince = cmp.Or(row.ConflictSince, now.Unix())
		}
		if told.MergeState == model.PullMergeStateBehind {
			row.BehindSince = cmp.Or(row.BehindSince, now.Unix())
		} else {
			row.BehindSince = 0
		}
	}
	return row.Mergeable != was.Mergeable || row.MergeState != was.MergeState || row.MergeResetAt != was.MergeResetAt ||
		row.ConflictSince != was.ConflictSince || row.BehindSince != was.BehindSince || row.BaseGoneSince != was.BaseGoneSince
}

// FactsOf are the facts the row tells of an open pull request: all that Classify
// judges by but the settings of its repo. Without reviews its forge does not tell of any.
func FactsOf(row *model.Pull, reviews bool) Facts {
	f := Facts{
		Author: row.Author, AuthorBot: row.ByBot(), Draft: row.Draft, DNM: DoNotMerge(row.Title),
		CI: CINone, HeadFinished: row.HeadFinishedAt, HeadCreated: row.HeadCreatedAt, FailingAt: row.HeadFailingAt, Stale: row.HeadStale, NoRun: row.HeadPipelineID == 0,
		MainRed: row.MainOwner != "", MainOwner: row.MainOwner, MainOwnerAt: row.MainOwnerAt,
		BaseGone: row.BaseGoneSince != 0, BaseGoneSince: row.BaseGoneSince,
		Mergeable: row.Mergeable, MergeState: row.MergeState, ConflictSince: row.ConflictSince,
		BehindSince: row.BehindSince, Updated: row.ForgeUpdatedAt, Opened: row.CreatedAt, Reopened: row.ReopenedAt, Was: row.Group, WasSince: row.WaitingSince,
	}
	if row.HeadPipelineID != 0 {
		f.CI = CIOf(row.HeadStatus)
	} else {
		f.HeadFinished = row.LastPushAt // it has no CI since then
	}
	if row.Mergeable == model.PullMergeableUnknown && row.MergeHeld != "" {
		f.Mergeable, f.MergeState = model.PullMergeableYes, row.MergeHeld
		if row.MergeHeld == model.PullMergeStateConflicts {
			f.Mergeable = model.PullMergeableNo
		}
	}
	f.Reviews = ReviewsUnread
	switch {
	case row.ReviewOf != 0:
		f.Reviews = ReviewsRead
	case !reviews:
		f.Reviews = ReviewsUnsupported
	}
	f.LastPush, f.LastAuthor, f.ReadySince, f.WithdrawnAt = row.LastPushAt, row.LastAuthorAt, row.ReadySince, row.WithdrawnAt
	f.Threads, f.OpenThreads = row.Threads, row.OpenThreads
	for _, r := range row.Reviewers {
		if r.Team {
			f.TeamAsked = f.TeamAsked || r.Requested
		} else {
			f.Reviewers = append(f.Reviewers, Reviewer{
				Login: r.Login, Requested: r.Requested, RequestedAt: r.RequestedAt, WithdrawnAt: r.WithdrawnAt, State: r.State, ReviewedAt: r.ReviewedAt,
				StateAt: r.StateAt, UnansweredSince: r.UnansweredSince, AnsweredAt: r.AnsweredAt,
			})
		}
	}
	return f
}

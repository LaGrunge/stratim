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
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Writer writes the pull requests kept: the one way their rows are, so that
// every write is told.
type Writer struct {
	store store.PullStore
	// hub is given an event of each pull request that changed, nil for none
	hub *events.Hub
	// changed is told the repo of what changed with no event
	changed func(repoID int64)
	now     func() time.Time
	// read is the read whose writes they are, as store.PullSyncBegin numbered
	// it, 0 for none
	read int64
	// quiet has only the writes of a pull request that is or was open told
	quiet   bool
	forgeOf func(*model.Repo) (forge.Forge, error)
}

// settle is the last step of every write of a pull request of the repo: what it
// waits for, as follows from the whole row, its CI too, and from what is around it.
// As the change of Apply it may be called again.
func (w *Writer) settle(repo *model.Repo) func(*model.Pull, model.PullAround) bool {
	// not in the transaction: it may read the store
	tells, err := tellReviews(w.forgeOf, repo)
	return func(row *model.Pull, around model.PullAround) bool {
		changed := row.MainOwner != around.MainOwner
		if changed {
			row.MainOwner, row.MainOwnerAt = around.MainOwner, w.now().Unix()
		}
		if at := failingAt(row, around.Failing, w.now()); at != row.HeadFailingAt {
			row.HeadFailingAt, changed = at, true
		}
		// a forge that is not known just now tells what it did before
		tells := tells || err != nil && row.Reviews != model.PullReviewsUnsupported
		turn := turnOf(row, around.Settings, tells, w.now())
		changed = changed || !turn.Equal(&row.PullTurn)
		row.PullTurn = turn
		return changed
	}
}

// failingAt is since when the head of the row fails, as seen at now: since it was
// first seen to while it runs, and once it ended red.
func failingAt(row *model.Pull, failing bool, now time.Time) int64 {
	switch {
	case failing:
		return cmp.Or(row.HeadFailingAt, now.Unix())
	case row.HeadStatus.Failed():
		return row.HeadFailingAt
	}
	return 0
}

// during is the Writer of a read: types.ErrPullReadOver once a later one of
// the repo began.
func (w *Writer) during(read int64) *Writer {
	of := *w
	of.read = read
	return &of
}

// quietly is the Writer of what was before: nobody waits for it, and it is a lot.
func (w *Writer) quietly() *Writer {
	of := *w
	of.quiet = true
	return &of
}

// NewWriter makes a Writer. What a pull request waits for depends on whether the
// forge of its repo tells of reviews, so it asks forgeOf. It gives hub an event
// of each pull request that changed, and tells changed the repo of what changed
// with no event: how far its rows follow the forge. Either may be nil.
func NewWriter(st store.PullStore, forgeOf func(*model.Repo) (forge.Forge, error), hub *events.Hub, changed func(repoID int64)) *Writer {
	return &Writer{store: st, forgeOf: forgeOf, hub: hub, changed: changed, now: time.Now}
}

// Apply has change change the pull request of the repo with the number and
// writes the row if change tells it did, or if the CI of its head is another
// than the row has: false when nothing was written, as for a repo that is gone.
//
// A new row (Rev 0) is stored only if change tells it did. The row given
// is the one read, nil for one not read: when change tells it would change nothing
// of it, the store is not asked. Else change is called in the transaction of
// the write, on the row as the write before left it; it may be called again,
// and must not use the store. What it knows is to be of the row's time: a
// change made of what the forge told refuses what is older than the row, as
// merge does.
func (w *Writer) Apply(repo *model.Repo, number int64, row *model.Pull, change func(*model.Pull) bool) (bool, error) {
	if row != nil {
		if next := *row; !change(&next) {
			return false, nil
		}
	}
	was, is, err := w.store.PullApply(repo, number, w.read, change, w.settle(repo))
	return w.applied(repo, number, was, is, err)
}

// applyCI is Apply when only the CI may have changed. It tells whether the head of
// the pull request is the pipeline, and fails by now though it runs.
func (w *Writer) applyCI(repo *model.Repo, number, pipelineID int64) (failing bool, err error) {
	settle := w.settle(repo)
	was, is, err := w.store.PullApply(repo, number, w.read, unchanged, func(row *model.Pull, around model.PullAround) bool {
		changed := settle(row, around)
		failing = row.HeadPipelineID == pipelineID && row.HeadFailingAt != 0
		return changed
	})
	_, err = w.applied(repo, number, was, is, err)
	return failing, err
}

// applyReview is Apply of a read of the review of the pull request: change
// gives its threads too, nil for those kept to stay.
func (w *Writer) applyReview(repo *model.Repo, number int64, change func(*model.Pull) ([]*model.PullThread, bool)) (bool, error) {
	was, is, err := w.store.PullApplyReview(repo, number, change, w.settle(repo))
	return w.applied(repo, number, was, is, err)
}

// applied tells of a write of the store, and whether anything was written.
func (w *Writer) applied(repo *model.Repo, number int64, was, is *model.Pull, err error) (bool, error) {
	if err != nil {
		return false, fmt.Errorf("pull request %d of repo %d: %w", number, repo.ID, err)
	}
	if is == nil {
		return false, nil
	}
	if w.quiet && was.State != model.PullOpen && is.State != model.PullOpen {
		return true, nil
	}
	if shown(was, is) {
		w.updated(repo, is.Number, string(is.State), &is.PullTurn)
	} else {
		w.tell(repo.ID)
	}
	return true, nil
}

// shown tells whether anything one looking at the pull request sees changed
// that no other event tells: not when it was read, nor what is only counted
// with, nor how far its head pipeline is, whose own events tell that, its end too,
// but for its approval, which has none, and what it waits for since.
func shown(was, is *model.Pull) bool {
	seen := func(p *model.Pull) model.Pull {
		s := *p
		s.ID, s.Rev, s.SyncedAt, s.UnlistedAt = 0, 0, 0, 0
		s.LastPushAt, s.LastAuthorAt, s.HeadFinishedAt, s.HeadCreatedAt, s.HeadFailingAt, s.ReopenedAt = 0, 0, 0, 0, 0, 0
		s.Also = slices.DeleteFunc(slices.Clone(s.Also), func(tag model.PullTag) bool { return tag == model.PullTagCIRunning })
		if len(s.Also) == 0 {
			s.Also = nil
		}
		if s.HeadStatus != model.StatusBlocked {
			s.HeadStatus = ""
		}
		// each push to a base resets whether those into it merge: only a mark of it
		// is seen, which stays through that (ConflictSince, BehindSince)
		s.Mergeable, s.MergeState = "", ""
		s.MergeHeld = ""
		s.HeadPushedAt, s.MergeResetAt, s.BaseGoneSince = 0, 0, 0
		// what it waits for is seen, not what that follows from nor until when
		s.HeadStale, s.MainOwner, s.MainOwnerAt, s.FlipAt = false, "", 0, 0
		s.ReadySince, s.WithdrawnAt, s.Threads = 0, 0, 0
		// that it was read is seen once: before, nothing is told of its review
		s.ReviewOf, s.ReviewReadAt, s.ReviewAskedAt = min(s.ReviewOf, 1), 0, 0
		s.ReviewFailedAt, s.ReviewRetryAt, s.ReviewTries = 0, 0, 0
		s.History, s.HistoryOf, s.HistoryVersion = nil, 0, 0
		s.Reviewers = nil
		for _, r := range p.Reviewers {
			s.Reviewers = append(s.Reviewers, model.PullReviewer{
				Login: r.Login, Avatar: r.Avatar, Team: r.Team, Requested: r.Requested, State: r.State, StateAt: r.StateAt,
				UnansweredSince: r.UnansweredSince,
			})
		}
		return s
	}
	return was.Rev == 0 || !reflect.DeepEqual(seen(was), seen(is))
}

// StateGone is the state an event tells of a pull request that is forgotten:
// it is not open, and its forge does not tell how it ended.
const StateGone = "unknown"

// Delete forgets the row of the repo, unless its forge told of it since it was
// read.
func (w *Writer) Delete(repo *model.Repo, row *model.Pull) error {
	deleted, err := w.store.PullDelete(repo, row, w.read)
	if deleted {
		w.updated(repo, row.Number, StateGone, new(model.PullTurn))
	}
	return err
}

// find is the pull request of the repo with the number, nil if none is kept.
func (w *Writer) find(repoID, number int64) (*model.Pull, error) {
	row, err := w.store.PullFind(repoID, number)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil
	}
	return row, err
}

// updated tells that a pull request changed, after its row did.
func (w *Writer) updated(repo *model.Repo, number int64, state string, turn *model.PullTurn) {
	if w.hub == nil {
		w.tell(repo.ID)
		return
	}
	w.hub.Append(events.PullChanged(repo, number, state, turn, w.now()))
}

func (w *Writer) tell(repoID int64) {
	if w.changed != nil {
		w.changed(repoID)
	}
}

// unproven tells whether what a list of the open ones told is no proof that a
// row that ended is open again: not newer than how it ended.
func unproven(row *model.Pull, told *forge_types.PullRequest) bool {
	return row.Rev != 0 && row.State != model.PullOpen && told.State == model.PullOpen && told.UpdatedAt <= row.ForgeUpdatedAt
}

// overtaken tells whether the row was written since the forge was asked at asked
// for what it told, with another head or base though updated in the same second:
// what it told may be of before that, which only the forge can tell, asked again.
func overtaken(row *model.Pull, told *forge_types.PullRequest, asked time.Time) bool {
	another := func(kept, told string) bool { return told != "" && kept != told }
	return row.Rev != 0 && told.UpdatedAt != 0 && told.UpdatedAt == row.ForgeUpdatedAt && row.SyncedAt >= asked.Unix() &&
		(another(row.HeadSHA, told.HeadSHA) || another(row.BaseRef, told.TargetBranch))
}

// proves tells whether what the forge told is of after the webhook that asked
// for it. An open one after one that closed it is, only if updated since: the
// forge may tell of it as it was.
func proves(ask *model.PullAsk, told *forge_types.PullRequest) bool {
	switch {
	case told.State != model.PullOpen:
		return true
	case ask.UpdatedAt == 0 || told.UpdatedAt == 0:
		return !ask.Closed
	case ask.Closed:
		return told.UpdatedAt > ask.UpdatedAt
	}
	return told.UpdatedAt >= ask.UpdatedAt
}

// merge is the change of a row to what a forge told of it at now. What is
// older than the row, by the forge's clock, changes nothing. A new head is a
// push of the author, no earlier than it was; whether it merges is not known
// then, nor with another base.
func merge(told *forge_types.PullRequest, now time.Time) func(*model.Pull) bool {
	return func(row *model.Pull) bool {
		if row.Rev != 0 && told.UpdatedAt != 0 && told.UpdatedAt < row.ForgeUpdatedAt {
			return false
		}
		changed := row.Rev == 0
		head, base := row.HeadSHA, row.BaseRef
		text := func(at *string, told string, partial bool) {
			if partial && told == "" || *at == told {
				return
			}
			*at, changed = told, true
		}
		number := func(at *int64, told int64, partial bool) {
			if partial && told == 0 || *at == told {
				return
			}
			*at, changed = told, true
		}
		if row.State != told.State {
			if row.Rev != 0 && told.State != model.PullOpen {
				// its last review may have come right before
				row.ReviewAskedAt = now.Unix()
			}
			if told.State == model.PullOpen {
				row.OpenSince = now.Unix()
				if row.Rev != 0 {
					row.ReopenedAt = now.Unix()
				}
				row.History, row.HistoryOf, row.HistoryVersion = nil, 0, 0
			}
			row.State, changed = told.State, true
		}
		text(&row.Title, told.Title, told.Partial)
		text(&row.Author, told.Author, told.Partial)
		text(&row.AuthorAvatar, told.AuthorAvatar, told.Partial)
		if told.AuthorBot != row.AuthorBot && (told.AuthorBot || !told.Partial) {
			row.AuthorBot, changed = told.AuthorBot, true
		}
		text(&row.URL, told.URL, told.Partial)
		text(&row.HeadSHA, told.HeadSHA, told.Partial)
		text(&row.HeadRef, told.SourceBranch, told.Partial)
		text(&row.BaseRef, told.TargetBranch, told.Partial)
		if told.FromFork != row.FromFork && (told.FromFork || !told.Partial) {
			row.FromFork, changed = told.FromFork, true
		}
		number(&row.CreatedAt, told.CreatedAt, told.Partial)
		if told.UpdatedAt > row.ForgeUpdatedAt && told.State != model.PullOpen {
			// it failed to tell of it as it was: what it is now is to be asked for
			row.ReviewFailedAt, row.ReviewRetryAt, row.ReviewTries = 0, 0, 0
		}
		number(&row.ForgeUpdatedAt, told.UpdatedAt, told.Partial)
		number(&row.ClosedAt, cmp.Or(told.ClosedAt, told.MergedAt), false)
		number(&row.MergedAt, told.MergedAt, false)
		number(&row.UnlistedAt, 0, false)
		// a list with neither head nor author tells no draft either
		if row.Draft != told.Draft && (!told.Partial || told.HeadSHA != "" || told.Author != "") {
			row.Draft, changed = told.Draft, true
			if row.Rev != 0 && !row.Draft {
				row.ReadySince = cmp.Or(told.UpdatedAt, now.Unix()) // until its review is read
			}
		}
		switch {
		case row.Rev == 0:
			row.LastPushAt, row.LastAuthorAt = row.CreatedAt, row.CreatedAt
		case head != "" && head != row.HeadSHA:
			at := cmp.Or(told.UpdatedAt, now.Unix())
			row.LastPushAt, row.LastAuthorAt = max(row.LastPushAt, at), max(row.LastAuthorAt, at)
			row.HeadPushedAt = at
		}
		if row.Rev != 0 && (head != row.HeadSHA || base != row.BaseRef) {
			unmergeable(row, now)
			row.MergeHeld = "" // the push may be to change it
		}
		if changed {
			row.SyncedAt = now.Unix()
		}
		return changed
	}
}

// unmergeable makes it unknown whether the row merges, as after a push to its
// head or its base at now: what is told of it from before then says nothing.
func unmergeable(row *model.Pull, now time.Time) {
	row.Mergeable, row.MergeState = model.PullMergeableUnknown, model.PullMergeStateUnknown
	row.MergeResetAt = now.Unix()
}

// unlisted is the change of an open row the last list left out: listed or
// told of at then at last, by itself just now if told.
func unlisted(then int64, told bool) func(*model.Pull) bool {
	return func(row *model.Pull) bool {
		if row.State != model.PullOpen || row.UnlistedAt == then || row.UnlistedAt != 0 && !told {
			return false
		}
		row.UnlistedAt = then
		return true
	}
}

// SyncedOf is when the forge last told of a pull request as it is kept, those
// of its repo read as sync tells: nil when they were not.
func SyncedOf(row *model.Pull, sync *model.PullSync) int64 {
	switch {
	case row.UnlistedAt != 0:
		return max(row.SyncedAt, row.UnlistedAt)
	case row.State == model.PullOpen && sync != nil:
		// each list of the open ones tells of it
		return max(row.SyncedAt, sync.ListSyncedAt)
	}
	return row.SyncedAt
}

// numberOf is the number of a pull request the forge told of.
func numberOf(pr *model.PullRequest) (int64, error) {
	number, err := strconv.ParseInt(string(pr.Index), 10, 64)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("the forge tells a pull request of no number: %q", pr.Index)
	}
	return number, nil
}

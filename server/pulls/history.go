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

// The pull requests that ended before the server saw them, or while it did not
// look: of the forges that list them (forge.PullRequestClosedLister) they are read
// HistoryFor back once, and once a day from where the last pass began. The pages
// of the list are first, then the reviews, a call at a time, by jobs of their own.
//
// Nobody waits for them. They take what is spare of the forge's limits and leave
// the open ones more than these leave themselves; the repos of one owner take
// turns, with a pause between two calls, and give way to the reviews of the open
// ones; no event tells of them.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strconv"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// HistoryFor is how far back the pull requests that ended are read of a forge
	// that lists them, and who took part in them is told.
	HistoryFor = 90 * 24 * time.Hour

	// HistoryJobKind is the kind of the jobs that read the pull requests of a repo
	// that ended.
	HistoryJobKind = "pulls.history"

	// They are listed anew after closedEvery, from closedOverlap before the last
	// pass began: the clocks of the server and the forge may differ.
	closedEvery   = 24 * time.Hour
	closedOverlap = time.Hour

	// Of its limits they leave the forge's calls historyLeaves, twice what the
	// reads that make sure of the open ones do.
	historyLeaves = 60 // percent

	// A server makes one such read at once, and of all repos of an owner one is
	// made at a time, historyPause after the last. While a read of the reviews of
	// the owner's open ones is made or queued it waits for historyWait, looking
	// every historyLook, and gives way until the next sweep; for historyYields at
	// most, as with enough of these there may always be one.
	historyReadsAtOnce = 1
	historyPause       = 3 * time.Second
	historyWait        = 4 * time.Second
	historyLook        = 200 * time.Millisecond
	historyYields      = time.Minute

	// One read is a call for a page, or for historyAtOnce reviews; for one more
	// when a single pull request may be why that fails: historyTurn is enough for
	// both.
	historyAtOnce  = 10
	historyTimeout = time.Minute
	historyTurn    = 2*historyTimeout + callTimeout + time.Minute

	// A forge that fails to tell of those that ended is asked again after
	// pastRetry: they do not change. One it fails to tell of is given up after
	// askKeep, once it was asked for historyTries times.
	pastRetry    = 30 * time.Minute
	historyTries = 5

	// They are told as not all known HistoryLate after they last were: a day's
	// pass was missed.
	HistoryLate = 2 * closedEvery
)

// HistoryReading: not all pull requests that ended are known, with who took part.
const HistoryReading Trouble = "history_reading"

// HistoryTroubleOf is HistoryReading while at now the pull requests of a repo that
// ended lately are not all known: they are read for the first time, or those that
// ended while the repo was not read for long are, or that fails. The repo's reads
// went as sync and history tell, nil for none made; it is of a forge that lists
// them.
func HistoryTroubleOf(sync *model.PullSync, history *model.PullHistorySync, now time.Time) Trouble {
	if history == nil || history.ReadAt == 0 || sync != nil && history.ReadAt < sync.ResumedAt ||
		now.Sub(time.Unix(history.ReadAt, 0)) >= HistoryLate {
		return HistoryReading
	}
	return ""
}

// sweepHistory queues reads of those that ended that are due.
func (s *Reader) sweepHistory() {
	err := func() error {
		except, limit, err := s.toQueue(HistoryJobKind)
		if err != nil || limit <= 0 {
			return err
		}
		due, err := s.store.PullHistoriesDue(s.now().Unix(), except, limit)
		for _, repoID := range due {
			if err == nil {
				_, err = s.queue.Enqueue(HistoryJobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, 0)
			}
		}
		return err
	}()
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot queue the reads of the pull requests that ended")
	}
}

func (s *Reader) runHistory(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	for waited := time.Duration(0); ; waited += historyLook {
		yields, err := s.syncHistory(ctx, p.RepoID)
		if err != nil || !yields || waited >= historyWait {
			return err
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(historyLook):
		}
	}
}

// reviewsQueued are the repos with a read of reviews that is made or waits for a
// worker.
func (s *Reader) reviewsQueued() ([]int64, error) {
	stored, err := s.store.JobsOfKind(ReviewJobKind)
	if err != nil {
		return nil, err
	}
	var repos []int64
	now := s.now().UnixMilli()
	for _, job := range stored {
		if id, err := strconv.ParseInt(job.Key, 10, 64); err == nil && (job.State != model.JobPending || job.RunAt <= now) {
			repos = append(repos, id)
		}
	}
	return repos, nil
}

// SyncHistory makes the next read of the pull requests of the repo that ended, if
// it is due and the turn of the repo's owner: of a page of their list, or of the
// reviews of some. A forge that fails is noted, not an error: they are due again
// later.
func (s *Reader) SyncHistory(ctx context.Context, repoID int64) error {
	_, err := s.syncHistory(ctx, repoID)
	return err
}

// syncHistory is SyncHistory. It tells whether it gave way to a read of reviews.
func (s *Reader) syncHistory(ctx context.Context, repoID int64) (yields bool, err error) {
	repo, err := s.store.GetRepo(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	open, err := s.store.PullSyncGet(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && open.SeededAt == 0 {
		return false, nil // the open ones first
	}
	if err != nil {
		return false, err
	}
	r := &past{Reader: s, writer: s.writer.quietly(), repo: repo, began: s.now(), open: open}
	if due, err := r.due(); err != nil || !due {
		return false, err // read since the job was queued
	}
	now := r.began.Unix()
	if r.limit, err = s.store.PullLimit(repo.UserID); err != nil || r.limit.HistoryUntil > now {
		return false, err
	}
	if now-r.limit.HistoryUntil < int64(historyYields/time.Second) {
		queued, err := s.reviewsQueued()
		if err != nil {
			return false, err
		}
		if yields, err := s.store.PullReviewsWait(repo.UserID, queued, now); err != nil || yields {
			return yields, err
		}
	}
	turn, err := s.store.PullHistoryTurn(repo.UserID, now, r.began.Add(historyTurn).Unix())
	if err != nil || !turn {
		return false, err
	}
	if r.limit, err = s.store.PullLimit(repo.UserID); err != nil {
		return false, err
	}
	r.down = r.limit.HistoryDownSince
	until := time.Time{}
	defer func() {
		// also of a server that stops: the turn is not left to run out
		until = latest(until, s.now().Add(historyPause))
		err = errors.Join(err, s.store.PullHistoryTurnOver(repo.UserID, until.Unix(), r.down))
	}()
	// again: another may have had the turn
	if due, err := r.due(); err != nil || !due {
		return false, err
	}
	if r.sync, err = s.store.PullReviewSync(repoID); err != nil { // read only: its reads are others
		return false, err
	}
	if until, err = r.read(ctx); err != nil {
		return false, err
	}
	return false, s.store.PullHistorySyncSave(repo, &r.at)
}

// past is one read of the pull requests of a repo that ended.
type past struct {
	reviewing
	// open is how the reads of the open ones stand, at how these do
	open *model.PullSync
	at   model.PullHistorySync
	// down is since when the forge does not answer these, 0 when it does
	down int64
	// connected tells that the forge may be asked; lists that it lists them,
	// unlisted that it does not: neither until it is known
	connected, lists, unlisted bool
	// listed and reviewed tell which call it answered
	listed, reviewed bool
}

// due reads how the reads stand, and tells whether one is due.
func (r *past) due() (bool, error) {
	at, err := r.store.PullHistorySync(r.repo.ID)
	if err != nil {
		return false, err
	}
	r.at = *at
	return r.at.DueAt <= r.began.Unix() || r.missed(), nil
}

// missed tells whether a pass over the list is to begin at once: some may have
// ended while the open ones were not read.
func (r *past) missed() bool { return r.at.BeganAt == 0 && r.at.ListedAt < r.open.ResumedAt }

// read makes the read and notes in at how it went and when to go on; until is
// when a repo of the owner may be read again, zero for after the usual pause. Its
// error is the store's, or that the server stops.
func (r *past) read(ctx context.Context) (until time.Time, err error) {
	failed, ofList, err := r.step(ctx)
	if err == nil {
		err = context.Cause(ctx) // stopped, the forge did not fail
	}
	if err != nil {
		return until, err
	}
	if failed != nil {
		of := r.trouble(ofList)
		lasts := *of.at != 0
		of.failed(failed)
		switch {
		case errors.Is(failed, forge_types.ErrRateLimited):
			// until when is of the limit
		case unanswered(failed):
			// what failed is not what the forge is asked for first next
			*of.retry = r.began.Add(askRetry).Unix()
			if ofList && lasts {
				*of.retry = r.began.Add(pastRetry).Unix()
			}
			r.down = cmp.Or(r.down, r.began.Unix())
			until = r.began.Add(failedFor(time.Unix(r.down, 0), r.began))
		default:
			*of.retry = r.began.Add(pastRetry).Unix()
		}
	}
	left, err := r.next()
	if err != nil {
		return until, err
	}
	// of what is not to be read any more nothing fails
	if failed == nil && (r.listed || r.connected && !r.toList()) {
		r.trouble(true).over()
	}
	if failed == nil && (r.reviewed || !left) {
		r.trouble(false).over()
	}
	return until, nil
}

// trouble is how the reads of the list or of the reviews of a repo fail.
type trouble struct {
	text              *string
	at, logged, retry *int64
	began             time.Time
	logger            zerolog.Logger
}

func (r *past) trouble(ofList bool) *trouble {
	of, kind := &trouble{text: &r.at.ReviewError, at: &r.at.ReviewErrorAt, logged: &r.at.ReviewLoggedAt, retry: &r.at.ReviewRetryAt}, "reviews"
	if ofList {
		of, kind = &trouble{text: &r.at.ListError, at: &r.at.ListErrorAt, logged: &r.at.ListLoggedAt, retry: &r.at.ListRetryAt}, "list"
	}
	of.began = r.began
	of.logger = log.With().Str("repo", r.repo.FullName).Str("of", kind).Logger()
	return of
}

// failed notes that a read did, and logs it when it is another failure, or was not
// logged for logEvery.
func (t *trouble) failed(err error) {
	text := errorText(err)
	*t.at = cmp.Or(*t.at, t.began.Unix())
	if text != *t.text || t.began.Sub(time.Unix(*t.logged, 0)) >= logEvery {
		*t.logged = t.began.Unix()
		t.logger.Warn().Err(err).Time("since", time.Unix(*t.at, 0)).Msg("pulls: the forge does not tell the pull requests of a repo that ended")
	}
	*t.text = text
}

// over notes that the reads do not fail any more.
func (t *trouble) over() {
	if *t.at != 0 {
		t.logger.Info().Msg("pulls: the forge tells the pull requests of a repo that ended again")
	}
	*t.text, *t.at, *t.logged = "", 0, 0
}

// step makes the one call that is next, if any may be made. It tells why the forge
// did not tell, whether of the list, and the error of the store. A panic of the
// forge's client is a failure of the forge.
//
// The list is first until every page was read once. Then the two take turns: a
// list that is to be read anew time and again, as one was opened again or the open
// ones were not read for long, does not hold the reviews back.
func (r *past) step(ctx context.Context) (failed error, ofList bool, err error) {
	defer r.recovered(&failed, &err)
	if failed, err := r.reach(ctx); failed != nil || err != nil {
		return failed, true, err
	}
	r.connected = true
	lister, ok := r.forge.(forge.PullRequestClosedLister)
	if !ok {
		// what the server saw open is all that is ever known
		r.unlisted = true
		return nil, false, nil
	}
	r.lists = true
	if err := r.pass(); err != nil {
		return nil, false, err
	}
	now := r.began.Unix()
	list := r.toList() && r.at.ListRetryAt <= now
	if list && !r.listWaits().IsZero() {
		r.past.WithLabelValues("list", "waiting").Inc()
		list = false
	}
	if r.at.ReviewRetryAt <= now && (!list || r.at.ReviewsNext) {
		numbers, err := r.unread()
		if err != nil {
			return nil, false, err
		}
		switch {
		case len(numbers) == 0:
		case !r.reviewsWait().IsZero():
			r.past.WithLabelValues("reviews", "waiting").Inc()
		default:
			r.at.ReviewsNext = false
			failed, err = r.review(ctx, numbers)
			return failed, false, err
		}
	}
	if !list {
		return nil, false, nil
	}
	ofList = true // also when it panics
	failed, err = r.list(ctx, lister)
	r.at.ReviewsNext = r.at.Passed
	return failed, ofList, err
}

// reach is connect; a panic is a failure of the forge.
func (r *past) reach(ctx context.Context) (failed, err error) {
	defer r.recovered(&failed, &err)
	return r.connect(ctx)
}

func (r *past) recovered(failed, err *error) {
	if p := recover(); p != nil {
		log.Error().Int64("repo", r.repo.ID).Interface("panic", p).Str("stack", string(debug.Stack())).
			Msg("pulls: a read of the pull requests of a repo that ended panicked")
		*failed, *err = fmt.Errorf("the read of the pull requests that ended panicked: %v", p), nil
	}
}

// next notes when to go on, and whether all is known: as far as it is, whatever
// the forge's limits are. It tells whether reviews are left to be read.
func (r *past) next() (left bool, err error) {
	if r.unlisted {
		// what the server saw open is all that is ever known
		now := r.began.Unix()
		r.at = model.PullHistorySync{ListedAt: now, ReadAt: now, DueAt: r.began.Add(closedEvery).Unix()}
		return false, nil
	}
	now := r.now()
	var due time.Time
	by := func(at time.Time, retry int64) {
		if at = latest(latest(at, now), time.Unix(retry, 0)); due.IsZero() || at.Before(due) {
			due = at
		}
	}
	switch {
	case !r.lists: // it was not asked
		by(now, r.at.ListRetryAt)
	case r.toList():
		by(r.listWaits(), r.at.ListRetryAt)
	case r.at.BeganAt != 0:
		by(now.Add(askRetry), 0) // until the open ones were listed
	default:
		by(time.Unix(r.at.ListedAt, 0).Add(closedEvery), r.at.ListRetryAt)
	}
	left = !r.lists // not known
	if r.from != nil && r.lists {
		of := r.unreadOf()
		at, some, err := r.store.PullHistoryNext(of)
		if err != nil {
			return true, err
		}
		if some {
			by(latest(time.Unix(at, 0), r.reviewsWait()), r.at.ReviewRetryAt)
		}
		of.AskedBy = now.Unix()
		if _, left, err = r.store.PullHistoryNext(of); err != nil {
			return true, err
		}
		if left && !some {
			by(now.Add(askRetry), 0) // until the reads of the open ones told of them
		}
	}
	if !left { // whatever a pass under way is still to tell
		r.at.ReadAt = r.at.ListedAt
	}
	r.at.DueAt = due.Unix()
	return left, nil
}

// pass ends the pass over the list whose last page was read once the open ones
// were listed after it, and begins one that is due. One of those that ended that
// was opened again meanwhile left its page, and the first of the next moved to it
// unread: then the pass is made again.
func (r *past) pass() error {
	if r.at.EndedAt != 0 && r.open.ListSyncedAt > r.at.EndedAt {
		again, err := r.store.PullsReopened(r.repo.ID, r.at.BeganAt)
		if err != nil {
			return err
		}
		if again {
			r.at.BeganAt = r.began.Unix()
		} else {
			r.at.ListedAt, r.at.BeganAt = r.at.BeganAt, 0
		}
		r.at.Page, r.at.EndedAt = 0, 0
	}
	if r.at.BeganAt == 0 && (r.missed() || !time.Unix(r.at.ListedAt, 0).Add(closedEvery).After(r.began)) {
		r.at.BeganAt = r.began.Unix()
	}
	return nil
}

// toList tells whether a page of the list is to be read.
func (r *past) toList() bool { return r.at.BeganAt != 0 && r.at.EndedAt == 0 }

// listWaits and reviewsWait are until when the calls for the list and for the
// reviews wait for the forge's limits, zero when they do not.
func (r *past) listWaits() time.Time {
	if until := time.Unix(r.limit.Until, 0); until.After(r.now()) {
		return until
	}
	return waitsFor(r.limit.ListBudget(), historyLeaves, r.now())
}

func (r *past) reviewsWait() time.Time {
	return latest(r.refusedUntil(), waitsFor(r.limit.ReviewBudget(), historyLeaves, r.now()))
}

// list reads the next page of the list.
func (r *past) list(ctx context.Context, lister forge.PullRequestClosedLister) (failed, err error) {
	// what is of before then is known, or of no interest
	window := time.Unix(r.at.BeganAt, 0).Add(-HistoryFor).Unix()
	since := max(window, r.at.ListedAt-int64(closedOverlap/time.Second))
	pulls, more, failed, err := r.page(ctx, lister, r.at.Page+1)
	if err != nil {
		return nil, err
	}
	if failed != nil {
		if errors.Is(failed, forge_types.ErrRateLimited) {
			r.past.WithLabelValues("list", "limited").Inc()
			// of all calls with the token
			r.limit.Until = r.began.Add(limitedFor(failed, r.began)).Unix()
			return failed, r.store.PullLimitSave(r.repo.UserID, r.limit.Until)
		}
		r.past.WithLabelValues("list", "failed").Inc()
		return failed, nil
	}
	r.past.WithLabelValues("list", "ok").Inc()
	r.down, r.listed = 0, true
	if err := r.keepListed(pulls, window); err != nil {
		return nil, err
	}
	r.at.Page++
	if !more || len(pulls) == 0 || pulls[len(pulls)-1].UpdatedAt < since {
		r.at.EndedAt, r.at.Passed = r.now().Unix(), true
	}
	return nil, nil
}

// page asks for a page of the list, and keeps what the forge tells of its limit.
func (r *past) page(ctx context.Context, lister forge.PullRequestClosedLister, page int) (pulls []*forge_types.PullRequest, more bool, failed, err error) {
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	pulls, more, budget, failed := lister.PullRequestClosedPage(call, r.user, r.repo, &model.ListOptions{Page: page, PerPage: pullsPerPage})
	if !budget.Reset.IsZero() {
		b := budgetOf(budget)
		r.limit.ListLimit, r.limit.ListLeft, r.limit.ListReset = b.Limit, b.Left, b.Reset
		if err := r.store.PullListBudget(r.repo.UserID, b); err != nil {
			return nil, false, failed, err
		}
	}
	if failed != nil {
		return nil, false, failed, nil
	}
	for _, told := range pulls {
		if _, failed = numberOf(&told.PullRequest); failed == nil {
			failed = ofRepo(r.repo, told)
		}
		if failed == nil && (told.State != model.PullClosed && told.State != model.PullMerged || told.UpdatedAt == 0 || endedAt(told) == 0) {
			failed = fmt.Errorf("the forge lists %q as ended, state %q, and not when it ended or was updated", told.Index, told.State)
		}
		if failed != nil {
			return nil, false, failed, nil
		}
	}
	return pulls, more, nil, nil
}

func endedAt(told *forge_types.PullRequest) int64 { return cmp.Or(told.ClosedAt, told.MergedAt) }

// keepListed writes the pull requests listed that ended since, and those kept
// already.
func (r *past) keepListed(pulls []*forge_types.PullRequest, since int64) error {
	numbers := make([]int64, len(pulls))
	for i, told := range pulls {
		numbers[i], _ = numberOf(&told.PullRequest) // looked at as it was told
	}
	rows, err := r.store.PullsKept(r.repo.ID, numbers...)
	if err != nil {
		return err
	}
	kept := make(map[int64]*model.Pull, len(rows))
	for _, row := range rows {
		kept[row.Number] = row
	}
	ended := false
	for i, told := range pulls {
		row := kept[numbers[i]]
		if row == nil && endedAt(told) < since {
			continue
		}
		change := merge(told, r.now())
		if _, err := r.writer.Apply(r.repo, numbers[i], row, func(row *model.Pull) bool {
			open := row.State == model.PullOpen
			changed := change(row)
			ended = ended || open && row.State != model.PullOpen
			return changed
		}); err != nil {
			return err
		}
	}
	if ended {
		// as of one a webhook tells of: its last review may be told
		r.askReviews(r.repo, 0)
	}
	return nil
}

// unreadOf are those whose reviews are to be read: that ended in the last
// HistoryFor, but for those given up, and those the reads of the open ones were
// asked for, which tell of them.
func (r *past) unreadOf() *model.PullHistoryQuery {
	return &model.PullHistoryQuery{
		RepoID: r.repo.ID, Since: r.began.Add(-HistoryFor).Unix(),
		FailedBy: r.began.Add(-askKeep).Unix(), Tries: historyTries, AskedBy: r.began.Add(-askKeep).Unix(),
	}
}

// unread are the numbers of the next to be asked for: none that the forge failed
// to tell of with others.
func (r *past) unread() ([]int64, error) {
	if r.from == nil {
		return nil, nil
	}
	rows, err := r.store.PullsHistoryUnread(r.unreadOf(), r.began.Unix(), cmp.Or(r.at.Batch, historyAtOnce))
	if err != nil {
		return nil, err
	}
	var numbers []int64
	for _, row := range rows {
		if row.ReviewFailedAt == 0 || len(numbers) == 0 {
			numbers = append(numbers, row.Number)
		}
		if row.ReviewFailedAt != 0 {
			break
		}
	}
	return numbers, nil
}

// review reads the reviews of those with the numbers. When that fails, but for a
// limit, fewer are asked for next, down to one: then another is asked for, or if
// there is none what the open ones are, to know whether the forge fails to tell of
// that one or of any.
func (r *past) review(ctx context.Context, numbers []int64) (failed, err error) {
	failed, err = r.ask(ctx, numbers)
	switch {
	case err != nil || ctx.Err() != nil:
		return failed, err
	case failed == nil:
		r.past.WithLabelValues("reviews", "ok").Inc()
		r.down, r.reviewed = 0, true
		if r.at.Batch *= 2; r.at.Batch >= historyAtOnce {
			r.at.Batch = 0
		}
		return nil, nil
	case errors.Is(failed, forge_types.ErrRateLimited):
		r.past.WithLabelValues("reviews", "limited").Inc()
		_, err := r.limited(failed)
		return failed, err
	}
	r.past.WithLabelValues("reviews", "failed").Inc()
	if len(numbers) > 1 {
		r.at.Batch = len(numbers) / 2 //nolint:mnd
		if r.down != 0 && unanswered(failed) {
			return failed, nil // of no call it is known to answer
		}
		log.Debug().Err(failed).Str("repo", r.repo.FullName).Ints64("pulls", numbers).Msg("pulls: the forge does not tell of pull requests that ended, fewer are asked for")
		return nil, nil
	}
	other, err := r.store.PullHistoryProbe(r.unreadOf(), numbers[0])
	if err != nil {
		return failed, err
	}
	var ofAny error
	if other != 0 {
		ofAny, err = r.ask(ctx, []int64{other})
	} else {
		ofAny, err = r.answers(ctx)
	}
	if ofAny != nil || err != nil || ctx.Err() != nil {
		if err == nil && errors.Is(ofAny, forge_types.ErrRateLimited) {
			_, err = r.limited(ofAny)
		}
		return ofAny, err
	}
	r.down, r.at.Batch, r.reviewed = 0, 0, true
	return nil, r.untold(numbers[0], failed, (*model.Pull).HistoryUnread)
}

// answers asks the forge whether the open ones merge, only to know whether it
// answers such a call at all.
func (r *past) answers(ctx context.Context) (failed, err error) {
	defer r.recovered(&failed, &err)
	call, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	_, budget, failed := r.from.PullMerges(call, r.user, r.repo)
	return failed, r.told(budget)
}

// ask asks the forge for the reviews of those with the numbers and writes what it
// tells. It tells why the forge did not tell, but for single ones, and the error
// of the store.
func (r *past) ask(ctx context.Context, numbers []int64) (failed, err error) {
	defer r.recovered(&failed, &err)
	threads, err := r.store.PullThreads(r.repo.ID, numbers...)
	if err != nil {
		return nil, err
	}
	answer, told, failed, err := r.answer(ctx, historyTimeout, numbers)
	if err != nil || answer == nil {
		return failed, err
	}
	r.sync.Automation = append(slices.Clone(r.sync.Automation), reporters(answer.Told, r.sync.Automation)...)
	untold := make(map[int64]error, len(answer.Failed)+len(answer.Missing))
	maps.Copy(untold, answer.Failed)
	for _, number := range answer.Missing {
		untold[number] = forge_types.ErrPullRequestNotFound
	}
	for number, t := range told {
		kept, err := r.keep(number, t, threads)
		if err != nil {
			return failed, err
		}
		if !kept {
			untold[number] = errBehind
		}
	}
	if failed == nil {
		for _, number := range numbers {
			if told[number] == nil && untold[number] == nil {
				untold[number] = errSilent
			}
		}
	}
	for number, why := range untold {
		if err := r.untold(number, why, (*model.Pull).HistoryUnread); err != nil {
			return failed, err
		}
	}
	return failed, nil
}

// errBehind is a forge that tells of a pull request as it was before.
var errBehind = errors.New("the forge tells of it as it was before")

// errSilent is a forge that leaves out one it was asked for.
var errSilent = errors.New("the forge does not tell of it")

// historyOf is what is kept of the events the forge told of a pull request that
// ended: no words, and nothing of bots but that they pushed, closed it or the
// like. Who is not told is kept without a name.
func historyOf(told []forge_types.PullEvent) []model.PullHistoryEvent {
	var events []model.PullHistoryEvent
	for i := range told {
		e := &told[i]
		is := model.PullHistoryEvent{Kind: model.PullHistoryKind(e.Kind), At: e.At}
		who, needed := e.Actor, false
		switch e.Kind {
		case forge_types.PullEventForcePush, forge_types.PullEventReady, forge_types.PullEventDraft,
			forge_types.PullEventClosed, forge_types.PullEventReopened:
		case forge_types.PullEventRequested, forge_types.PullEventUnrequested:
			who, is.Team, needed = e.Subject.PullUser, e.Subject.Team, true
		case forge_types.PullEventReview:
			if !submitted(e.State) {
				continue
			}
			needed, is.State = true, e.State
			if e.State == model.PullReviewDismissed {
				is.State = cmp.Or(e.Dismissed, e.State)
			}
		case forge_types.PullEventDismissed:
			who, needed, is.State = e.Subject.PullUser, true, e.State
		default:
			continue
		}
		if !is.Team && (who.Bot || model.IsBot(who.Login)) {
			if needed {
				continue
			}
			who.Login = ""
		}
		is.Who = who.Login
		events = append(events, is)
	}
	return events[max(0, len(events)-model.PullHistoryMax):]
}

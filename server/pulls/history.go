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
// look: the forges that list them (forge.PullRequestClosedLister) are read
// HistoryFor back once, page by page after the open ones, and once a day from
// where the last read began. Then their reviews are, by jobs of their own.
//
// Nobody waits for them: they take of the forge's limit only what is spare, no
// read of an open one waits behind them, and they are not told as events.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strconv"
	"time"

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

	// HistoryJobKind is the kind of the jobs that read the reviews of the pull
	// requests of a repo that ended.
	HistoryJobKind = "pulls.history"

	// One read of the open ones reads closedPagesAtOnce pages of those that ended
	// after them; the next, askRetry later, goes on. They are read anew after
	// closedEvery, from closedOverlap before the last such read began: the
	// clocks of the server and the forge may differ.
	closedPagesAtOnce = 3
	closedEvery       = 24 * time.Hour
	closedOverlap     = time.Hour

	// A server runs one read of historyAtOnce reviews at once: one call of the
	// forge, so that the repos take turns.
	historyReadsAtOnce = 1
	historyAtOnce      = 10
	historyTimeout     = time.Minute

	// A forge that fails to tell of those that ended is asked again after
	// pastRetry: they do not change.
	pastRetry = 30 * time.Minute
)

// closedRead is how far the read of the pull requests that ended came.
type closedRead struct {
	// began is when it did, page the last read; 0 once all are
	began int64
	page  int
	// retry is when to go on after the forge failed to tell them, 0 when it did
	// not
	retry int64
	// all tells the last of them was read
	all bool
}

// goesOn tells whether the next read of the open ones is to read more of them.
func (c *closedRead) goesOn() bool { return c != nil && !c.all && c.retry == 0 }

// save notes it in the sync of a read that began then, and has the reviews read.
func (c *closedRead) save(sync *model.PullSync, began time.Time) {
	sync.ClosedBeganAt, sync.ClosedPage, sync.ClosedRetryAt = c.began, c.page, c.retry
	if c.all {
		sync.ClosedSyncedAt, sync.ClosedBeganAt, sync.ClosedPage = c.began, 0, 0
	}
	sync.HistoryAsks++
	sync.HistoryDueAt = began.Unix()
}

// readClosed reads the next pages of the pull requests that ended, if they are
// due and the forge lists them; nil if not. It tells why the forge did not tell
// only when it limits the token: the open ones were read, whatever else fails.
// Its error is the store's.
func (r *reading) readClosed(ctx context.Context, was *model.PullSync, began time.Time) (c *closedRead, failed, err error) {
	lister, ok := r.src.forge.(forge.PullRequestClosedLister)
	now := began.Unix()
	if !ok || was.ClosedRetryAt > now || was.ClosedBeganAt == 0 && was.ClosedSyncedAt > began.Add(-closedEvery).Unix() {
		return nil, nil, nil
	}
	c = &closedRead{began: cmp.Or(was.ClosedBeganAt, now), page: was.ClosedPage}
	window := time.Unix(c.began, 0).Add(-HistoryFor).Unix()
	since := max(window, was.ClosedSyncedAt-int64(closedOverlap/time.Second))
	// the last page read is again: others may have moved to the next since
	for page := max(c.page, 1); ; page++ {
		pulls, more, callErr := r.src.closed(ctx, lister, page)
		if callErr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return c, callErr, nil // the server stops, the forge did not fail
			}
			if errors.Is(callErr, forge_types.ErrRateLimited) {
				r.past.WithLabelValues("list", "limited").Inc()
				return c, callErr, nil
			}
			r.past.WithLabelValues("list", "failed").Inc()
			c.retry = began.Add(pastRetry).Unix()
			log.Warn().Err(callErr).Str("repo", r.src.repo.FullName).Msg("pulls: the forge does not tell the pull requests of a repo that ended")
			return c, nil, nil
		}
		if err := r.keepClosed(pulls, window); err != nil {
			return c, nil, err
		}
		c.page = page
		if !more || len(pulls) == 0 || slices.ContainsFunc(pulls, func(told *forge_types.PullRequest) bool {
			return told.UpdatedAt != 0 && told.UpdatedAt < since
		}) {
			c.all = true
			break
		}
		if page >= max(was.ClosedPage, 1)+closedPagesAtOnce-1 {
			break
		}
	}
	r.past.WithLabelValues("list", "ok").Inc()
	return c, nil, nil
}

// closed asks for a page of the pull requests that ended.
func (src *source) closed(ctx context.Context, lister forge.PullRequestClosedLister, page int) ([]*forge_types.PullRequest, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	src.calls++
	pulls, more, err := lister.PullRequestClosedPage(ctx, src.user, src.repo, &model.ListOptions{Page: page, PerPage: pullsPerPage})
	if err != nil {
		return nil, false, err
	}
	for _, told := range pulls {
		if _, err := numberOf(&told.PullRequest); err != nil {
			return nil, false, err
		}
		if err := src.ofRepo(told); err != nil {
			return nil, false, err
		}
		if told.State != model.PullClosed && told.State != model.PullMerged {
			return nil, false, fmt.Errorf("the forge lists %q as ended, state %q", told.Index, told.State)
		}
	}
	return pulls, more, nil
}

// keepClosed writes the pull requests told that ended since, and those kept
// already.
func (r *reading) keepClosed(pulls []*forge_types.PullRequest, since int64) error {
	numbers := make([]int64, len(pulls))
	for i, told := range pulls {
		numbers[i], _ = numberOf(&told.PullRequest) // looked at as it was told
	}
	rows, err := r.store.PullsKept(r.src.repo.ID, numbers...)
	if err != nil {
		return err
	}
	kept := make(map[int64]*model.Pull, len(rows))
	for _, row := range rows {
		kept[row.Number] = row
	}
	quiet := r.writer.quietly()
	for i, told := range pulls {
		row := kept[numbers[i]]
		if row == nil && cmp.Or(told.ClosedAt, told.MergedAt) < since {
			continue
		}
		if _, err := quiet.Apply(r.src.repo, numbers[i], row, merge(told, r.now)); err != nil {
			return err
		}
	}
	return nil
}

// historyOf is what is kept of the events the forge told of a pull request that
// ended: no words, and nothing of bots but that they pushed or made it ready.
func historyOf(told []forge_types.PullEvent) []model.PullHistoryEvent {
	var events []model.PullHistoryEvent
	for i := range told {
		e := &told[i]
		is := model.PullHistoryEvent{Kind: model.PullHistoryKind(e.Kind), At: e.At}
		who := e.Actor
		switch e.Kind {
		case forge_types.PullEventForcePush, forge_types.PullEventReady, forge_types.PullEventDraft:
			if !userOf(who).person() {
				who.Login = ""
			}
		case forge_types.PullEventRequested, forge_types.PullEventUnrequested:
			who, is.Team = e.Subject.PullUser, e.Subject.Team
			if !is.Team && !userOf(who).person() {
				continue
			}
		case forge_types.PullEventReview:
			if !userOf(who).person() || !submitted(e.State) {
				continue
			}
			is.State = e.State
			if e.State == model.PullReviewDismissed {
				is.State = cmp.Or(e.Dismissed, e.State)
			}
		default:
			continue
		}
		is.Who = who.Login
		events = append(events, is)
	}
	return events[max(0, len(events)-model.PullHistoryMax):]
}

// sweepHistory queues reads of the reviews of those that ended that are due.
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
	defer s.sweepHistory()
	return s.SyncHistory(ctx, p.RepoID)
}

// SyncHistory reads the reviews of the pull requests of the repo that ended in
// the last HistoryFor and whose reviews are not known as they are now, the last
// ended first, historyAtOnce at most. A forge that fails is noted, not an error:
// they are due again later.
func (s *Reader) SyncHistory(ctx context.Context, repoID int64) error {
	repo, err := s.store.GetRepo(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
		return nil
	}
	if err != nil {
		return err
	}
	sync, err := s.store.PullSyncGet(repoID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	r := &reviewing{Reader: s, writer: s.writer.quietly(), repo: repo, began: s.now()}
	if sync.HistoryDueAt == 0 || sync.HistoryDueAt > r.began.Unix() {
		return nil // read since the job was queued
	}
	if r.sync, err = s.store.PullReviewSync(repoID); err != nil { // read only: its reads are others
		return err
	}
	if r.limit, err = s.store.PullLimit(repo.UserID); err != nil {
		return err
	}
	due, err := r.readHistory(ctx)
	if err != nil {
		return err
	}
	sync.HistoryDueAt = 0
	if !due.IsZero() {
		sync.HistoryDueAt = due.Unix()
	} else if sync.ClosedSyncedAt != 0 {
		sync.HistoryReadAt = r.began.Unix()
	}
	return s.store.PullHistorySave(repo, sync)
}

// readHistory reads the next reviews, and tells when to go on, zero when none is
// left. Its error is the store's, or that the server stops.
func (r *reviewing) readHistory(ctx context.Context) (time.Time, error) {
	if until := r.refusedUntil(); !until.IsZero() {
		return until, nil
	}
	if until := r.waits(false); !until.IsZero() {
		return until, nil
	}
	failed, err := r.askHistory(ctx)
	if err == nil {
		err = context.Cause(ctx) // stopped, the forge did not fail
	}
	switch {
	case err != nil:
		return time.Time{}, err
	case errors.Is(failed, forge_types.ErrRateLimited):
		r.past.WithLabelValues("reviews", "limited").Inc()
		return r.limited(failed)
	case failed != nil:
		r.past.WithLabelValues("reviews", "failed").Inc()
		log.Warn().Err(failed).Str("repo", r.repo.FullName).Msg("pulls: the forge does not tell the reviews of the pull requests of a repo that ended")
		return r.began.Add(pastRetry), nil
	case r.from == nil:
		return time.Time{}, nil
	}
	r.past.WithLabelValues("reviews", "ok").Inc()
	at, left, err := r.store.PullHistoryNext(r.repo.ID, r.historySince(), r.givenUp())
	if err != nil || !left {
		return time.Time{}, err
	}
	return latest(latest(time.Unix(at, 0), r.now()), r.waits(false)), nil
}

// historySince is since when those ended whose reviews are read.
func (r *reviewing) historySince() int64 { return r.began.Add(-HistoryFor).Unix() }

// givenUp is since when the forge fails to tell of those that are no longer asked
// for: their history stays empty.
func (r *reviewing) givenUp() int64 { return r.began.Add(-askKeep).Unix() }

// askHistory asks the forge for the next reviews and writes them. It tells why
// the forge did not tell, but for single ones, and the error of the store. A panic
// of the forge's client is a failure of the forge.
func (r *reviewing) askHistory(ctx context.Context) (failed, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Error().Int64("repo", r.repo.ID).Interface("panic", p).Str("stack", string(debug.Stack())).
				Msg("pulls: a read of the pull requests of a repo that ended panicked")
			failed, err = fmt.Errorf("the read of the reviews panicked: %v", p), nil
		}
	}()
	if failed, err := r.connect(ctx); failed != nil || err != nil || r.from == nil {
		return failed, err
	}
	numbers, err := r.store.PullsHistoryUnread(r.repo.ID, r.historySince(), r.givenUp(), r.began.Unix(), historyAtOnce)
	if err != nil || len(numbers) == 0 {
		return nil, err
	}
	threads, err := r.store.PullThreads(r.repo.ID, numbers...)
	if err != nil {
		return nil, err
	}
	answer, told, failed, err := r.answer(ctx, historyTimeout, numbers)
	if err != nil || answer == nil {
		return failed, err
	}
	r.sync.Automation = append(slices.Clone(r.sync.Automation), reporters(answer.Told, r.sync.Automation)...)
	untold := answer.Failed
	if untold == nil {
		untold = make(map[int64]error)
	}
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
	for number, why := range untold {
		if err := r.untold(number, why); err != nil {
			return failed, err
		}
	}
	return failed, nil
}

// errBehind is a forge that tells of a pull request as it was before.
var errBehind = errors.New("the forge tells of it as it was before")

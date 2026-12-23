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

// The reads of the reviews of the pull requests, and of whether they merge, of
// the forges that tell (forge.PullSnapshotter): jobs of their own, so that the
// open ones are listed however long the reviews take or their forge fails to
// tell them.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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
	// ReviewJobKind is the kind of the jobs that read the reviews of the pull
	// requests of a repo.
	ReviewJobKind = "pulls.review"

	// A server runs one such read at once: the calls of one owner follow each
	// other, and most workers are left to other jobs. It reads reviewsAtOnce
	// pull requests, the others in the next, for the repos to take turns.
	reviewReadsAtOnce = 1
	reviewsAtOnce     = 30
	reviewTimeout     = 2 * time.Minute
	// The webhooks of one review come together: one read is of all that came
	// within reviewSettle.
	reviewSettle = 2 * time.Second

	// A review is read again after reviewEvery though nothing tells it changed.
	// Where no webhook tells of a thread being resolved, one with threads is
	// after threadsEvery.
	reviewEvery  = 24 * time.Hour
	threadsEvery = 30 * time.Minute
	// Whether the open ones merge is asked every mergesEvery: nothing tells of a
	// change to the rules of the base, or of another check.
	mergesEvery = 5 * time.Minute

	// Of its limit, reads that only make sure leave the forge's calls to those
	// that something changed for, and all leave some to the owner of the token.
	sureLeaves = 30 // percent
	allLeave   = 2

	// A webhook is looked at every hookEvery whether it still tells of all
	// events (forge.HookUpdater), also one that could not be changed; after
	// hookRetry when the forge failed to tell.
	hookEvery = 24 * time.Hour
	hookRetry = 5 * time.Minute

	// A pull request the forge fails to tell is asked for again after askRetry,
	// less and less often: every reviewRetryMax at the least. One that ended is
	// asked for until askKeep after its review changed.
	reviewRetryMax = 30 * time.Minute
)

// mergeRetries are how long after a push whether it merges is asked, as long as
// the forge computes it; then every mergesEvery.
var mergeRetries = []time.Duration{mergeSettle, time.Minute}

// UpdateHooks has the webhooks of the repos to link, as forge.Activate took it,
// tell of all the server takes. Before Run.
func (s *Reader) UpdateHooks(link string) { s.hookLink = link }

// tellsReviews tells whether the forge of the repo tells of reviews.
func (s *Reader) tellsReviews(repo *model.Repo) bool {
	tells, _ := tellReviews(s.forgeOf, repo) // the reads of the repo tell the error
	return tells
}

func tellReviews(forgeOf func(*model.Repo) (forge.Forge, error), repo *model.Repo) (bool, error) {
	f, err := forgeOf(repo)
	if err != nil {
		return false, err
	}
	_, ok := f.(forge.PullSnapshotter)
	return ok, nil
}

// askReviews has the reviews of the repo read after the delay.
func (s *Reader) askReviews(repo *model.Repo, delay time.Duration) {
	if !s.tellsReviews(repo) {
		return
	}
	err := s.store.PullReviewAsk(repo.ID, s.now().Add(delay).Unix())
	if err == nil && s.queue != nil && delay <= reviewSettle {
		err = s.enqueueReviews(repo.ID, delay)
	}
	if err != nil {
		// the next list asks again
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot have the reviews of the pull requests read")
	}
}

// reviewed takes a webhook that tells the review of a pull request changed.
func (s *Reader) reviewed(repo *model.Repo, number int64) {
	kept := false
	_, err := s.writer.Apply(repo, number, nil, func(row *model.Pull) bool {
		kept = row.Rev != 0
		row.ReviewAskedAt = s.now().Unix()
		return kept
	})
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write that the review of a pull request changed")
	}
	if kept {
		s.askReviews(repo, reviewSettle)
	} else {
		s.Changed(model.PullAsk{RepoID: repo.ID, Number: number})
	}
}

// ReviewsMissed takes webhooks of reviews that did not reach the server, the
// last sent at then: what was read before is read again.
func (s *Reader) ReviewsMissed(repo *model.Repo, then time.Time) {
	asked, err := s.store.PullReviewReread(repo.ID, then.Unix()+1, s.now().Unix())
	if err == nil && asked && s.queue != nil {
		err = s.enqueueReviews(repo.ID, 0)
	}
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot have the reviews of the pull requests read again")
	}
}

// reviewsAfterRead has the reviews read that a read of the pull requests told
// are not of now: of new ones, and of those that changed or ended with no
// webhook.
func (s *Reader) reviewsAfterRead(repo *model.Repo, f forge.Forge) error {
	if _, ok := f.(forge.PullSnapshotter); !ok {
		return nil
	}
	open, ended, err := s.toReview(repo.ID)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	if slices.ContainsFunc(slices.Concat(open, ended), func(row *model.Pull) bool {
		return reviewChanged(row) && row.ReviewRetryAt <= now
	}) {
		s.askReviews(repo, 0)
	}
	return nil
}

// toReview gives the pull requests of the repo whose reviews are read: the open
// ones, and those that ended with a change of it not read.
func (s *Reader) toReview(repoID int64) (open, ended []*model.Pull, err error) {
	if open, err = s.store.PullsOpen(repoID); err != nil {
		return nil, nil, err
	}
	ended, err = s.store.PullsEndedUnread(repoID, s.now().Add(-askKeep).Unix())
	return open, ended, err
}

// reviewChanged tells whether the review of the row may be another than is kept.
func reviewChanged(row *model.Pull) bool {
	return row.ReviewAskedAt != 0 && row.ReviewAskedAt >= row.ReviewReadAt ||
		row.State == model.PullOpen && (row.ReviewOf == 0 || row.ForgeUpdatedAt > row.ReviewOf)
}

// ReviewReadsAreStale tells whether at now the reads of the reviews of a repo, or
// of which of its pull requests merge, do not succeed for StaleAfter: then that
// is of all of them, not of one the forge does not tell of.
func ReviewReadsAreStale(sync *model.PullReviewSync, now time.Time) bool {
	return sync != nil && sync.Asks != 0 && (sync.ErrorAt != 0 && IsStale(sync.ErrorAt, now) || IsStale(sync.MergesAt, now))
}

// ReviewsAreStale tells whether at now the review of an open pull request of a
// repo is told as it was StaleAfter ago or before though it changed, or whether
// it merges, which nothing tells a change of: for whatever reason, the forge
// failing, its limit or that it computes it for so long. Not of a forge that
// never tells them.
func ReviewsAreStale(sync *model.PullReviewSync, row *model.Pull, now time.Time) bool {
	switch {
	case sync == nil || sync.Asks == 0:
		return false
	case sync.ErrorAt != 0 && IsStale(sync.ErrorAt, now):
		return true
	case row.State == model.PullOpen && IsStale(max(sync.MergesAt, row.ReviewReadAt, row.OpenSince), now):
		return true
	case row.MergeResetAt != 0 && IsStale(row.MergeResetAt, now):
		return true
	}
	return reviewChanged(row) && IsStale(max(row.ReviewAskedAt, row.SyncedAt), now)
}

func (s *Reader) enqueueReviews(repoID int64, delay time.Duration) error {
	_, err := s.queue.Enqueue(ReviewJobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, delay)
	return err
}

// sweepReviews queues reads of the reviews due.
func (s *Reader) sweepReviews() {
	err := func() error {
		except, limit, err := s.toQueue(ReviewJobKind)
		if err != nil || limit <= 0 {
			return err
		}
		due, err := s.store.PullReviewsDue(s.now().Unix(), except, limit)
		for _, repoID := range due {
			if err == nil {
				err = s.enqueueReviews(repoID, 0)
			}
		}
		return err
	}()
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot queue the reads of the reviews due")
	}
}

func (s *Reader) runReviews(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	defer s.sweepReviews()
	return s.SyncReviews(ctx, p.RepoID)
}

// SyncReviews reads the reviews of the open pull requests of the repo that are
// due, and whether they merge. A forge that fails is noted, not an error: they
// are due again later.
func (s *Reader) SyncReviews(ctx context.Context, repoID int64) error {
	repo, err := s.store.GetRepo(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
		return nil
	}
	if err != nil {
		return err
	}
	sync, err := s.store.PullReviewSync(repoID)
	if err != nil {
		return err
	}
	r := &reviewing{Reader: s, writer: s.writer, repo: repo, sync: sync, began: s.now()}
	failing := sync.ErrorAt
	if sync.DueAt == 0 || sync.DueAt > r.began.Unix() {
		return nil // read since the job was queued
	}
	if r.limit, err = s.store.PullLimit(repo.UserID); err != nil {
		return err
	}
	sync.DueAt = 0
	if until := r.refusedUntil(); !until.IsZero() {
		r.dueBy(until)
	} else if err := r.read(ctx); err != nil {
		return err
	}
	if err := s.store.PullReviewSyncSave(repo, sync, s.now().Unix()); err != nil {
		return err
	}
	if sync.ErrorAt != failing {
		s.writer.tell(repo.ID)
	}
	return nil
}

// reviewing is one read of the reviews of a repo as it goes.
type reviewing struct {
	*Reader
	// writer writes as this read
	writer *Writer
	repo   *model.Repo
	user   *model.User
	forge  forge.Forge
	from   forge.PullSnapshotter
	sync   *model.PullReviewSync
	limit  *model.PullLimit
	began  time.Time
	// hooked tells the webhook of the repo tells of reviews
	hooked bool
	// tried are the pull requests whose review was asked for
	tried map[int64]bool
}

// refusedUntil is until when the forge is not asked, zero when it is: it limits
// the calls, or does not answer.
func (r *reviewing) refusedUntil() time.Time {
	if until := time.Unix(r.limit.ReviewUntil, 0); until.After(r.began) {
		return until
	}
	if until := time.Unix(r.limit.Until, 0); r.limit.DownSince != 0 && until.After(r.began) {
		return until
	}
	return time.Time{}
}

// dueBy has the reviews read at then at the latest.
func (r *reviewing) dueBy(then time.Time) {
	if at := max(then.Unix(), 1); r.sync.DueAt == 0 || at < r.sync.DueAt {
		r.sync.DueAt = at
	}
}

// read reads what is due and tells in sync when to go on; its error is the
// store's, or that the server stops.
func (r *reviewing) read(ctx context.Context) error {
	failed, err := r.ask(ctx)
	if err == nil {
		err = context.Cause(ctx) // stopped, the forge did not fail
	}
	if err != nil {
		return err
	}
	logger := log.With().Str("repo", r.repo.FullName).Logger()
	if failed == nil {
		r.reviews.WithLabelValues("ok").Inc()
		if r.sync.ErrorAt != 0 {
			logger.Info().Msg("pulls: the forge tells the reviews of a repo again")
		}
		r.sync.Error, r.sync.ErrorAt = "", 0
		return nil
	}
	was := r.sync.Error
	r.sync.Error = errorText(failed)
	if r.sync.ErrorAt == 0 {
		r.sync.ErrorAt = r.began.Unix()
	}
	since := time.Unix(r.sync.ErrorAt, 0)
	r.sync.DueAt = 0
	if errors.Is(failed, forge_types.ErrRateLimited) {
		r.reviews.WithLabelValues("limited").Inc()
		until, err := r.limited(failed)
		if err != nil {
			return err
		}
		r.dueBy(until)
	} else {
		r.reviews.WithLabelValues("failed").Inc()
		r.dueBy(r.began.Add(failedFor(since, r.began)))
	}
	if was != r.sync.Error {
		logger.Warn().Err(failed).Time("since", since).Msg("pulls: the forge does not tell the reviews of a repo")
	}
	return nil
}

// limited keeps that the forge limits its calls as failed tells, and tells until
// when.
func (r *reviewing) limited(failed error) (time.Time, error) {
	until := r.began.Add(limitedFor(failed, r.began))
	r.limit.ReviewUntil = until.Unix()
	return until, r.store.PullReviewLimited(r.repo.UserID, r.limit.ReviewUntil)
}

// connect finds the forge of the repo and the user it is asked as, from too unless
// it does not tell of reviews. It tells why it cannot be asked, and the error of
// the store.
func (r *reviewing) connect(ctx context.Context) (failed, err error) {
	if r.forge, failed = r.forgeOf(r.repo); failed != nil {
		return failed, nil
	}
	r.from, _ = r.forge.(forge.PullSnapshotter)
	if r.user, err = r.store.GetUser(r.repo.UserID); errors.Is(err, types.ErrRecordNotExist) {
		return fmt.Errorf("the owner of the repo: %w", err), nil
	} else if err != nil {
		return nil, err
	}
	refresh, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	forge.Refresh(refresh, r.forge, r.store, r.user)
	return nil, nil
}

// ask asks the forge for what is due. It tells why the forge did not tell, but
// for a failure to tell of single pull requests, and the error of the store. A
// panic of the forge's client is a failure of the forge.
func (r *reviewing) ask(ctx context.Context) (failed, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Error().Int64("repo", r.repo.ID).Interface("panic", p).Str("stack", string(debug.Stack())).
				Msg("pulls: a read of the reviews of a repo panicked")
			failed, err = fmt.Errorf("the read of the reviews panicked: %v", p), nil
		}
	}()
	if failed, err := r.connect(ctx); failed != nil || err != nil || r.from == nil {
		return failed, err
	}
	if err := r.updateHook(ctx); err != nil {
		return nil, err
	}

	open, ended, err := r.toReview(r.repo.ID)
	if err != nil {
		return nil, err
	}
	if failed, err := r.snapshots(ctx, slices.Concat(open, ended)); err != nil || failed != nil {
		return failed, err
	}
	if open, ended, err = r.toReview(r.repo.ID); err != nil {
		return nil, err
	}
	var wait time.Time
	if due := r.mergesDue(open); !due.IsZero() && !due.After(r.now()) {
		if wait = r.waits(r.unmerged(open)); wait.IsZero() {
			if failed, err := r.merges(ctx, open); failed != nil || err != nil {
				return failed, err
			}
			if open, err = r.store.PullsOpen(r.repo.ID); err != nil {
				return nil, err
			}
		}
	}
	r.next(open, ended, wait)
	return nil, nil
}

// next tells when to go on with the rows as they are now; whether they merge is
// not asked before then.
func (r *reviewing) next(open, ended []*model.Pull, then time.Time) {
	for _, row := range slices.Concat(open, ended) {
		changed, due := r.reviewDue(row)
		if r.tried[row.Number] {
			// one still due was told of as it was before
			due = latest(due, r.now().Add(askRetry))
		}
		r.dueBy(latest(due, r.waits(changed)))
	}
	if due := r.mergesDue(open); !due.IsZero() {
		r.dueBy(latest(due, then))
	}
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// reviewDue is when the review of the row is to be read, and whether that is
// because it changed.
func (r *reviewing) reviewDue(row *model.Pull) (changed bool, at time.Time) {
	retry := time.Unix(row.ReviewRetryAt, 0)
	switch {
	case reviewChanged(row):
		return true, latest(r.began, retry)
	case row.ReviewReadAt < r.sync.RereadAt:
		return false, latest(r.began, retry)
	}
	every := reviewEvery
	if row.Threads > 0 && !r.hooked {
		every = threadsEvery
	}
	return false, latest(time.Unix(row.ReviewReadAt, 0).Add(every), retry)
}

// waits is until when the limit of the calls has a read wait: of something that
// changed, or one to make sure. Zero when it does not.
func (r *reviewing) waits(changed bool) time.Time {
	leaves := int64(sureLeaves)
	if changed {
		leaves = allLeave
	}
	return waitsFor(r.limit.ReviewBudget(), leaves, r.now())
}

// waitsFor is until when a read that leaves so many percent of the budget waits at
// now, zero when it does not.
func waitsFor(b model.PullBudget, leaves int64, now time.Time) time.Time {
	reset := time.Unix(b.Reset, 0)
	if !reset.After(now) || b.Left*100 > b.Limit*leaves {
		return time.Time{}
	}
	return reset.Add(time.Second)
}

func budgetOf(told forge_types.CallBudget) model.PullBudget {
	return model.PullBudget{Limit: told.Limit, Left: told.Left, Reset: told.Reset.Unix()}
}

// told keeps what the forge told of the limit of its calls.
func (r *reviewing) told(budget forge_types.CallBudget) error {
	if budget.Reset.IsZero() {
		return nil
	}
	until, b := r.limit.ReviewUntil, budgetOf(budget)
	r.limit.ReviewUntil, r.limit.ReviewLimit, r.limit.ReviewLeft, r.limit.ReviewReset = 0, b.Limit, b.Left, b.Reset
	return r.store.PullReviewBudget(r.repo.UserID, until, b)
}

// updateHook has the webhook of the repo tell of reviews, and looks whether it
// does once in a while. Without the right to change it the reviews are read all
// the same, later. Its error is the store's.
func (r *reviewing) updateHook(ctx context.Context) error {
	updater, ok := r.forge.(forge.HookUpdater)
	if !ok || r.hookLink == "" {
		return nil
	}
	events := updater.HookEvents()
	r.hooked = r.sync.HookEvents == events
	if r.sync.HookCheckAt > r.began.Unix() && (r.hooked || r.sync.HookEvents == "") || r.limit.Until > r.began.Unix() {
		return nil
	}
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	added, err := updater.EnsureHookEvents(call, r.user, r.repo, r.hookLink)
	logger := log.With().Str("repo", r.repo.FullName).Logger()
	switch {
	case err == nil:
		r.hooked = true
		r.sync.HookEvents, r.sync.HookCheckAt = events, r.began.Add(hookEvery).Unix()
		if len(added) > 0 {
			logger.Info().Strs("events", added).Msg("pulls: the webhook of a repo tells of more events")
		}
	case ctx.Err() != nil:
		// stopped
	case errors.Is(err, forge_types.ErrRateLimited):
		// of the calls of the list, and of all others with the token
		r.limit.Until = r.began.Add(limitedFor(err, r.began)).Unix()
		return r.store.PullLimitSave(r.repo.UserID, r.limit.Until)
	case errors.Is(err, forge_types.ErrHookForbidden), errors.Is(err, forge_types.ErrHookNotFound):
		r.hooked = false
		r.sync.HookEvents, r.sync.HookCheckAt = "", r.began.Add(hookEvery).Unix()
		logger.Warn().Err(err).Msg("pulls: cannot have the webhook of a repo tell of reviews: they are read less often")
	default:
		if !r.hooked {
			r.sync.HookEvents = "" // of other events than now
		}
		r.sync.HookCheckAt = r.began.Add(hookRetry).Unix()
		logger.Warn().Err(err).Msg("pulls: cannot look what the webhook of a repo tells of")
	}
	return nil
}

// snapshots reads the reviews due, those that changed first. It tells why the
// forge did not tell, but for single ones: those are asked for again by
// themselves.
func (r *reviewing) snapshots(ctx context.Context, rows []*model.Pull) (failed, err error) {
	var changed, sure []*model.Pull
	for _, row := range rows {
		switch is, at := r.reviewDue(row); {
		case at.After(r.began):
		case is:
			changed = append(changed, row)
		default:
			sure = append(sure, row)
		}
	}
	if !r.waits(true).IsZero() {
		return nil, nil
	}
	if !r.waits(false).IsZero() {
		sure = nil
	}
	// others each time: none waits behind one the forge fails to tell
	rand.Shuffle(len(changed), func(i, j int) { changed[i], changed[j] = changed[j], changed[i] })
	rand.Shuffle(len(sure), func(i, j int) { sure[i], sure[j] = sure[j], sure[i] })
	asked := slices.Concat(changed, sure)
	asked = asked[:min(len(asked), reviewsAtOnce)]
	if len(asked) == 0 {
		return nil, nil
	}
	numbers := make([]int64, len(asked))
	for i, row := range asked {
		numbers[i] = row.Number
	}
	threads, err := r.store.PullThreads(r.repo.ID, numbers...)
	if err != nil {
		return nil, err
	}
	answer, told, failed, err := r.answer(ctx, reviewTimeout, numbers)
	if err != nil {
		return failed, err
	}
	r.tried = make(map[int64]bool, len(numbers))
	for _, number := range numbers {
		r.tried[number] = true
	}
	if answer == nil {
		return failed, nil
	}
	// of all of them first: who reports in one may only have a comment in another
	if found := reporters(answer.Told, r.sync.Automation); len(found) > 0 {
		r.sync.Automation = append(slices.Clone(r.sync.Automation), found...)
		r.sync.RereadAt = max(r.sync.RereadAt, r.began.Unix())
	}
	for number, t := range told {
		if _, err := r.keep(number, t, threads); err != nil {
			return failed, err
		}
	}
	for _, number := range answer.Missing {
		if err := r.untold(number, forge_types.ErrPullRequestNotFound, func(*model.Pull) bool { return true }); err != nil {
			return failed, err
		}
		// the list tells how it is, and whether the repo is still
		r.Changed(model.PullAsk{RepoID: r.repo.ID, Number: number})
	}
	for number, why := range answer.Failed {
		if err := r.untold(number, why, func(*model.Pull) bool { return true }); err != nil {
			return failed, err
		}
	}
	return failed, nil
}

// answer has the forge tell of the pull requests with the numbers, and keeps what
// it tells of its limit; told are those it told, by number. Without an answer
// failed tells why.
func (r *reviewing) answer(ctx context.Context, timeout time.Duration, numbers []int64) (answer *forge_types.PullSnapshots, told map[int64]*forge_types.PullSnapshot, failed, err error) {
	call, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, budget, failed := r.from.PullSnapshots(call, r.user, r.repo, numbers)
	if err := r.told(budget); err != nil || answer == nil {
		return nil, nil, failed, err
	}
	told = make(map[int64]*forge_types.PullSnapshot, len(answer.Told))
	for _, t := range answer.Told {
		number, err := numberOf(&t.PullRequest.PullRequest)
		if err == nil {
			err = ofRepo(r.repo, &t.PullRequest)
		}
		if err != nil {
			return nil, nil, errors.Join(failed, err), nil
		}
		told[number] = t
	}
	return answer, told, failed, nil
}

// keep writes what the forge told of a pull request, and tells whether it was of
// now.
func (r *reviewing) keep(number int64, told *forge_types.PullSnapshot, threads []*model.PullThread) (bool, error) {
	s := &snapshot{told: told, began: r.began, now: r.now(), automation: r.sync.Automation}
	for _, t := range threads {
		if t.Number == number {
			s.threads = append(s.threads, t)
		}
	}
	over := false
	kept, err := r.writer.applyReview(r.repo, number, func(row *model.Pull) ([]*model.PullThread, bool) {
		over = overtaken(row, &told.PullRequest, r.began)
		if row.Rev == 0 || over {
			return nil, false // forgotten meanwhile, or pushed to
		}
		return s.write(row)
	})
	if err == nil && over {
		r.Changed(model.PullAsk{RepoID: r.repo.ID, Number: number, UpdatedAt: told.UpdatedAt})
	}
	return kept, err
}

// untold has a pull request the forge did not tell asked for again later: what
// is kept of its review stays, as does that it is not known. Not one that still
// tells it does not have to be: another read may have told of it meanwhile.
func (r *reviewing) untold(number int64, why error, still func(*model.Pull) bool) error {
	first := false
	now := r.now()
	_, err := r.writer.Apply(r.repo, number, nil, func(row *model.Pull) bool {
		if row.Rev == 0 || !still(row) {
			return false
		}
		row.ReviewTries++
		first = row.ReviewFailedAt == 0
		row.ReviewFailedAt = cmp.Or(row.ReviewFailedAt, now.Unix())
		wait := min(max(askRetry, now.Sub(time.Unix(row.ReviewFailedAt, 0))), reviewRetryMax)
		row.ReviewRetryAt = now.Add(wait).Unix()
		return true
	})
	if first && err == nil {
		log.Warn().Err(why).Str("repo", r.repo.FullName).Int64("pull", number).Msg("pulls: the forge does not tell the review of a pull request")
	}
	return err
}

// unmerged tells whether one was pushed to, or its CI passed, and it is not known
// since whether it merges.
func (r *reviewing) unmerged(rows []*model.Pull) bool {
	return slices.ContainsFunc(rows, func(row *model.Pull) bool { return !r.mergeDue(row).IsZero() })
}

// mergeDue is when to ask whether the row merges, of one pushed to not long
// ago, or whose CI passed not long ago while it was blocked; zero for the others.
func (r *reviewing) mergeDue(row *model.Pull) time.Time {
	since := row.MergeResetAt
	if since == 0 && blockedThoughGreen(row) {
		since = row.HeadFinishedAt
	}
	if since == 0 {
		return time.Time{}
	}
	for _, after := range mergeRetries {
		if at := time.Unix(since, 0).Add(after); time.Unix(r.sync.MergesAt, 0).Before(at) {
			return at
		}
	}
	return time.Time{}
}

// mergesDue is when to ask which of the rows merge, zero for never.
func (r *reviewing) mergesDue(rows []*model.Pull) time.Time {
	if len(rows) == 0 {
		return time.Time{}
	}
	due := time.Unix(r.sync.MergesAt, 0).Add(mergesEvery)
	for _, row := range rows {
		if at := r.mergeDue(row); !at.IsZero() && at.Before(due) {
			due = at
		}
	}
	return due
}

// merges asks which of the open pull requests merge.
func (r *reviewing) merges(ctx context.Context, rows []*model.Pull) (failed, err error) {
	began := r.now()
	call, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	told, budget, failed := r.from.PullMerges(call, r.user, r.repo)
	if err := r.told(budget); err != nil {
		return failed, err
	}
	if failed != nil {
		return failed, nil
	}
	open := make(map[int64]*model.Pull, len(rows))
	for _, row := range rows {
		open[row.Number] = row
	}
	now := r.now()
	for i := range told {
		row, t := open[told[i].Number], &told[i]
		if row == nil {
			continue
		}
		if _, err := r.writer.Apply(r.repo, t.Number, row, func(row *model.Pull) bool {
			return row.Rev != 0 && row.HeadSHA == t.HeadSHA && mergeable(row, &t.PullMerge, began, now)
		}); err != nil {
			return nil, err
		}
	}
	r.sync.MergesAt = began.Unix()
	return nil, nil
}

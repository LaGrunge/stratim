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
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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

	// The version of the events a forge has a webhook tell of
	// (forge.HookUpdater): one more has every webhook looked at again. One that
	// cannot be changed is tried again after hookRetry.
	hookEvents = 1
	hookRetry  = 24 * time.Hour
)

// mergeRetries are how long after a push whether it merges is asked, as long as
// the forge computes it; then every mergesEvery.
var mergeRetries = []time.Duration{mergeSettle, time.Minute}

// UpdateHooks has the webhooks of the repos to link, as forge.Activate took it,
// tell of all the server takes. Before Run.
func (s *Reader) UpdateHooks(link string) { s.hookLink = link }

// tellsReviews tells whether the forge of the repo tells of reviews.
func (s *Reader) tellsReviews(repo *model.Repo) bool {
	f, err := s.forgeOf(repo)
	if err != nil {
		return false // the reads of the repo tell
	}
	_, ok := f.(forge.PullSnapshotter)
	return ok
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

// reviewsAfterList has the reviews read that a list told are not of now: of new
// ones, and of those that changed with no webhook.
func (s *Reader) reviewsAfterList(repo *model.Repo, f forge.Forge) error {
	if _, ok := f.(forge.PullSnapshotter); !ok {
		return nil
	}
	rows, err := s.store.PullsOpen(repo.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(rows, reviewChanged) {
		s.askReviews(repo, 0)
	}
	return nil
}

// reviewChanged tells whether the review of the row may be another than is kept.
func reviewChanged(row *model.Pull) bool {
	return row.ReviewOf == 0 || row.ForgeUpdatedAt > row.ReviewOf ||
		row.ReviewAskedAt != 0 && row.ReviewAskedAt >= row.ReviewReadAt
}

func (s *Reader) enqueueReviews(repoID int64, delay time.Duration) error {
	_, err := s.queue.Enqueue(ReviewJobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, delay)
	return err
}

// sweepReviews queues reads of the reviews due.
func (s *Reader) sweepReviews() {
	err := func() error {
		stored, err := s.store.JobsOfKind(ReviewJobKind)
		if err != nil {
			return err
		}
		limit := queued - len(stored)
		if limit <= 0 {
			return nil
		}
		except := make([]int64, 0, len(stored))
		for _, job := range stored {
			if id, err := strconv.ParseInt(job.Key, 10, 64); err == nil && job.State != model.JobFailed {
				except = append(except, id)
			}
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
	r := &reviewing{Reader: s, repo: repo, sync: sync, began: s.now()}
	if sync.DueAt == 0 || sync.DueAt > r.began.Unix() {
		return nil // read since the job was queued
	}
	if r.limit, err = s.store.PullLimit(repo.UserID); err != nil {
		return err
	}
	sync.DueAt = 0
	if until := time.Unix(r.limit.ReviewUntil, 0); until.After(r.began) {
		r.dueBy(until)
	} else if until := time.Unix(r.limit.Until, 0); r.limit.DownSince != 0 && until.After(r.began) {
		r.dueBy(until) // it does not answer
	} else if err := r.read(ctx); err != nil {
		return err
	}
	return s.store.PullReviewSyncSave(repo, sync, s.now().Unix())
}

// reviewing is one read of the reviews of a repo as it goes.
type reviewing struct {
	*Reader
	repo  *model.Repo
	user  *model.User
	forge forge.Forge
	from  forge.PullSnapshotter
	sync  *model.PullReviewSync
	limit *model.PullLimit
	began time.Time
	// tried are the pull requests whose review was asked for
	tried map[int64]bool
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
		until := r.began.Add(limitedFor(failed, r.began))
		r.limit.ReviewUntil = until.Unix()
		r.dueBy(until)
		if err := r.store.PullReviewLimitSave(r.limit); err != nil {
			return err
		}
	} else {
		r.reviews.WithLabelValues("failed").Inc()
		r.dueBy(r.began.Add(failedFor(since, r.began)))
	}
	if was != r.sync.Error {
		logger.Warn().Err(failed).Time("since", since).Msg("pulls: the forge does not tell the reviews of a repo")
	}
	return nil
}

// ask asks the forge for what is due. It tells why the forge did not tell, and
// the error of the store.
func (r *reviewing) ask(ctx context.Context) (failed, err error) {
	if r.forge, failed = r.forgeOf(r.repo); failed != nil {
		return failed, nil
	}
	var ok bool
	if r.from, ok = r.forge.(forge.PullSnapshotter); !ok {
		return nil, nil
	}
	if r.user, err = r.store.GetUser(r.repo.UserID); errors.Is(err, types.ErrRecordNotExist) {
		return fmt.Errorf("the owner of the repo: %w", err), nil
	} else if err != nil {
		return nil, err
	}
	refresh, cancel := context.WithTimeout(ctx, callTimeout)
	forge.Refresh(refresh, r.forge, r.store, r.user)
	cancel()
	r.updateHook(ctx)

	rows, err := r.store.PullsOpen(r.repo.ID)
	if err != nil {
		return nil, err
	}
	some, failed, err := r.snapshots(ctx, rows)
	if err != nil || failed != nil && (!some || errors.Is(failed, forge_types.ErrRateLimited)) {
		return failed, err
	}
	if rows, err = r.store.PullsOpen(r.repo.ID); err != nil {
		return failed, err
	}
	var wait time.Time
	if due := r.mergesDue(rows); !due.IsZero() && !due.After(r.now()) {
		if wait = r.waits(r.unmerged(rows)); wait.IsZero() {
			if of, err := r.merges(ctx, rows); of != nil || err != nil {
				return errors.Join(failed, of), err
			}
			if rows, err = r.store.PullsOpen(r.repo.ID); err != nil {
				return failed, err
			}
		}
	}
	r.next(rows, wait)
	return failed, nil
}

// next tells when to go on with the rows as they are now; whether they merge is
// not asked before then.
func (r *reviewing) next(rows []*model.Pull, then time.Time) {
	for _, row := range rows {
		changed, due := r.reviewDue(row)
		if changed && r.tried[row.Number] {
			// told of as it was before it changed
			due = r.now().Add(askRetry)
		}
		r.dueBy(latest(due, r.waits(changed)))
	}
	if due := r.mergesDue(rows); !due.IsZero() {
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
	switch {
	case reviewChanged(row):
		return true, r.began
	case row.ReviewReadAt < r.sync.LearnedAt:
		return false, r.began
	}
	every := reviewEvery
	if row.Threads > 0 && r.sync.HookEvents < hookEvents {
		every = threadsEvery
	}
	return false, time.Unix(row.ReviewReadAt, 0).Add(every)
}

// waits is until when the limit of the calls has a read wait: of something that
// changed, or one to make sure. Zero when it does not.
func (r *reviewing) waits(changed bool) time.Time {
	leaves := int64(sureLeaves)
	if changed {
		leaves = allLeave
	}
	reset := time.Unix(r.limit.ReviewReset, 0)
	if !reset.After(r.now()) || r.limit.ReviewLeft*100 > r.limit.ReviewLimit*leaves {
		return time.Time{}
	}
	return reset.Add(time.Second)
}

// told keeps what the forge told of the limit of its calls.
func (r *reviewing) told(budget forge_types.CallBudget) error {
	if budget.Reset.IsZero() {
		return nil
	}
	r.limit.ReviewUntil = 0
	r.limit.ReviewLimit, r.limit.ReviewLeft, r.limit.ReviewReset = budget.Limit, budget.Left, budget.Reset.Unix()
	return r.store.PullReviewLimitSave(r.limit)
}

// updateHook has the webhook of the repo tell of reviews, once. Without the
// right to change it the reviews are read all the same, later.
func (r *reviewing) updateHook(ctx context.Context) {
	updater, ok := r.forge.(forge.HookUpdater)
	if !ok || r.hookLink == "" || r.sync.HookEvents >= hookEvents ||
		r.began.Sub(time.Unix(r.sync.HookTriedAt, 0)) < hookRetry || r.limit.Until > r.began.Unix() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	added, err := updater.EnsureHookEvents(ctx, r.user, r.repo, r.hookLink)
	logger := log.With().Str("repo", r.repo.FullName).Logger()
	if err != nil {
		if ctx.Err() == nil || !errors.Is(ctx.Err(), context.Canceled) {
			r.sync.HookTriedAt = r.began.Unix()
		}
		logger.Warn().Err(err).Msg("pulls: cannot have the webhook of a repo tell of reviews: they are read less often")
		return
	}
	r.sync.HookEvents, r.sync.HookTriedAt = hookEvents, 0
	if len(added) > 0 {
		logger.Info().Strs("events", added).Msg("pulls: the webhook of a repo tells of more events")
	}
}

// snapshots reads the reviews due, those that changed first. It tells whether
// the forge told any.
func (r *reviewing) snapshots(ctx context.Context, rows []*model.Pull) (some bool, failed, err error) {
	var changed, sure []*model.Pull
	for _, row := range rows {
		switch is, at := r.reviewDue(row); {
		case is:
			changed = append(changed, row)
		case !at.After(r.began):
			sure = append(sure, row)
		}
	}
	if !r.waits(true).IsZero() {
		return false, nil, nil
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
		return false, nil, nil
	}
	numbers := make([]int64, len(asked))
	for i, row := range asked {
		numbers[i] = row.Number
	}
	threads, err := r.store.PullThreads(r.repo.ID, numbers...)
	if err != nil {
		return false, nil, err
	}
	call, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	told, budget, failed := r.from.PullSnapshots(call, r.user, r.repo, numbers)
	if err := r.told(budget); err != nil {
		return false, failed, err
	}
	r.tried = make(map[int64]bool, len(numbers))
	for _, number := range numbers {
		r.tried[number] = true
	}
	seen := make(map[int64]bool, len(told))
	for _, t := range told {
		number, err := numberOf(&t.PullRequest.PullRequest)
		if err == nil {
			err = ofRepo(r.repo, &t.PullRequest)
		}
		if err != nil {
			return false, errors.Join(failed, err), nil
		}
		seen[number] = true
		if err := r.keep(number, t, threads); err != nil {
			return false, failed, err
		}
	}
	if failed != nil {
		return len(told) > 0, failed, nil
	}
	for _, number := range numbers {
		if !seen[number] {
			// the list tells how it is, and whether the repo is still
			if err := r.gone(number); err != nil {
				return false, nil, err
			}
		}
	}
	return true, nil, nil
}

// keep writes what the forge told of a pull request.
func (r *reviewing) keep(number int64, told *forge_types.PullSnapshot, threads []*model.PullThread) error {
	s := &snapshot{told: told, began: r.began, now: r.now(), automation: r.sync.Automation}
	for _, t := range threads {
		if t.Number == number {
			s.threads = append(s.threads, t)
		}
	}
	var learned []string
	err := r.writer.applyReview(r.repo, number, func(row *model.Pull) (threads []*model.PullThread, ok bool) {
		if row.Rev == 0 {
			return nil, false // forgotten meanwhile
		}
		threads, learned, ok = s.write(row)
		return threads, ok
	})
	if len(learned) > 0 {
		r.sync.Automation = append(slices.Clone(r.sync.Automation), learned...)
		r.sync.LearnedAt = r.began.Unix()
	}
	return err
}

// gone takes a pull request the forge does not have: the list asks for it.
func (r *reviewing) gone(number int64) error {
	_, err := r.writer.Apply(r.repo, number, nil, func(row *model.Pull) bool {
		if row.Rev == 0 {
			return false
		}
		row.ReviewOf, row.ReviewReadAt = max(row.ForgeUpdatedAt, 1), r.began.Unix()
		return true
	})
	if err == nil {
		r.Changed(model.PullAsk{RepoID: r.repo.ID, Number: number})
	}
	return err
}

// unmerged tells whether one was pushed to and it is not known since whether it
// merges.
func (r *reviewing) unmerged(rows []*model.Pull) bool {
	return slices.ContainsFunc(rows, func(row *model.Pull) bool { return !r.mergeDue(row).IsZero() })
}

// mergeDue is when to ask whether the row merges, of one pushed to not long
// ago; zero for the others.
func (r *reviewing) mergeDue(row *model.Pull) time.Time {
	if row.MergeResetAt == 0 {
		return time.Time{}
	}
	for _, after := range mergeRetries {
		if at := time.Unix(row.MergeResetAt, 0).Add(after); time.Unix(r.sync.MergesAt, 0).Before(at) {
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

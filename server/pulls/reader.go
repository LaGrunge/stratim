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
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// JobKind is the kind of the jobs that read the pull requests of a repo.
	JobKind = "pulls.sync"

	// The pull requests of a repo are read again after syncEvery, or after
	// syncEveryHooked when the webhooks of its forge tell what changed, or
	// after callShare for each call the reads of all repos of its owner take if
	// that is longer, syncEveryMax at most.
	syncEvery       = time.Minute
	syncEveryHooked = 5 * time.Minute
	callShare       = 3 * time.Second
	syncEveryMax    = 10 * time.Minute
	// A forge that does not answer is asked again after syncEvery, less and
	// less often the longer it does not: every failEveryMax at the least, or
	// askRetry after the last try once a webhook came. One that limits the
	// token of an owner is not asked with it before it said, for limitedMax at
	// most, whatever comes.
	failEveryMax = 5 * time.Minute
	askRetry     = 30 * time.Second
	limitedMax   = time.Hour
	// One that did not answer a call at all is not asked for the other repos of
	// the owner either, as long as for the one it was asked of; then one read
	// asks it, the others waiting for that for probeFor.
	probeFor = 90 * time.Second

	// A server reads readsAtOnce repos at once, and leaves its other workers
	// to other jobs. At most queued reads wait to be run of all servers, so
	// that one a webhook asks for never waits long: the next is queued as one
	// ends, and every sweepEvery. One whose server is gone is made again after
	// lease.
	readsAtOnce = 2
	queued      = 2 * readsAtOnce
	sweepEvery  = 5 * time.Second
	lease       = time.Minute
	// A read the store failed is tried again after retryMax at most.
	retryMax = time.Minute
	// A webhook's read goes before those queued less than ahead ago.
	ahead = time.Hour

	// A call of the forge takes callTimeout at most, a read of a repo
	// readTimeout: enough for some thousands of open pull requests.
	callTimeout = 30 * time.Second
	readTimeout = 5 * time.Minute
	// A repo due again as its read ends is read again in the same job, for
	// againFor and againMax times at most.
	againFor = time.Minute
	againMax = 20
	// One page asks for pullsPerPage pull requests; a forge may give fewer,
	// up to its own page size.
	pullsPerPage = 100
	// At most lookupsAtOnce pull requests are asked for by number in one read,
	// the others in the next, at once.
	lookupsAtOnce = 20
	// One a webhook told of that the forge fails to tell of is asked for no
	// longer than askKeep.
	askKeep = 24 * time.Hour
	// One the forge tells of as it was before the webhook is asked for again
	// every askRetry, for askLag at most.
	askLag = 10 * time.Minute

	// The longest error kept of a read.
	maxErrorLen = 1000
	// A failure that lasts is logged again every logEvery.
	logEvery = time.Hour

	// StaleAfter is how long after the last read that succeeded the pull
	// requests of a repo are told as stale.
	StaleAfter = 15 * time.Minute
)

// Trouble is why the pull requests of a repo are not told, or not as they are
// now; none when they are.
type Trouble string

const (
	// Warming: they are read for the first time.
	Warming Trouble = "warming"
	// ForgeUnavailable: they were never read, the forge does not answer.
	ForgeUnavailable Trouble = "forge_unavailable"
	// Stale: they were not read for StaleAfter, and are told as they were.
	Stale Trouble = "stale"
	// ReviewsStale: a review that changed, or any, was not read for StaleAfter,
	// nor whether they merge: that is told as it was.
	ReviewsStale Trouble = "reviews_stale"
)

// TroubleOf is the trouble at now of a repo whose reads went as sync tells,
// nil when none was made.
func TroubleOf(sync *model.PullSync, now time.Time) Trouble {
	switch {
	case sync == nil || sync.SeededAt == 0 && sync.Error == "":
		return Warming
	case sync.SeededAt == 0:
		return ForgeUnavailable
	case IsStale(sync.ListSyncedAt, now):
		return Stale
	}
	return ""
}

// IsStale tells whether what the forge told at then, unix seconds, is too old
// at now to be told as it is.
func IsStale(then int64, now time.Time) bool {
	return now.Sub(time.Unix(then, 0)) >= StaleAfter
}

// Reader reads the pull requests of the repos from their forges into the
// store, as jobs: one read of a repo at a time, whichever server runs it.
type Reader struct {
	store   store.Store
	forgeOf func(*model.Repo) (forge.Forge, error)
	writer  *Writer
	queue   jobs.Enqueuer
	reads   *prometheus.CounterVec
	reviews *prometheus.CounterVec
	past    *prometheus.CounterVec
	// hookLink is where the webhooks of the repos go, empty for them to be left
	// as they are
	hookLink string
	now      func() time.Time

	mu sync.Mutex
	// ended are the repos whose default branch had a run end, to be judged
	ended map[int64]bool
	// mains has a mutex of each repo, by id, held while its default branch is
	// judged
	mains sync.Map
}

// New makes a Reader that writes with writer.
func New(st store.Store, forgeOf func(*model.Repo) (forge.Forge, error), writer *Writer) *Reader {
	return &Reader{
		store: st, forgeOf: forgeOf, writer: writer, now: time.Now,
		ended: make(map[int64]bool),
		reads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "pull_reads_total",
			Help:      "Reads of the pull requests of a repo from its forge, by outcome: ok, limited or failed.",
		}, []string{"outcome"}),
		reviews: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "pull_review_reads_total",
			Help:      "Reads of the reviews of the pull requests of a repo from its forge, by outcome: ok, limited or failed.",
		}, []string{"outcome"}),
		past: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "pull_history_reads_total",
			Help:      "Reads of the pull requests of a repo that ended from its forge, by what was read, list or reviews, and outcome: ok, limited or failed.",
		}, []string{"of", "outcome"}),
	}
}

type payload struct {
	RepoID int64 `json:"repo_id"`
}

// Register has the runner run the reads, and the Reader queue them on it;
// before Run and Changed. The registerer takes the metrics, none if nil.
func (s *Reader) Register(runner *jobs.Runner, registerer prometheus.Registerer) error {
	s.queue = runner
	if registerer != nil {
		for _, c := range []prometheus.Collector{s.reads, s.reviews, s.past} {
			if err := registerer.Register(c); err != nil {
				return err
			}
		}
	}
	if err := runner.Handle(ReviewJobKind, s.runReviews, jobs.KindOptions{
		Timeout: 2*reviewTimeout + time.Minute, AtOnce: reviewReadsAtOnce, Lease: lease, MaxRetry: retryMax,
	}); err != nil {
		return err
	}
	if err := runner.Handle(HistoryJobKind, s.runHistory, jobs.KindOptions{
		Timeout: historyTimeout + time.Minute, AtOnce: historyReadsAtOnce, Lease: lease, MaxRetry: retryMax,
	}); err != nil {
		return err
	}
	return runner.Handle(JobKind, s.run, jobs.KindOptions{
		Timeout: readTimeout + againFor + time.Minute, AtOnce: readsAtOnce, Lease: lease, MaxRetry: retryMax,
	})
}

// Run queues the reads of the repos due, and writes what the pull requests wait
// for as time passes, until ctx ends. What a server that stopped did not write is
// first.
func (s *Reader) Run(ctx context.Context) {
	var ended sync.WaitGroup
	defer ended.Wait()
	// apart: the reads and the timer of the other repos do not wait for it
	ended.Go(func() { s.runEnded(ctx) })
	s.refoldAll(ctx)
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		s.sweep()
		s.sweepReviews()
		s.sweepHistory()
		s.flip(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// sweep queues reads of the repos due, until queued wait to be run.
func (s *Reader) sweep() {
	except, limit, err := s.toQueue(JobKind)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the reads queued")
		return
	}
	if limit <= 0 {
		return
	}
	due, err := s.store.PullSyncsDue(s.now().Unix(), except, limit)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the repos to read the pull requests of")
		return
	}
	for _, repoID := range due {
		if err := s.enqueue(repoID, 0); err != nil {
			log.Error().Err(err).Int64("repo", repoID).Msg("pulls: cannot queue a read of the pull requests")
			return
		}
	}
}

// toQueue tells how many reads of the kind are to be queued for queued to wait
// to be run, and the repos that have one already.
func (s *Reader) toQueue(kind string) (except []int64, limit int, err error) {
	stored, err := s.store.JobsOfKind(kind)
	if err != nil {
		return nil, 0, err
	}
	now := s.now().UnixMilli()
	limit = queued
	except = make([]int64, 0, len(stored))
	for _, job := range stored {
		if id, err := strconv.ParseInt(job.Key, 10, 64); err == nil {
			except = append(except, id)
		}
		if job.State == model.JobPending && job.RunAt <= now {
			limit-- // not one that runs, or waits to be tried again
		}
	}
	return except, limit, nil
}

func (s *Reader) enqueue(repoID int64, delay time.Duration) error {
	_, err := s.queue.Enqueue(JobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, delay)
	return err
}

// Changed has the pull requests of a repo read at once, as after a webhook of
// the one of ask: its number, whether it told it was closed, and when it was
// updated, if it did. That one is asked for by itself, unless the list tells of
// it as open since; number 0 is for none in particular. A read on its way may be
// of before the change: it is made again. A repo whose reads fail is not read
// more often than every askRetry.
func (s *Reader) Changed(ask model.PullAsk) {
	repoID := ask.RepoID
	ask.AskedAt = s.now().Unix()
	due, err := s.store.PullSyncAsk(&ask, int64(askRetry/time.Second))
	if err == nil && due {
		err = s.enqueue(repoID, -ahead)
	}
	if err != nil {
		// read all the same once due
		log.Error().Err(err).Int64("repo", repoID).Msg("pulls: cannot queue a read of the pull requests at once")
	}
}

// Hooked takes what a webhook of the repo told of a pull request, of one with no
// Pull only that its review changed where the forge tells of reviews. One it tells
// all of is written at once, unless what is kept is newer; only what does not
// settle how it is, or fails to be written, is asked of the forge.
func (s *Reader) Hooked(repo *model.Repo, hook *forge_types.PullRequestHook) {
	ask := model.PullAsk{RepoID: repo.ID, Number: hook.Number}
	told := hook.Pull
	if told == nil && s.tellsReviews(repo) {
		s.reviewed(repo, hook.Number)
		return
	}
	if told == nil || told.State == "" {
		s.Changed(ask)
		return
	}
	if err := ofRepo(repo, told); err != nil {
		log.Warn().Err(err).Str("repo", repo.FullName).Msg("pulls: a webhook tells of a pull request of another repo")
		return
	}
	ask.Closed, ask.UpdatedAt = told.State != model.PullOpen, told.UpdatedAt
	doubtful := false
	change := merge(told, s.now())
	differs := func(row model.Pull) bool {
		row.UnlistedAt = 0 // no word of the forge
		return row.Rev != 0 && change(&row)
	}
	wrote, err := s.writer.Apply(repo, hook.Number, nil, func(row *model.Pull) bool {
		// two changes of one second: the forge tells which was the last
		doubtful = told.UpdatedAt == row.ForgeUpdatedAt && differs(*row)
		return !unproven(row, told) && change(row)
	})
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write what a webhook told of a pull request")
	}
	if err != nil || doubtful {
		s.Changed(ask)
	}
	if wrote {
		s.askReviews(repo, reviewSettle)
	}
}

// BasePushed takes a push to a branch of the repo: whether the open pull
// requests into it merge is not known any more.
func (s *Reader) BasePushed(repo *model.Repo, branch string) {
	reset, err := s.store.PullsBasePushed(repo, branch, s.now().Unix())
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write that the base of pull requests was pushed to")
	}
	if reset > 0 {
		s.writer.tell(repo.ID)
		s.askReviews(repo, mergeSettle)
	}
}

// Moved is told a repo that is of another repo of its forge now, its pull
// requests forgotten: those of that one are read at once.
func (s *Reader) Moved(repoID int64) {
	s.writer.tell(repoID)
	s.Changed(model.PullAsk{RepoID: repoID})
}

// run is the job of a repo.
func (s *Reader) run(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	// the next one is queued before this one is done
	defer s.sweep()
	start := s.now()
	for range againMax {
		again, err := s.Sync(ctx, p.RepoID)
		if err != nil || !again || s.now().Sub(start) >= againFor {
			return err
		}
	}
	return nil
}

// Sync reads the pull requests of the repo if they are due, and tells
// whether they are due again at once: asked for meanwhile, or more ended than
// one read asks for. A forge that fails is noted, not an error: the repo is
// due again later.
func (s *Reader) Sync(ctx context.Context, repoID int64) (bool, error) {
	repo, err := s.store.GetRepo(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	was, err := s.store.PullSyncGet(repoID)
	if errors.Is(err, types.ErrRecordNotExist) {
		was, err = &model.PullSync{RepoID: repoID}, nil
	}
	if err != nil {
		return false, err
	}
	began := s.now()
	if was.DueAt > began.Unix() {
		return false, nil // read since the job was queued
	}
	out, limit, err := s.refused(repo, began)
	switch {
	case err != nil:
		return false, err
	case out == nil:
		if was, err = s.store.PullSyncBegin(repo); errors.Is(err, types.ErrRecordNotExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if was.DueAt > began.Unix() {
			return false, nil // read by another meanwhile
		}
		read, err := s.read(ctx, repo, was, began)
		if err == nil {
			err = context.Cause(ctx) // stopped, the forge did not fail
		}
		if err != nil {
			return false, err
		}
		out = &read
	case was.TriedAt != 0:
		return false, nil // due still, once the forge is asked again
	}

	next, err := s.next(repo, was, out, limit, began)
	if err != nil {
		return false, err
	}
	again, err := s.store.PullSyncSave(repo, next)
	if err != nil {
		return false, err
	}
	if TroubleOf(was, began) != TroubleOf(next, began) {
		s.writer.tell(repoID)
	}
	return (again || out.more) && out.failed == nil, nil
}

// refused is the outcome of a read not made: the forge is not asked with the
// token of the owner of the repo yet. Nil when it is; one that did not answer
// is asked by this read alone.
func (s *Reader) refused(repo *model.Repo, began time.Time) (*outcome, *model.PullLimit, error) {
	limit, err := s.store.PullLimit(repo.UserID)
	if err != nil {
		return nil, nil, err
	}
	until := time.Unix(limit.Until, 0)
	if !until.After(began) {
		if limit.DownSince == 0 {
			return nil, limit, nil
		}
		until = began.Add(probeFor)
		if let, err := s.store.PullDownProbe(limit, until.Unix()); err != nil || let {
			return nil, limit, err
		}
	}
	out := &outcome{refused: until, failed: &forge_types.RateLimitError{Reset: until}}
	if limit.DownSince != 0 {
		out.failed = errNoAnswer
	}
	return out, limit, nil
}

// errNoAnswer is a forge that did not answer the read of another repo.
var errNoAnswer = errors.New("the forge does not answer")

// next tells how the reads of the repo stand after one that began then and
// went as out tells, counts and logs it, and keeps what the forge told, or did
// not, of the token of the owner; limit is what was kept.
func (s *Reader) next(repo *model.Repo, was *model.PullSync, out *outcome, limit *model.PullLimit, began time.Time) (*model.PullSync, error) {
	next := *was
	next.TriedAt = began.Unix()
	next.Calls = out.calls
	if out.listed {
		next.ListSyncedAt = began.Unix()
		if next.SeededAt == 0 {
			next.SeededAt = next.ListSyncedAt
		}
	}
	if out.closed != nil {
		out.closed.save(&next, began)
	}
	logger := log.With().Str("repo", repo.FullName).Logger()
	if limit.DownSince != 0 && out.calls > 0 && !out.down {
		if err := s.store.PullDownClear(repo.UserID); err != nil {
			return nil, err
		}
	}
	if out.failed == nil {
		s.reads.WithLabelValues("ok").Inc()
		next.Error, next.ErrorAt = "", 0
		if was.ErrorAt != 0 {
			logger.Info().Msg("pulls: the forge tells the pull requests of a repo again")
		}
		if out.more {
			next.DueAt = began.Unix()
			return &next, nil
		}
		calls, err := s.store.PullSyncCalls(repo.UserID, repo.ID)
		if err != nil {
			return nil, err
		}
		calls += max(out.calls, 1)
		every := syncEvery
		if out.hooked {
			every = syncEveryHooked
		}
		wait := min(max(every, time.Duration(calls)*callShare), syncEveryMax)
		if out.behind || out.closed.goesOn() {
			wait = min(wait, askRetry)
		}
		next.DueAt = began.Add(wait).Unix()
		return &next, nil
	}

	next.Error = errorText(out.failed)
	if was.ErrorAt == 0 {
		next.ErrorAt = began.Unix()
	}
	since := time.Unix(next.ErrorAt, 0)
	switch {
	case !out.refused.IsZero():
		// the forge was not asked: it told nothing new
		next.DueAt = out.refused.Unix()
	case errors.Is(out.failed, forge_types.ErrRateLimited):
		s.reads.WithLabelValues("limited").Inc()
		until := began.Add(limitedFor(out.failed, began)).Unix()
		if err := s.store.PullLimitSave(repo.UserID, until); err != nil {
			return nil, err
		}
		next.DueAt = until
	default:
		s.reads.WithLabelValues("failed").Inc()
		next.DueAt = began.Add(failedFor(since, began)).Unix()
		if out.down {
			down := began
			if limit.DownSince != 0 {
				down = time.Unix(limit.DownSince, 0)
			}
			if err := s.store.PullDownSave(repo.UserID, began.Unix(), began.Add(failedFor(down, began)).Unix(), down.Unix()); err != nil {
				return nil, err
			}
		}
	}
	hour := func(at time.Time) int64 { return int64(at.Sub(since) / logEvery) }
	if next.Error != was.Error || hour(began) != hour(time.Unix(was.TriedAt, 0)) {
		logger.Warn().Err(out.failed).Time("since", since).Msg("pulls: the forge does not tell the pull requests of a repo")
	}
	return &next, nil
}

// failedFor is how long after now a forge that fails since then is not asked.
func failedFor(since, now time.Time) time.Duration {
	return min(max(syncEvery, now.Sub(since)), failEveryMax)
}

// limitedFor is how long after now a forge that limits a token as err tells
// is not asked with it.
func limitedFor(err error, now time.Time) time.Duration {
	limit, ok := errors.AsType[*forge_types.RateLimitError](err)
	if !ok || limit.Reset.IsZero() {
		return syncEvery
	}
	return min(max(limit.Reset.Sub(now), syncEvery), limitedMax)
}

// unanswered tells whether err is of a call the forge did not answer: it timed
// out or the connection failed.
func unanswered(err error) bool {
	var failed net.Error // a url.Error is one
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &failed)
}

func errorText(err error) string {
	text := err.Error()
	if len(text) > maxErrorLen {
		text = text[:maxErrorLen]
	}
	return strings.ToValidUTF8(text, "")
}

// outcome is how a read of the pull requests of a repo went.
type outcome struct {
	// listed tells the open ones were read whole; failed why the forge did
	// not tell them, or of others
	listed bool
	failed error
	// refused, unless zero, is until when the forge is not asked: no read was
	// made. down tells a call was not answered at all
	refused time.Time
	down    bool
	// more tells others wait to be asked for; behind that the forge told of one
	// as it was before a webhook
	more, behind bool
	// calls are those made of the forge
	calls int64
	// hooked tells its webhooks tell what changed
	hooked bool
	// closed is how the read of those that ended went, nil when none was made
	closed *closedRead
}

// read reads the open pull requests of the repo and those no longer open or
// asked for by number; its error is the store's. A panic of the forge's
// client is a failure of the forge.
func (s *Reader) read(ctx context.Context, repo *model.Repo, was *model.PullSync, began time.Time) (out outcome, err error) {
	src := &source{repo: repo}
	defer func() {
		if r := recover(); r != nil {
			log.Error().Int64("repo", repo.ID).Interface("panic", r).Str("stack", string(debug.Stack())).
				Msg("pulls: a read of the pull requests of a repo panicked")
			out.failed = fmt.Errorf("the read of the pull requests panicked: %v", r)
		}
		out.calls = src.calls
		_, out.hooked = src.forge.(forge.PullRequestHooker)
	}()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer func() {
		// not when the whole read took too long: the forge answered so far
		out.down = src.calls > 0 && ctx.Err() == nil && unanswered(out.failed)
		cancel()
	}()

	if src.forge, err = s.forgeOf(repo); err != nil {
		return outcome{failed: err}, nil
	}
	if src.user, err = s.store.GetUser(repo.UserID); errors.Is(err, types.ErrRecordNotExist) {
		return outcome{failed: fmt.Errorf("the owner of the repo: %w", err)}, nil
	} else if err != nil {
		return out, err
	}
	src.refresh(ctx, s.store)

	// before the list: one asked for later is asked for again
	asks, err := s.store.PullAsks(repo.ID)
	if err != nil {
		return out, err
	}
	listed, ofRepo, failed := src.open(ctx)
	if errors.Is(failed, errOtherRepo) {
		return outcome{failed: failed}, nil
	}
	rows, err := s.store.PullsOpen(repo.ID)
	if err != nil {
		return out, err
	}
	r := &reading{Reader: s, writer: s.writer.during(was.Reads), src: src, now: s.now(), then: was.ListSyncedAt, open: make(map[int64]*model.Pull, len(rows))}
	missing := 0
	for _, row := range rows {
		r.open[row.Number] = row
		if _, ok := listed[row.Number]; !ok {
			missing++
		}
	}
	if !ofRepo && (len(listed) > 0 || failed == nil && missing > 0) {
		// a list must be of this repo: the forge did not tell of which it is
		if err := src.check(ctx); err != nil {
			return outcome{failed: errors.Join(failed, err)}, nil
		}
	}
	if err := r.keep(listed, began); err != nil {
		return out, err
	}
	if failed != nil {
		// the part read is kept; it tells nothing of the others
		return outcome{failed: failed}, nil
	}
	if err := s.refold(ctx, repo); err != nil {
		return out, err
	}
	out.listed = true
	r.then = max(r.then, 1)
	if out.failed, out.more, err = r.lookup(ctx, listed, asks, began); err != nil {
		return out, err
	}
	out.behind = r.behind
	if out.failed == nil && !out.more {
		if out.closed, out.failed, err = r.readClosed(ctx, was, began); err != nil {
			return out, err
		}
	}
	return out, s.reviewsAfterRead(repo, src.forge)
}

// reading is one read of a repo as it goes.
type reading struct {
	*Reader
	// writer writes as this read
	writer *Writer
	src    *source
	now    time.Time
	// then is when the last list before this one was read
	then int64
	// open are the open ones kept, by number; doubtful those listed as open
	// that ended, the list not newer, and those written while it was read
	open     map[int64]*model.Pull
	doubtful []int64
	// behind tells the forge told of one as it was before a webhook
	behind bool
}

// answers tells whether what the forge told is the answer to the ask, or is to
// be taken for it, the forge late for long.
func (r *reading) answers(ask *model.PullAsk, told *forge_types.PullRequest) bool {
	if proves(ask, told) || r.now.Sub(time.Unix(ask.AskedAt, 0)) >= askLag {
		return true
	}
	r.behind = true
	return false
}

// keep writes the pull requests listed open.
func (r *reading) keep(listed map[int64]*forge_types.PullRequest, began time.Time) error {
	for number, told := range listed {
		row := r.open[number]
		if row == nil {
			var err error
			if row, err = r.writer.find(r.src.repo.ID, number); err != nil {
				return err
			}
			if row != nil && unproven(row, told) {
				r.doubtful = append(r.doubtful, number)
				continue
			}
		}
		change, over := merge(told, r.now), false
		if _, err := r.writer.Apply(r.src.repo, number, row, func(row *model.Pull) bool {
			over = overtaken(row, told, began)
			return !over && !unproven(row, told) && change(row)
		}); err != nil {
			return err
		}
		if !over {
			continue
		}
		if _, ok := r.src.forge.(forge.PullRequestReader); ok {
			r.doubtful = append(r.doubtful, number)
		} else {
			r.Changed(model.PullAsk{RepoID: r.src.repo.ID, Number: number, UpdatedAt: told.UpdatedAt})
		}
	}
	return nil
}

// lookup asks for the pull requests the whole list left out, those asked for
// by number and the doubtful ones, and writes what the forge tells: a list may
// leave out one still open, while its pages move. It tells why the forge did
// not tell of some, which stay as they are, and whether more are left.
func (r *reading) lookup(ctx context.Context, listed map[int64]*forge_types.PullRequest, asks []*model.PullAsk, began time.Time) (failed error, more bool, err error) {
	doubtful := make(map[int64]bool, len(r.doubtful))
	for _, number := range r.doubtful {
		doubtful[number] = true
	}
	askOf := make(map[int64]*model.PullAsk, len(asks))
	var numbers []int64
	var done []*model.PullAsk
	for _, ask := range asks {
		told := listed[ask.Number]
		if told != nil && !doubtful[ask.Number] && !ask.Closed && proves(ask, told) {
			done = append(done, ask) // told by the list
			continue
		}
		askOf[ask.Number] = ask
		numbers = append(numbers, ask.Number)
	}
	var left []int64
	missing := false
	for number := range r.open {
		if _, ok := listed[number]; !ok {
			missing = true
			if askOf[number] == nil {
				left = append(left, number)
			}
		}
	}
	for _, number := range r.doubtful {
		if askOf[number] == nil {
			left = append(left, number)
		}
	}
	// others each time: none waits behind those that fail
	rand.Shuffle(len(left), func(i, j int) { left[i], left[j] = left[j], left[i] })
	numbers = append(numbers, left...)

	if _, ok := r.src.forge.(forge.PullRequestReader); !ok {
		// nothing to ask for by number
		for _, ask := range askOf {
			if told := listed[ask.Number]; told == nil || r.answers(ask, told) {
				done = append(done, ask)
			}
		}
		if err := r.store.PullAsksDone(done); err != nil || !missing {
			return nil, false, err
		}
		failed, err = r.leftOut(ctx, listed)
		return failed, false, err
	}
	waiting := numbers[min(len(numbers), lookupsAtOnce):]
	progress := false
	var gone []*model.Pull
asking:
	for i, number := range numbers[:len(numbers)-len(waiting)] {
		// a webhook of the second of the call may be what it is asked for
		asked := r.Reader.now().Add(time.Second)
		told, callErr := r.src.one(ctx, number)
		row := r.open[number]
		switch {
		case errors.Is(callErr, forge_types.ErrPullRequestNotFound):
			if row != nil {
				gone = append(gone, row)
				continue // its ask is done once it is
			}
		case callErr != nil:
			failed = fmt.Errorf("pull request %d: %w", number, callErr)
			if ask := askOf[number]; ask != nil && began.Sub(time.Unix(ask.AskedAt, 0)) > askKeep {
				done = append(done, ask)
			}
			if err := r.mark(row, false); err != nil {
				return failed, false, err
			}
			if ctx.Err() != nil || errors.Is(callErr, forge_types.ErrRateLimited) || errors.Is(callErr, errOtherRepo) || unanswered(callErr) {
				waiting = numbers[i:]
				break asking
			}
			continue
		default:
			change, over := merge(told, r.now), false
			if _, err := r.writer.Apply(r.src.repo, number, row, func(row *model.Pull) bool {
				over = overtaken(row, told, asked)
				return !over && change(row)
			}); err != nil {
				return failed, false, err
			}
			if over {
				r.Changed(model.PullAsk{RepoID: r.src.repo.ID, Number: number, UpdatedAt: told.UpdatedAt})
				continue
			}
			if told.State == model.PullOpen && listed[number] == nil {
				// open, though not listed: told of now
				if row, err = r.writer.find(r.src.repo.ID, number); err != nil {
					return failed, false, err
				}
				if err := r.mark(row, true); err != nil {
					return failed, false, err
				}
			}
			progress = progress || told.State != model.PullOpen
		}
		if ask := askOf[number]; ask != nil && (told == nil || r.answers(ask, told)) {
			done = append(done, ask)
			progress = true
		}
	}
	for _, number := range waiting {
		if err := r.mark(r.open[number], false); err != nil {
			return failed, false, err
		}
	}
	if len(gone) > 0 {
		// a forge tells a repo the user may no longer read as one without them
		if checkErr := r.src.check(ctx); checkErr != nil {
			for _, row := range gone {
				if err := r.mark(row, false); err != nil {
					return failed, false, err
				}
			}
			return errors.Join(failed, checkErr), false, r.store.PullAsksDone(done)
		}
		for _, row := range gone {
			if err := r.writer.Delete(r.src.repo, row); err != nil {
				return failed, false, err
			}
			if ask := askOf[row.Number]; ask != nil {
				done = append(done, ask)
			}
			progress = true
		}
	}
	return failed, len(waiting) > 0 && progress, r.store.PullAsksDone(done)
}

// leftOut forgets the pull requests that another list leaves out too, of a
// forge that does not tell of one by itself: they are not open.
func (r *reading) leftOut(ctx context.Context, listed map[int64]*forge_types.PullRequest) (failed, err error) {
	again, _, failed := r.src.open(ctx)
	for number, row := range r.open {
		if _, ok := listed[number]; ok {
			continue
		}
		_, open := again[number]
		switch {
		case failed != nil:
			err = r.mark(row, false)
		case open:
			err = r.mark(row, true)
		default:
			err = r.writer.Delete(r.src.repo, row)
		}
		if err != nil {
			return failed, err
		}
	}
	return failed, nil
}

// mark notes that the list left the row out: told open by itself just now, or
// last by the list before.
func (r *reading) mark(row *model.Pull, told bool) error {
	if row == nil {
		return nil
	}
	then := r.then
	if told {
		then = r.now.Unix()
	}
	_, err := r.writer.Apply(r.src.repo, row.Number, nil, unlisted(then, told))
	return err
}

// errOtherRepo is a forge that tells of another repo by the name of the repo.
var errOtherRepo = errors.New("the name of the repo is another's on the forge now")

// source is the forge of a repo, asked as the user of the repo.
type source struct {
	forge forge.Forge
	user  *model.User
	repo  *model.Repo
	calls int64
}

// refresh renews the token of the user if it is to end.
func (src *source) refresh(ctx context.Context, st store.Store) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	forge.Refresh(ctx, src.forge, st, src.user)
}

// open reads the open pull requests by number, page by page: until the forge
// tells there are no more, or a page tells none new, as a forge may give fewer
// to a page than asked. When a page fails those before it are told with the
// error. With ofRepo the forge told that each is of the repo; one of another is
// errOtherRepo. A forge that cannot list them lists none.
func (src *source) open(ctx context.Context) (all map[int64]*forge_types.PullRequest, ofRepo bool, err error) {
	all = make(map[int64]*forge_types.PullRequest)
	ofRepo = true
	for page := 1; ; page++ {
		pulls, more, err := src.page(ctx, page)
		if errors.Is(err, forge_types.ErrNotImplemented) {
			return all, true, nil
		}
		if err != nil {
			return all, ofRepo && len(all) > 0, err
		}
		known := len(all)
		for _, pr := range pulls {
			number, err := numberOf(&pr.PullRequest)
			if err != nil {
				return all, ofRepo && len(all) > 0, err
			}
			if err := src.ofRepo(pr); err != nil {
				return nil, false, err
			}
			ofRepo = ofRepo && pr.BaseRepoID.IsValid() && src.repo.ForgeRemoteID.IsValid()
			all[number] = pr
		}
		if !more || len(all) == known {
			return all, ofRepo && len(all) > 0, nil
		}
	}
}

// page asks for a page of the open pull requests, and whether another may
// follow.
func (src *source) page(ctx context.Context, page int) ([]*forge_types.PullRequest, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	src.calls++
	opts := &model.ListOptions{Page: page, PerPage: pullsPerPage}
	if lister, ok := src.forge.(forge.PullRequestLister); ok {
		return lister.PullRequestPage(ctx, src.user, src.repo, opts)
	}
	pulls, err := src.forge.PullRequests(ctx, src.user, src.repo, opts)
	if err != nil {
		return nil, false, err
	}
	told := make([]*forge_types.PullRequest, len(pulls))
	for i, pr := range pulls {
		told[i] = &forge_types.PullRequest{PullRequest: *pr, State: model.PullOpen, Partial: true}
	}
	return told, true, nil
}

// one asks for the pull request with the number.
func (src *source) one(ctx context.Context, number int64) (*forge_types.PullRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	src.calls++
	reader, _ := src.forge.(forge.PullRequestReader)
	told, err := reader.PullRequest(ctx, src.user, src.repo, number)
	if err != nil {
		return nil, err
	}
	n, err := numberOf(&told.PullRequest)
	if err != nil {
		return nil, err
	}
	if err := src.ofRepo(told); err != nil {
		return nil, err
	}
	switch told.State {
	case model.PullOpen, model.PullClosed, model.PullMerged:
	default:
		n = 0
	}
	if n != number {
		return nil, fmt.Errorf("the forge tells of %q, state %q", told.Index, told.State)
	}
	return told, nil
}

// ofRepo is errOtherRepo of a pull request of another repo of the forge.
func (src *source) ofRepo(pr *forge_types.PullRequest) error { return ofRepo(src.repo, pr) }

func ofRepo(repo *model.Repo, pr *forge_types.PullRequest) error {
	if id := repo.ForgeRemoteID; id.IsValid() && pr.BaseRepoID.IsValid() && pr.BaseRepoID != id {
		return fmt.Errorf("%w: %s, not %s", errOtherRepo, pr.BaseRepoID, id)
	}
	return nil
}

// check asks what repo the name of the repo leads to: an error unless it is
// the repo, and the user may read it.
func (src *source) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	src.calls++
	found, err := src.forge.Repo(ctx, src.user, "", src.repo.Owner, src.repo.Name)
	if err != nil {
		return fmt.Errorf("the repo of the pull requests: %w", err)
	}
	if id := src.repo.ForgeRemoteID; id.IsValid() && found.ForgeRemoteID.IsValid() && found.ForgeRemoteID != id {
		return fmt.Errorf("%w: %s, not %s", errOtherRepo, found.ForgeRemoteID, id)
	}
	return nil
}

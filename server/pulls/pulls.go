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

// Package pulls keeps the pull requests of the repos in the store as their
// forges tell them: the open ones of each active repo are read whole at
// first, then again and again, and at once after a webhook of one. A pull
// request no longer listed open, or that a webhook told of, is asked for by
// its number, and kept as merged or closed once the forge tells so; a forge
// that does not answer changes none.
//
// The calls with one token are the calls of one owner: the forge limits them
// together, so the repos of an owner share a pace, and none is read while the
// forge takes no more.
package pulls

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime/debug"
	"strconv"
	"strings"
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
	// callShare for each call the reads of all repos of its owner take if that
	// is longer, syncEveryMax at most.
	syncEvery    = time.Minute
	callShare    = 3 * time.Second
	syncEveryMax = 10 * time.Minute
	// A forge that does not answer is asked again after syncEvery, less and
	// less often the longer it does not: every failEveryMax at the least, or
	// askRetry after the last try once a webhook came. One that limits the
	// token of an owner is not asked with it before it said, for limitedMax at
	// most, whatever comes.
	failEveryMax = 5 * time.Minute
	askRetry     = 30 * time.Second
	limitedMax   = time.Hour

	// A server reads readsAtOnce repos at once, and leaves its other workers
	// to other jobs. At most queued reads are queued or run of all servers, so
	// that one a webhook asks for never waits long: the next is queued as one
	// ends, and every sweepEvery.
	readsAtOnce = 2
	queued      = 2 * readsAtOnce
	sweepEvery  = 5 * time.Second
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
	now     func() time.Time
}

// New makes a Reader that tells changed the repos whose pull requests, or
// whose trouble, changed; nobody if nil.
func New(st store.Store, forgeOf func(*model.Repo) (forge.Forge, error), changed func(repoID int64)) *Reader {
	return &Reader{
		store: st, forgeOf: forgeOf, writer: NewWriter(st, changed), now: time.Now,
		reads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "woodpecker",
			Name:      "pull_reads_total",
			Help:      "Reads of the pull requests of a repo from its forge, by outcome: ok, limited or failed.",
		}, []string{"outcome"}),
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
		if err := registerer.Register(s.reads); err != nil {
			return err
		}
	}
	return runner.Handle(JobKind, s.run, jobs.KindOptions{Timeout: readTimeout + againFor + time.Minute, AtOnce: readsAtOnce})
}

// Run queues the reads of the repos due, until ctx ends.
func (s *Reader) Run(ctx context.Context) {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		s.sweep(queued)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// sweep queues reads of the repos due, until limit are queued or run.
func (s *Reader) sweep(limit int) {
	stored, err := s.store.JobsOfKind(JobKind)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the reads queued")
		return
	}
	now := s.now()
	except := make([]int64, 0, len(stored))
	for _, job := range stored {
		if id, err := strconv.ParseInt(job.Key, 10, 64); err == nil {
			except = append(except, id)
		}
		if job.State == model.JobRunning || job.RunAt <= now.UnixMilli() {
			limit-- // not one that waits to be tried again
		}
	}
	if limit <= 0 {
		return
	}
	due, err := s.store.PullSyncsDue(now.Unix(), except, limit)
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

func (s *Reader) enqueue(repoID int64, delay time.Duration) error {
	_, err := s.queue.Enqueue(JobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, delay)
	return err
}

// Changed has the pull requests of the repo read at once, as after a webhook
// of the one with the number, asked for by itself unless it is listed open; 0
// for none in particular. A read on its way may be of before the change: it is
// made again. A repo whose reads fail is not read more often than every
// askRetry.
func (s *Reader) Changed(repoID, number int64) {
	due, err := s.store.PullSyncAsk(repoID, number, s.now().Unix(), int64(askRetry/time.Second))
	if err == nil && due {
		err = s.enqueue(repoID, -ahead)
	}
	if err != nil {
		// read all the same once due
		log.Error().Err(err).Int64("repo", repoID).Msg("pulls: cannot queue a read of the pull requests at once")
	}
}

// Moved is told a repo that is of another repo of its forge now, its pull
// requests forgotten: those of that one are read at once.
func (s *Reader) Moved(repoID int64) {
	s.writer.tell(repoID)
	s.Changed(repoID, 0)
}

// run is the job of a repo.
func (s *Reader) run(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	// the next one is queued before this one is done
	defer s.sweep(queued + 1)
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
	was, err := s.syncOf(repo)
	if err != nil {
		return false, err
	}
	began := s.now()
	if was.DueAt > began.Unix() {
		return false, nil // read since the job was queued
	}
	until, err := s.store.PullLimit(repo.UserID)
	if err != nil {
		return false, err
	}
	var out outcome
	if limited := until > began.Unix(); !limited {
		if out, err = s.read(ctx, repo, was, began); err == nil {
			err = ctx.Err() // stopped, the forge did not fail
		}
		if err != nil {
			return false, err
		}
	} else if was.TriedAt != 0 {
		return false, nil // due still, once the forge takes calls again
	} else {
		out.failed = &forge_types.RateLimitError{Reset: time.Unix(until, 0)}
	}

	next, err := s.next(repo, was, &out, began)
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

// next tells how the reads of the repo stand after one that began then and
// went as out tells, counts and logs it, and keeps the limit of the forge.
func (s *Reader) next(repo *model.Repo, was *model.PullSync, out *outcome, began time.Time) (*model.PullSync, error) {
	next := *was
	next.TriedAt = began.Unix()
	next.Calls = out.calls
	if out.listed {
		next.ListSyncedAt = began.Unix()
		if next.SeededAt == 0 {
			next.SeededAt = next.ListSyncedAt
		}
	}
	logger := log.With().Str("repo", repo.FullName).Logger()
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
		next.DueAt = began.Add(min(max(syncEvery, time.Duration(calls)*callShare), syncEveryMax)).Unix()
		return &next, nil
	}

	next.Error = errorText(out.failed)
	if was.ErrorAt == 0 {
		next.ErrorAt = began.Unix()
	}
	since := time.Unix(next.ErrorAt, 0)
	kind := "failed"
	if errors.Is(out.failed, forge_types.ErrRateLimited) {
		kind = "limited"
		until := began.Add(limitedFor(out.failed, began))
		if err := s.store.PullLimitSave(repo.UserID, until.Unix()); err != nil {
			return nil, err
		}
		next.DueAt = until.Unix()
	} else {
		next.DueAt = began.Add(min(max(syncEvery, began.Sub(since)), failEveryMax)).Unix()
	}
	s.reads.WithLabelValues(kind).Inc()
	hour := func(at time.Time) int64 { return int64(at.Sub(since) / logEvery) }
	if next.Error != was.Error || hour(began) != hour(time.Unix(was.TriedAt, 0)) {
		logger.Warn().Err(out.failed).Time("since", since).Msg("pulls: the forge does not tell the pull requests of a repo")
	}
	return &next, nil
}

// syncOf is how the reads of the repo went, stored now if none was made, for
// what is asked for meanwhile to be counted.
func (s *Reader) syncOf(repo *model.Repo) (*model.PullSync, error) {
	sync, err := s.store.PullSyncGet(repo.ID)
	if !errors.Is(err, types.ErrRecordNotExist) {
		return sync, err
	}
	sync = &model.PullSync{RepoID: repo.ID}
	_, err = s.store.PullSyncSave(repo, sync)
	return sync, err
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
	// more tells others wait to be asked for
	more bool
	// calls are those made of the forge
	calls int64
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
	}()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	if src.forge, err = s.forgeOf(repo); err != nil {
		return outcome{failed: err}, nil
	}
	if src.user, err = s.store.GetUser(repo.UserID); errors.Is(err, types.ErrRecordNotExist) {
		return outcome{failed: fmt.Errorf("the owner of the repo: %w", err)}, nil
	} else if err != nil {
		return out, err
	}
	forge.Refresh(ctx, src.forge, s.store, src.user)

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
	r := &reading{Reader: s, src: src, now: s.now(), then: was.ListSyncedAt, open: make(map[int64]*model.Pull, len(rows))}
	missing := 0
	for _, row := range rows {
		r.open[row.Number] = row
		if _, ok := listed[row.Number]; !ok {
			missing++
		}
	}
	if !ofRepo && (failed != nil && len(listed) > 0 || failed == nil && missing > 0) {
		// the list ends some, or is a part only: it must be of this repo
		if err := src.check(ctx); err != nil {
			return outcome{failed: errors.Join(failed, err)}, nil
		}
	}
	if err := r.keep(listed); err != nil {
		return out, err
	}
	if failed != nil {
		// the part read is kept; it tells nothing of the others
		return outcome{failed: failed}, nil
	}
	out.listed = true
	r.then = max(r.then, 1)
	out.failed, out.more, err = r.lookup(ctx, listed, asks, began)
	return out, err
}

// reading is one read of a repo as it goes.
type reading struct {
	*Reader
	src *source
	now time.Time
	// then is when the last list before this one was read
	then int64
	// open are the open ones kept, by number; doubtful those listed as open
	// that ended, the list not newer
	open     map[int64]*model.Pull
	doubtful []int64
}

// keep writes the pull requests listed open.
func (r *reading) keep(listed map[int64]*forge_types.PullRequest) error {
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
		change := merge(told, r.now)
		if _, err := r.writer.Apply(r.src.repo, number, row, func(row *model.Pull) bool {
			return !unproven(row, told) && change(row)
		}); err != nil {
			return err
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
		if _, ok := listed[ask.Number]; ok && !doubtful[ask.Number] {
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
		if err := r.store.PullAsksDone(asks); err != nil || !missing {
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
			if ctx.Err() != nil || errors.Is(callErr, forge_types.ErrRateLimited) || errors.Is(callErr, errOtherRepo) {
				waiting = numbers[i:]
				break asking
			}
			continue
		default:
			if _, err := r.writer.Apply(r.src.repo, number, row, merge(told, r.now)); err != nil {
				return failed, false, err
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
		if ask := askOf[number]; ask != nil {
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
			if err := r.writer.Delete(row); err != nil {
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
			err = r.writer.Delete(row)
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
func (src *source) ofRepo(pr *forge_types.PullRequest) error {
	if id := src.repo.ForgeRemoteID; id.IsValid() && pr.BaseRepoID.IsValid() && pr.BaseRepoID != id {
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

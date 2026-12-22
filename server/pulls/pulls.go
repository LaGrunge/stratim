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
// request no longer listed open is asked for, and kept as merged or closed
// once the forge tells so; a forge that does not answer changes none.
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
	// syncShare for each active repo if that is longer, syncEveryMax at most:
	// the repos of one owner share the calls the forge allows their token.
	syncEvery    = time.Minute
	syncShare    = 6 * time.Second
	syncEveryMax = 10 * time.Minute
	// A forge that does not answer is asked again after syncEvery, less and
	// less often the longer it does not: every failEveryMax at the least. One
	// that limits its token is not asked before it said, for limitedMax at
	// most.
	failEveryMax = 5 * time.Minute
	limitedMax   = time.Hour

	// The repos due are looked for every sweepEvery, sweepRepos of them;
	// sweepJobs jobs are queued at once.
	sweepEvery = 5 * time.Second
	sweepRepos = 500
	sweepJobs  = 10

	// At most syncsAtOnce repos are read at once: a slow forge must not take
	// the workers of every other kind of job.
	syncsAtOnce = 2
	// One read of the forge of a repo takes readTimeout at most.
	readTimeout = 40 * time.Second
	// A repo asked for while it is read is read again at once, passes times
	// at most; then by the next sweep.
	passes = 3
	// One page asks for pullsPerPage pull requests; a forge may give fewer,
	// up to its own page size.
	pullsPerPage = 100
	// At most endsAtOnce pull requests no longer listed are asked for in one
	// read, the others in the next.
	endsAtOnce = 20

	// The longest error kept of a read.
	maxErrorLen = 1000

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
	case now.Sub(time.Unix(sync.ListSyncedAt, 0)) >= StaleAfter:
		return Stale
	}
	return ""
}

// Reader reads the pull requests of the repos from their forges into the
// store, as jobs: one read of a repo at a time, whichever server runs it.
type Reader struct {
	store   store.Store
	forgeOf func(*model.Repo) (forge.Forge, error)
	// changed is told the repos whose pull requests, or trouble, changed
	changed func(repoID int64)
	queue   jobs.Enqueuer
	slots   chan struct{}
	now     func() time.Time
}

// New makes a Reader that tells changed the repos whose pull requests
// changed.
func New(st store.Store, forgeOf func(*model.Repo) (forge.Forge, error), changed func(repoID int64)) *Reader {
	return &Reader{store: st, forgeOf: forgeOf, changed: changed, slots: make(chan struct{}, syncsAtOnce), now: time.Now}
}

type payload struct {
	RepoID int64 `json:"repo_id"`
}

// Register has the runner run the reads, and the Reader queue them on it;
// before Run and Changed.
func (s *Reader) Register(runner *jobs.Runner) error {
	s.queue = runner
	return runner.Handle(JobKind, s.run, jobs.KindOptions{Timeout: passes * readTimeout})
}

// Run queues the reads of the repos due, until ctx ends.
func (s *Reader) Run(ctx context.Context) {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		s.sweep()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// sweep queues reads of the repos due that have none queued.
func (s *Reader) sweep() {
	due, err := s.store.PullSyncsDue(s.now().Unix(), sweepRepos)
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the repos to read the pull requests of")
		return
	}
	queued := 0
	for _, repoID := range due {
		created, err := s.enqueue(repoID)
		if err != nil {
			log.Error().Err(err).Int64("repo", repoID).Msg("pulls: cannot queue a read of the pull requests")
			return
		}
		if created {
			queued++
		}
		if queued == sweepJobs {
			return
		}
	}
}

func (s *Reader) enqueue(repoID int64) (bool, error) {
	return s.queue.Enqueue(JobKind, strconv.FormatInt(repoID, 10), payload{RepoID: repoID}, 0)
}

// Changed has the pull requests of the repo read at once, as after a webhook
// of one. A read on its way may be of before the change: it is made again.
func (s *Reader) Changed(repoID int64) {
	err := s.store.PullSyncAsk(repoID)
	if err == nil {
		_, err = s.enqueue(repoID)
	}
	if err != nil {
		// read all the same once due
		log.Error().Err(err).Int64("repo", repoID).Msg("pulls: cannot queue a read of the pull requests at once")
	}
}

// errBusy puts a job back while others read.
var errBusy = errors.New("other repos are read")

// run is the job of a repo.
func (s *Reader) run(ctx context.Context, job jobs.Job) error {
	var p payload
	if err := job.Decode(&p); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return jobs.NotYet(errBusy)
	}
	for range passes {
		again, err := s.Sync(ctx, p.RepoID)
		if err != nil || !again {
			return err
		}
	}
	return nil
}

// Sync reads the pull requests of the repo if they are due, and tells
// whether they were asked to be read again meanwhile. A forge that fails is
// noted, not an error: the repo is due again later.
func (s *Reader) Sync(ctx context.Context, repoID int64) (bool, error) {
	repo, err := s.store.GetRepo(repoID)
	if errors.Is(err, types.ErrRecordNotExist) || err == nil && !repo.IsActive {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	was, err := s.syncOf(repoID)
	if err != nil {
		return false, err
	}
	began := s.now()
	if was.DueAt > began.Unix() {
		return false, nil // read since the job was queued
	}
	read, err := s.read(ctx, repo)
	if err == nil {
		err = ctx.Err() // stopped, the forge did not fail
	}
	if err != nil {
		if read.changed {
			s.tell(repoID)
		}
		return false, err
	}

	next := *was
	if read.listed {
		next.ListSyncedAt = began.Unix()
		if next.SeededAt == 0 {
			next.SeededAt = next.ListSyncedAt
		}
	}
	if read.failed == nil {
		next.Error, next.ErrorAt = "", 0
		if was.Error != "" {
			log.Info().Str("repo", repo.FullName).Msg("pulls: the forge tells the pull requests of a repo again")
		}
		active, err := s.store.GetRepoCount()
		if err != nil {
			return false, err
		}
		next.DueAt = began.Add(min(max(syncEvery, time.Duration(active)*syncShare), syncEveryMax)).Unix()
	} else {
		next.Error = errorText(read.failed)
		if was.Error == "" {
			next.ErrorAt = began.Unix()
			log.Warn().Err(read.failed).Str("repo", repo.FullName).Msg("pulls: the forge does not tell the pull requests of a repo")
		}
		next.DueAt = began.Add(retryAfter(read.failed, began, time.Unix(next.ErrorAt, 0))).Unix()
	}
	again, err := s.store.PullSyncSave(&next)
	if err != nil {
		return false, err
	}
	if read.changed || TroubleOf(was, began) != TroubleOf(&next, began) {
		s.tell(repoID)
	}
	return again, nil
}

func (s *Reader) tell(repoID int64) {
	if s.changed != nil {
		s.changed(repoID)
	}
}

// syncOf is how the reads of the repo went, stored now if none was made.
func (s *Reader) syncOf(repoID int64) (*model.PullSync, error) {
	sync, err := s.store.PullSyncGet(repoID)
	if !errors.Is(err, types.ErrRecordNotExist) {
		return sync, err
	}
	sync = &model.PullSync{RepoID: repoID}
	_, err = s.store.PullSyncSave(sync)
	return sync, err
}

// retryAfter is the wait, at now, before a forge that failed with err, as it
// does since, is asked again.
func retryAfter(err error, now, since time.Time) time.Duration {
	wait := min(max(syncEvery, now.Sub(since)), failEveryMax)
	if limit, ok := errors.AsType[*forge_types.RateLimitError](err); ok && !limit.Reset.IsZero() {
		wait = max(wait, min(limit.Reset.Sub(now), limitedMax))
	}
	return wait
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
	// not tell them, or how others ended
	listed bool
	failed error
	// changed tells a row was written
	changed bool
}

// read reads the open pull requests of the repo and how those no longer open
// ended; its error is the store's. A panic of the forge's client is a
// failure of the forge.
func (s *Reader) read(ctx context.Context, repo *model.Repo) (out outcome, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Error().Int64("repo", repo.ID).Interface("panic", r).Str("stack", string(debug.Stack())).
				Msg("pulls: a read of the pull requests of a repo panicked")
			out.failed = fmt.Errorf("the read of the pull requests panicked: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	src, err := s.sourceOf(ctx, repo)
	if err != nil {
		return outcome{failed: err}, nil
	}
	listed, err := src.open(ctx)
	if err != nil {
		return outcome{failed: err}, nil
	}

	rows, err := s.store.PullsOpen(repo.ID)
	if err != nil {
		return out, err
	}
	now := s.now()
	byNumber := make(map[int64]*model.Pull, len(rows))
	for _, row := range rows {
		byNumber[row.Number] = row
	}
	for number, pr := range listed {
		changed, err := Apply(s.store, repo.ID, byNumber[number], &forge_types.PullRequest{PullRequest: *pr, State: model.PullOpen}, now)
		out.changed = out.changed || changed
		if err != nil {
			return out, err
		}
		delete(byNumber, number)
	}
	out.listed = true
	if len(byNumber) == 0 {
		return out, nil
	}
	missing := make([]*model.Pull, 0, len(byNumber))
	for _, row := range byNumber {
		missing = append(missing, row)
	}
	ended, failed, err := s.end(ctx, src, missing)
	out.changed, out.failed = out.changed || ended, failed
	return out, err
}

// end writes how the pull requests missing among the open ones ended, as the
// forge tells of each: a list may leave out one still open, while its pages
// move. It tells whether it wrote any, and why the forge did not tell of
// some, which stay open.
func (s *Reader) end(ctx context.Context, src *source, missing []*model.Pull) (changed bool, failed, err error) {
	var gone []*model.Pull
	reader, ok := src.forge.(forge.PullRequestReader)
	if ok {
		if len(missing) > endsAtOnce {
			// others each time: none waits behind those that fail
			rand.Shuffle(len(missing), func(i, j int) { missing[i], missing[j] = missing[j], missing[i] })
			missing = missing[:endsAtOnce]
		}
		for _, row := range missing {
			told, err := reader.PullRequest(ctx, src.user, src.repo, row.Number)
			if errors.Is(err, forge_types.ErrPullRequestNotFound) {
				gone = append(gone, row)
				continue
			}
			if err != nil {
				failed = fmt.Errorf("pull request %d: %w", row.Number, err)
				if ctx.Err() != nil || errors.Is(err, forge_types.ErrRateLimited) {
					return changed, failed, nil
				}
				continue
			}
			if number, err := numberOf(&told.PullRequest); err != nil || number != row.Number || told.State == "" {
				failed = fmt.Errorf("pull request %d: the forge tells of %q, state %q", row.Number, told.Index, told.State)
				continue
			}
			wrote, err := Apply(s.store, src.repo.ID, row, told, s.now())
			changed = changed || wrote
			if err != nil {
				return changed, failed, err
			}
		}
	} else {
		// the forge does not tell how one ended: those another list leaves
		// out too are not open
		again, err := src.open(ctx)
		if err != nil {
			return changed, err, nil
		}
		for _, row := range missing {
			if _, open := again[row.Number]; !open {
				gone = append(gone, row)
			}
		}
	}
	if len(gone) == 0 {
		return changed, failed, nil
	}
	// a forge tells a repo the user may no longer read as one without them
	if _, err := src.forge.Repo(ctx, src.user, src.repo.ForgeRemoteID, src.repo.Owner, src.repo.Name); err != nil {
		return changed, fmt.Errorf("the repo of pull requests not found: %w", err), nil
	}
	for _, row := range gone {
		deleted, err := s.store.PullDelete(row)
		changed = changed || deleted
		if err != nil {
			return changed, failed, err
		}
	}
	return changed, failed, nil
}

// source is the forge of a repo, asked as the user of the repo.
type source struct {
	forge forge.Forge
	user  *model.User
	repo  *model.Repo
}

func (s *Reader) sourceOf(ctx context.Context, repo *model.Repo) (*source, error) {
	f, err := s.forgeOf(repo)
	if err != nil {
		return nil, err
	}
	user, err := s.store.GetUser(repo.UserID)
	if err != nil {
		return nil, fmt.Errorf("the owner of the repo: %w", err)
	}
	forge.Refresh(ctx, f, s.store, user)
	return &source{forge: f, user: user, repo: repo}, nil
}

// open reads the open pull requests by number, page by page until one tells
// none new: a forge may give fewer to a page than asked. A forge that cannot
// list them lists none.
func (src *source) open(ctx context.Context) (map[int64]*model.PullRequest, error) {
	all := make(map[int64]*model.PullRequest)
	for page := 1; ; page++ {
		pulls, err := src.forge.PullRequests(ctx, src.user, src.repo, &model.ListOptions{Page: page, PerPage: pullsPerPage})
		if errors.Is(err, forge_types.ErrNotImplemented) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		known := len(all)
		for _, pr := range pulls {
			number, err := numberOf(pr)
			if err != nil {
				return nil, err
			}
			all[number] = pr
		}
		if len(all) == known {
			return all, nil
		}
	}
}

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

package view

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// NoPipelineAfter is how long after a commit was first asked for a wait
// for its pipelines answers that none came: CI was skipped for it, or its
// webhook was lost.
var NoPipelineAfter = 10 * time.Minute

const (
	// MaxCommitPipelines is how many pipelines of a commit a wait waits for
	// at most, the newest.
	MaxCommitPipelines = 20
	// ReasonNoPipeline is a wait for the pipelines of a commit that has none
	// NoPipelineAfter after it was first asked for.
	ReasonNoPipeline = "no_pipeline"
	// At most maxCommitAsks commits asked for are remembered, each for
	// commitAskTTL at most.
	maxCommitAsks = 4096
	commitAskTTL  = time.Hour
	// A wait remembers at most maxOtherPipelines pipelines of other commits.
	maxOtherPipelines = 1024
)

var fullCommitPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// FullCommit is the whole sha of a commit, in lower case: 40 or 64 hex
// digits, else an Invalid error.
func FullCommit(commit string) (string, error) {
	if !fullCommitPattern.MatchString(commit) {
		return "", InvalidError("commit: pass the full sha, 40 or 64 hex digits, as git rev-parse HEAD prints it; not a short one")
	}
	return strings.ToLower(commit), nil
}

// CommitWaitResult is the answer of a wait for the pipelines of a commit:
// done when every one of them ended, or when one met the condition, or when
// it can be met by none; else the timeout passed first or the server stops.
type CommitWaitResult struct {
	V int `json:"v"`
	// Done tells the wait is over. A wait not done may be asked again.
	Done bool `json:"done"`
	// Met tells the condition is met: of until=finished, every pipeline
	// ended; else one met it, the one of MetBy.
	Met bool `json:"met"`
	// Reason is why the wait ended: of one done, what met the condition or
	// made it impossible, or no_pipeline of a commit that had none
	// NoPipelineAfter after it was first asked for; of one not done, timeout
	// or server_stopping.
	Reason string `json:"reason"`
	// Until is the condition waited for.
	Until  string `json:"until"`
	Repo   string `json:"repo"`
	Commit string `json:"commit"`
	// Status is, once every pipeline ended, the status that matters most of
	// theirs (error, failure, timeout, killed, canceled, declined, success,
	// skipped), but for those superseded_by another.
	Status string `json:"status,omitempty"`
	// MetBy is the id of the pipeline that met a condition other than
	// finished.
	MetBy int64 `json:"met_by,omitempty"`
	// NoPipelineAfterS is how many seconds after the commit was first asked
	// for a wait answers that none came.
	NoPipelineAfterS int64 `json:"no_pipeline_after_s"`
	// Pipelines are the pipelines of the commit, oldest first, each as a
	// wait for it alone tells it; the reason of one not done is the wait's,
	// none when the wait is done.
	Pipelines []WaitResult `json:"pipelines"`
	// Event is the event after which the wait ended; none when the
	// condition was so already.
	Event *events.Event `json:"event,omitempty"`
} //	@name	CommitWaitResult

// CommitWaitOutcome is how a wait for the pipelines of a commit ended.
type CommitWaitOutcome struct {
	// Result is the answer, unless the client is gone.
	Result *CommitWaitResult
	// Trigger is the event after which the pipelines were read last, if
	// any: delivered once the result is.
	Trigger *events.Record
	// ClientGone is set when the context ended first: nothing is answered.
	ClientGone bool
}

// commitState is how one pipeline of a commit stands for its wait.
type commitState struct {
	id      int64
	status  model.StatusValue
	outcome events.Outcome
	// by is the restart to go on with, if restarts ran all of it again that did
	// not pass: that one tells how it went.
	by int64
}

// unlisted tells whether a restart to go on with is not among the pipelines.
func unlisted(states []commitState) bool {
	return slices.ContainsFunc(states, func(st commitState) bool { return st.by != 0 && !listed(states, st.by) })
}

func listed(states []commitState, id int64) bool {
	return slices.ContainsFunc(states, func(st commitState) bool { return st.id == id })
}

// decideCommit is the outcome of a wait for the pipelines of a commit in
// the states given, oldest first: of until=finished done once every one
// ended; else done once one met the condition, or every one can no longer.
// Status is the status that matters most once every one ended; metBy the
// pipeline that met a condition other than finished. One whose restart is among
// them counts for neither; one whose restart is not, as it was made since they
// were listed, has not ended.
func decideCommit(until events.Until, states []commitState) (outcome events.Outcome, status model.StatusValue, metBy int64) {
	if len(states) == 0 {
		return events.Outcome{}, "", 0
	}
	if unlisted(states) {
		return events.Outcome{}, "", 0
	}
	states = slices.DeleteFunc(slices.Clone(states), func(st commitState) bool { return st.by != 0 })
	ended, done := true, true
	rank := events.StatusRank("")
	var met, notMet *commitState
	for i := range states {
		st := &states[i]
		if !st.status.IsDone() {
			ended = false
		} else if r := events.StatusRank(st.status); r < rank {
			rank, status = r, st.status
		}
		switch {
		case !st.outcome.Done:
			done = false
		case st.outcome.Met && met == nil:
			met = st
		case !st.outcome.Met && notMet == nil:
			notMet = st
		}
	}
	if !ended {
		status = ""
	}
	switch {
	case until.Kind == events.UntilFinished:
		if ended {
			return events.Outcome{Done: true, Met: true, Reason: events.ReasonPipelineFinished}, status, 0
		}
		return events.Outcome{}, "", 0
	case met != nil:
		return met.outcome, status, met.id
	case done && ended:
		return events.Outcome{Done: true, Reason: events.ReasonPipelineFinished}, status, 0
	case done:
		return notMet.outcome, status, 0
	}
	return events.Outcome{}, "", 0
}

// Decide sets the verdict of the result from its pipelines, each as a wait
// for it alone tells it: Done, Met, Reason, Status and MetBy. A result not
// done keeps its Reason.
func (r *CommitWaitResult) Decide(until events.Until) {
	states := make([]commitState, 0, len(r.Pipelines))
	for _, p := range r.Pipelines {
		states = append(states, commitState{
			id: p.Pipeline.ID, status: model.StatusValue(p.Pipeline.Status), by: p.Pipeline.SupersededByID,
			outcome: events.Outcome{Done: p.Done, Met: p.Met, Reason: p.Reason, StepStatus: model.StatusValue(p.StepStatus)},
		})
	}
	outcome, status, metBy := decideCommit(until, states)
	r.Done, r.Met, r.Status, r.MetBy = outcome.Done, outcome.Met, string(status), metBy
	if outcome.Done {
		r.Reason = outcome.Reason
	}
}

// commitAsks remember when a commit was first asked for, in memory: a
// restart forgets them, and a commit asked for again starts anew.
type commitAsks struct {
	mu    sync.Mutex
	first map[commitKey]time.Time
	// order are the keys of first, the oldest first.
	order []commitKey
}

type commitKey struct {
	repoID int64
	commit string
}

// firstAsked is when the commit of the repo was first asked for, now if
// never; the oldest are forgotten, beyond maxCommitAsks or commitAskTTL.
func (c *commitAsks) firstAsked(repoID int64, commit string, now time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.first == nil {
		c.first = make(map[commitKey]time.Time)
	}
	key := commitKey{repoID: repoID, commit: commit}
	for len(c.order) > 0 {
		oldest := c.order[0]
		if len(c.order) < maxCommitAsks && now.Sub(c.first[oldest]) < commitAskTTL {
			break
		}
		delete(c.first, oldest)
		c.order = c.order[1:]
	}
	if at, ok := c.first[key]; ok {
		return at
	}
	c.first[key] = now
	c.order = append(c.order, key)
	return now
}

// commitTypes are the types of the events a wait for the pipelines of a
// commit is woken by: a pipeline of the repo that appears, and what may
// change the condition.
var commitTypes = []events.Type{events.PipelineCreated, events.PipelineBlocked, events.PipelineApproved, events.PipelineStarted, events.PipelineFinished}

// commitWaiter is one wait for the pipelines of a commit.
type commitWaiter struct {
	s       *Service
	access  *Access
	repo    *model.Repo
	commit  string
	until   events.Until
	waiters []*waiter
	// others are pipelines of the repo of other commits, seen while it waits.
	others map[int64]struct{}
}

// WaitCommit waits until the pipelines of a commit of a repo the user may
// read ended, or one of them met the condition, at most the timeout, and no
// longer than the bot token of the access is active. A pipeline of the
// commit that appears while it waits joins the wait. The commit is a full
// sha; a repo the user may not read is not found, whatever the commit.
func (s *Service) WaitCommit(ctx context.Context, a *Access, repoRef, commit string, o WaitOptions) (*CommitWaitOutcome, error) {
	if s.Hub == nil {
		return nil, ErrNoEvents
	}
	sha, err := FullCommit(commit)
	if err != nil {
		return nil, err
	}
	repo, err := a.FindRepo(repoRef)
	if err != nil {
		return nil, err
	}
	timeout := a.waitTimeout(o.Timeout)
	noneBy := s.commits.firstAsked(repo.ID, sha, time.Now()).Add(NoPipelineAfter)
	cw := &commitWaiter{s: s, access: a, repo: repo, commit: sha, until: o.Until}

	// subscribed before the pipelines are listed, no pipeline made after it
	// is missed
	filter := events.Filter{RepoIDs: []int64{repo.ID}, MinSeverity: events.Debug, Types: commitWaitTypes(o.Until)}
	sub, start := s.Hub.Subscribe(filter, events.Cursor{})
	defer func() { sub.Close() }()
	seen := start.Head

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	none := time.NewTimer(max(time.Until(noneBy), 0))
	defer none.Stop()
	var trigger *events.Record
	list := true
	for {
		if list {
			if err := cw.list(); err != nil {
				return nil, err
			}
			list = false
		}
		snapshots, err := cw.loadListed(seen)
		if err != nil {
			return nil, err
		}
		if len(snapshots) == 0 && !time.Now().Before(noneBy) {
			return cw.outcome(nil, events.Outcome{Done: true, Reason: ReasonNoPipeline}, nil)
		}
		outcome := cw.check(snapshots, trigger)
		if outcome.Done {
			return cw.outcome(snapshots, outcome, trigger)
		}

		relevant := cw.watch(snapshots)
		if watching := WaitWatching.Load(); watching != nil {
			(*watching)()
		}
		for changed := false; !changed; {
			select {
			case <-ctx.Done():
				return &CommitWaitOutcome{ClientGone: true}, nil
			case <-o.Stopping:
				// no more reads of the store: it is closed after the requests
				return cw.stopping(snapshots)
			case <-deadline.C:
				if snapshots, err = cw.loadListed(seen); err != nil {
					return nil, err
				}
				outcome := cw.check(snapshots, nil)
				if !outcome.Done {
					outcome.Reason = WaitTimeout
				}
				return cw.outcome(snapshots, outcome, nil)
			case <-none.C:
				// looked for once more: none by now is none at all
				if len(snapshots) == 0 {
					list, changed = true, true
				}
				continue
			case <-sub.Wake():
			}
			var batch *events.Record
			for {
				rec, ok, err := sub.TryNext()
				if errors.Is(err, events.ErrTooSlow) {
					// subscribed again before the pipelines are read again
					sub.Close()
					sub, start = s.Hub.Subscribe(filter, events.Cursor{})
					seen = max(seen, start.Head)
					WaitResubscribed()
					batch, list, changed = nil, true, true
					break
				}
				if !ok {
					break
				}
				seen = max(seen, rec.Event.ID)
				known, ok := relevant[rec.Event.PipelineID]
				switch {
				case ok && known(&rec.Event):
					batch, changed = &rec, true
				case !ok && slices.Contains(commitTypes, rec.Event.Type) && cw.ofCommit(rec.Event.PipelineID):
					// a pipeline of the commit it does not know yet
					list, changed = true, true
				}
			}
			if changed {
				trigger = batch
			}
		}
	}
}

// commitWaitTypes are the types of the events a wait for the pipelines of a
// commit until the condition subscribes to.
func commitWaitTypes(until events.Until) []events.Type {
	types := slices.Clone(commitTypes)
	for _, t := range until.Types() {
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	return types
}

// list lists the pipelines of the commit, the newest MaxCommitPipelines,
// each by its whole sha.
func (cw *commitWaiter) list() error {
	pipelines, err := cw.access.Store().PipelineFind(cw.repo.ID, &model.PipelineQuery{Commits: []string{cw.commit}, Limit: MaxCommitPipelines})
	if err != nil {
		return err
	}
	slices.SortFunc(pipelines, func(a, b *model.Pipeline) int { return cmp.Compare(a.ID, b.ID) })
	cw.waiters = cw.waiters[:0]
	for _, p := range pipelines {
		cw.waiters = append(cw.waiters, &waiter{s: cw.s, access: cw.access, repo: cw.repo, id: p.ID, until: cw.until})
	}
	return nil
}

// ofCommit tells whether a pipeline of the repo the wait does not know is
// one of the commit, by reading it once: a pipeline of another commit is
// remembered, and its later events are not read again. A pipeline that
// cannot be read is taken for one of the commit, and listed again.
func (cw *commitWaiter) ofCommit(id int64) bool {
	if _, ok := cw.others[id]; ok {
		return false
	}
	p, err := cw.access.Store().GetPipeline(id)
	if err != nil {
		return true
	}
	if p.Commit == cw.commit {
		return true
	}
	if cw.others == nil || len(cw.others) >= maxOtherPipelines {
		cw.others = make(map[int64]struct{})
	}
	cw.others[id] = struct{}{}
	return false
}

// maxLists is how often the pipelines are listed again for restarts made while
// they are read. More than that wake the wait by their events.
const maxLists = 3

// loadListed is load, and lists the pipelines again when one turns out to have
// been restarted since they were listed.
func (cw *commitWaiter) loadListed(seen int64) ([]*model.Pipeline, error) {
	for n := 0; ; n++ {
		snapshots, err := cw.load(seen)
		if err != nil || n == maxLists || !unlisted(cw.states(snapshots, nil)) {
			return snapshots, err
		}
		if err := cw.list(); err != nil {
			return nil, err
		}
	}
}

// load reads each pipeline of the commit, as Wait does.
func (cw *commitWaiter) load(seen int64) ([]*model.Pipeline, error) {
	snapshots := make([]*model.Pipeline, 0, len(cw.waiters))
	for _, w := range cw.waiters {
		p, err := w.load(seen)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, p)
	}
	return snapshots, nil
}

// states are how the pipelines stand, the trigger given to the pipeline it
// is of.
func (cw *commitWaiter) states(snapshots []*model.Pipeline, trigger *events.Record) []commitState {
	states := make([]commitState, len(snapshots))
	for i, p := range snapshots {
		var own *events.Record
		if trigger != nil && trigger.Event.PipelineID == p.ID {
			own = trigger
		}
		states[i] = commitState{id: p.ID, status: p.Status, outcome: cw.waiters[i].check(p, own)}
		if by := cw.waiters[i].restarted[p.ID].By; by != nil {
			states[i].by = by.ID
		}
	}
	return states
}

// check tells the condition in the pipelines.
func (cw *commitWaiter) check(snapshots []*model.Pipeline, trigger *events.Record) events.Outcome {
	outcome, _, _ := decideCommit(cw.until, cw.states(snapshots, trigger))
	return outcome
}

// watch tells, by pipeline, the events after which the condition may have
// changed.
func (cw *commitWaiter) watch(snapshots []*model.Pipeline) map[int64]func(*events.Event) bool {
	relevant := make(map[int64]func(*events.Event) bool, len(snapshots))
	for _, p := range snapshots {
		relevant[p.ID] = cw.until.Watch(p)
	}
	return relevant
}

// outcome is the result of the wait, done or not; ErrNotFound if the user
// may not read the repo any more.
func (cw *commitWaiter) outcome(snapshots []*model.Pipeline, outcome events.Outcome, trigger *events.Record) (*CommitWaitOutcome, error) {
	allowed, err := cw.access.Allowed(cw.repo.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrNotFound
	}
	links := cw.s.links(cw.repo)
	result := cw.result(snapshots, outcome, trigger, func(w *waiter, p *model.Pipeline, o events.Outcome) *WaitResult {
		return w.result(p, o, cw.s.Durations.Typical(cw.access.Store(), cw.repo, p), links)
	})
	if trigger != nil && outcome.Done {
		var e events.Event
		if err := json.Unmarshal(trigger.Data, &e); err != nil {
			return nil, fmt.Errorf("decode the event of a wait: %w", err)
		}
		result.Event = &e
	}
	if !outcome.Done {
		trigger = nil
	}
	return &CommitWaitOutcome{Result: result, Trigger: trigger}, nil
}

// result is the answer of the wait from the pipelines read, each told by
// one.
func (cw *commitWaiter) result(snapshots []*model.Pipeline, outcome events.Outcome, trigger *events.Record,
	one func(*waiter, *model.Pipeline, events.Outcome) *WaitResult,
) *CommitWaitResult {
	states := cw.states(snapshots, trigger)
	_, status, metBy := decideCommit(cw.until, states)
	r := &CommitWaitResult{
		V: events.SchemaVersion, Done: outcome.Done, Met: outcome.Met, Reason: outcome.Reason, Until: cw.until.String(),
		Repo: cw.repo.FullName, Commit: cw.commit, Status: string(status), MetBy: metBy,
		NoPipelineAfterS: int64(NoPipelineAfter / time.Second), Pipelines: make([]WaitResult, 0, len(snapshots)),
	}
	for i, p := range snapshots {
		o := states[i].outcome
		if !o.Done && !outcome.Done {
			o.Reason = outcome.Reason // timeout or server_stopping, as the wait's
		}
		r.Pipelines = append(r.Pipelines, *one(cw.waiters[i], p, o))
	}
	return r
}

// stopping is the outcome of a wait the server stops, from the pipelines as
// they were last read, without reading the store, if the user may still
// read the repo as last looked up; else a Stopping error.
func (cw *commitWaiter) stopping(snapshots []*model.Pipeline) (*CommitWaitOutcome, error) {
	if !cw.access.CachedAllowed(cw.repo.ID) {
		return nil, Errorf(Stopping, "the server stops")
	}
	// without the links of the forge: finding the forge may read the store
	l := repoLinks{host: cw.s.Host, old: cw.s.OldUI != nil && cw.s.OldUI()}
	result := cw.result(snapshots, events.Outcome{Reason: WaitStopping}, nil, func(w *waiter, p *model.Pipeline, o events.Outcome) *WaitResult {
		typical, _ := cw.s.Durations.Cached(cw.repo, p)
		return w.result(p, o, typical, l)
	})
	return &CommitWaitOutcome{Result: result}, nil
}

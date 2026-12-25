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
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/restarts"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// A page of pipelines has DefaultLimit of them unless asked for another
	// number, MaxLimit at most.
	DefaultLimit = 20
	MaxLimit     = 100
)

// Stalls tell whether a step of a pipeline stalled: the watchdog of the
// steps.
type Stalls interface {
	Stalled(pipelineID int64) bool
}

// AgentWaits tell which pipelines wait for an agent, and what for: the queue.
type AgentWaits interface {
	WaitingForAgent(pipelineIDs []int64) map[int64]time.Time
	Waits(pipelineID int64) *queue.Waits
}

// Running tells which tasks run, and on which agents: the queue.
type Running interface {
	Info(c context.Context) queue.InfoT
}

// Line tells of all the queue holds.
type Line interface {
	Line() *queue.Line
}

// Service answers the operations of API v2. Its store and principal are
// those of the Access of each call.
type Service struct {
	// Hub numbers the events; the states read are after its head. Without
	// one, EventID is 0 and a wait is refused.
	Hub *events.Hub
	// Durations give the ETA of a pipeline that runs; none without them.
	Durations *summary.Durations
	// Stalls tell whether a step of a pipeline stalled now, for a wait for
	// one; without them only a step.stalled ends it.
	Stalls Stalls
	// AgentWaits tell whether the newest run of a head waits for an agent, and
	// why a workflow does; without them nothing is told of it.
	AgentWaits AgentWaits
	// Running tells what the agents run; nothing without it.
	Running Running
	// Line tells what the queue holds; nothing is told of it without one.
	Line Line
	// OrgAgents: the organizations may add agents of their own.
	OrgAgents bool
	// ForgeOf is the forge of a repo, which may tell the links of its
	// commits (forge.Linker); none if nil.
	ForgeOf func(*model.Repo) (forge.Forge, error)
	// Host is the address of this server with its root path, for the links to
	// its pages.
	Host string
	// OldUI tells whether the links to pages lead to the old UI, as when
	// the new one is not served; to the new one if nil.
	OldUI func() bool
	// Board keeps the rows of the open pull requests and the heads of the
	// repos asked for; without one they are read for each request.
	Board *Board
	// Memberships are what is known of who is in which organization.
	Memberships Memberships
	// SettingsSchema are the settings there are.
	SettingsSchema *model.SettingsSchema
	// Now is the clock the days of the statistics are told by; time.Now if
	// nil.
	Now func() time.Time

	// the waits for one pipeline share their reads of it
	loads singleflight.Group
	// agents are the names of the agents asked for lately
	agents agentNames
	// commits are when the commits waited for were first asked for
	commits commitAsks
}

// PipelineQuery asks for a page of the pipelines of a repo, or of several
// repos, newest first.
type PipelineQuery struct {
	// Repos are the repos, by id or full name: the page is of them, merged
	// newest first. One at least, MaxRepos at most.
	Repos []string
	// Branch, Commit (a whole sha or its start, 4 hex digits at least),
	// PullRequest (its number), Statuses, Events (the events of the model,
	// e.g. push, cron) and Author (a login) select the pipelines with those;
	// an empty one selects any.
	Branch      string
	Commit      string
	PullRequest string
	Statuses    []string
	Events      []string
	Author      string
	// Number selects the pipeline with the number, of the one repo given:
	// a page with it alone, or an empty one.
	Number string
	// HeadBranch selects the work on a branch: the pushes to it and the
	// pull requests from it.
	HeadBranch string
	// BranchContains selects the work on the branches with this in their
	// name, whatever its case: the pull requests from them and the other
	// pipelines of them. Not with HeadBranch.
	BranchContains string
	// Cron selects the pipelines the cron with the name made.
	Cron string
	// Cursor is the NextCursor of the page before; "" for the first page.
	Cursor string
	// Limit is how many pipelines a page has at most: DefaultLimit when 0.
	Limit int
}

// MaxRepos is how many repos a page of pipelines is of at most.
const MaxRepos = 20

// maxBranchLen is how long the name of a branch is at most: that of a ref on
// the forges, and of its column.
const maxBranchLen = 255

// repos are the repos asked for, each once, in the order given.
func (q PipelineQuery) repos() []string {
	refs := make([]string, 0, len(q.Repos))
	for _, ref := range q.Repos {
		if ref != "" && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{4,64}$`)
	numberPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
)

// Pipelines is a page of the pipelines of the repos the user may read.
// Its reads are six at most for one repo: the repo, the user's permission,
// the pipelines, their workflows, their steps and the causes of their
// failed steps; two more for pipelines with a workflow that did not pass, two or four
// for each that ended since its steps were read, together if many; each
// more repo adds four: the repo, the permission, its pipelines and the restarts
// of them. Pipeline ids grow across repos, so the page and its cursor are
// newest first across them.
func (s *Service) Pipelines(a *Access, q PipelineQuery) (*PipelinePage, error) {
	find, err := q.find()
	if err != nil {
		return nil, err
	}
	refs := q.repos()
	switch {
	case len(refs) == 0:
		return nil, InvalidError("repo: give the id or the full name of a repo")
	case len(refs) > MaxRepos:
		return nil, InvalidError("repo: want %d repos at most", MaxRepos)
	case find.Number != 0 && len(refs) != 1:
		return nil, InvalidError("number: give exactly one repo with it")
	}
	eventID := s.head()
	repos, order, err := resolveRepos(refs, a.FindRepo)
	if err != nil {
		return nil, err
	}
	// one more, to tell whether there is a next page
	find.Limit++
	pipelines, err := newestAcross(order, find.Limit, func(repoID int64) ([]*model.Pipeline, error) {
		return a.Store().PipelineFind(repoID, find)
	})
	if err != nil {
		return nil, err
	}
	page := &PipelinePage{Items: make([]PipelineView, 0, len(pipelines)), EventID: eventID}
	if len(pipelines) == find.Limit {
		pipelines = pipelines[:find.Limit-1]
		page.NextCursor = strconv.FormatInt(pipelines[len(pipelines)-1].ID, 10)
	}
	ids := make([]int64, len(pipelines))
	for i, p := range pipelines {
		ids[i] = p.ID
	}
	trees, upTo, err := s.Board.treesFor(a.Store(), pipelines...)
	if err != nil {
		return nil, err
	}
	page.EventID = min(page.EventID, upTo)
	linksOf := make(map[int64]repoLinks, len(order))
	for _, repoID := range order {
		linksOf[repoID] = s.links(repos[repoID])
	}
	in := pipelineInputs{now: time.Now(), causes: causesOf(a.Store(), trees, ids)}
	names := make([]named, len(pipelines))
	for i, p := range pipelines {
		p.Workflows = trees[p.ID]
		names[i] = namedBy(p)
	}
	tickets := ticketsOf(a.Store(), names...)
	in.restarts = restartsOf(a.Store(), pipelines...)
	for i, p := range pipelines {
		repo := repos[p.RepoID]
		in.links = linksOf[p.RepoID]
		// the ETA of a page is what is known without a read
		in.typical, _ = s.Durations.Cached(repo, p)
		v := newPipelineView(repo, p, in)
		v.Tickets = tickets[i]
		page.Items = append(page.Items, v)
	}
	return page, nil
}

// resolveRepos finds the repos of refs: by id, in the order first given,
// each once (an id and a full name may name the same repo). Of several refs,
// one not found is told by its ref.
func resolveRepos(refs []string, find func(ref string) (*model.Repo, error)) (map[int64]*model.Repo, []int64, error) {
	repos := make(map[int64]*model.Repo, len(refs))
	order := make([]int64, 0, len(refs))
	for _, ref := range refs {
		repo, err := find(ref)
		if len(refs) > 1 && errors.Is(err, ErrNotFound) {
			return nil, nil, &Error{Kind: NotFound, Msg: fmt.Sprintf("repo: %s not found", ref), Param: "repo"}
		}
		if err != nil {
			return nil, nil, err
		}
		if _, seen := repos[repo.ID]; !seen {
			repos[repo.ID] = repo
			order = append(order, repo.ID)
		}
	}
	return repos, order, nil
}

// newestAcross reads the pipelines of each repo, newest first, and merges
// them into one list newest first, of limit at most.
func newestAcross(repoIDs []int64, limit int, read func(repoID int64) ([]*model.Pipeline, error)) ([]*model.Pipeline, error) {
	var pipelines []*model.Pipeline
	for _, repoID := range repoIDs {
		found, err := read(repoID)
		if err != nil {
			return nil, err
		}
		pipelines = newestOf(pipelines, found, limit)
	}
	return pipelines, nil
}

// newestOf merges two lists of pipelines, each newest first, into one
// newest first, of limit at most.
func newestOf(a, b []*model.Pipeline, limit int) []*model.Pipeline {
	merged := make([]*model.Pipeline, 0, min(len(a)+len(b), limit))
	for len(merged) < limit && (len(a) > 0 || len(b) > 0) {
		if len(b) == 0 || len(a) > 0 && a[0].ID > b[0].ID {
			merged, a = append(merged, a[0]), a[1:]
		} else {
			merged, b = append(merged, b[0]), b[1:]
		}
	}
	return merged
}

// find checks the query and makes the query of the store of it.
func (q PipelineQuery) find() (*model.PipelineQuery, error) {
	// a sha as a forge shows it, or as it was copied
	q.Commit = strings.ToLower(q.Commit)
	find := &model.PipelineQuery{
		Branch: q.Branch, HeadBranch: q.HeadBranch, Commit: q.Commit, PullRequest: q.PullRequest, Author: q.Author, Limit: q.Limit,
		Cron: q.Cron, BranchContains: q.BranchContains,
	}
	if len(q.BranchContains) > maxBranchLen {
		return nil, InvalidError("branch_contains: want %d bytes at most", maxBranchLen)
	}
	if q.Commit != "" && !commitPattern.MatchString(q.Commit) {
		return nil, InvalidError("commit: want a sha or its start, 4 to 64 hex digits")
	}
	if q.PullRequest != "" && !numberPattern.MatchString(q.PullRequest) {
		return nil, InvalidError("pull_request: want the number of a pull request")
	}
	for _, status := range q.Statuses {
		value := model.StatusValue(status)
		if value.Validate() != nil {
			return nil, InvalidError("status: unknown status %q", status)
		}
		find.Statuses = append(find.Statuses, value)
	}
	for _, event := range q.Events {
		value := model.WebhookEvent(event)
		if value.Validate() != nil {
			return nil, InvalidError("event: unknown event %q", event)
		}
		if !slices.Contains(find.Events, value) {
			find.Events = append(find.Events, value)
		}
	}
	if q.Number != "" {
		number, err := strconv.ParseInt(q.Number, 10, 64)
		if err != nil || !numberPattern.MatchString(q.Number) {
			return nil, InvalidError("number: want the number of a pipeline")
		}
		find.Number = number
	}
	switch {
	case find.Limit == 0:
		find.Limit = DefaultLimit
	case find.Limit < 0 || find.Limit > MaxLimit:
		return nil, InvalidError("limit: want 1 to %d", MaxLimit)
	}
	if q.Cursor != "" {
		before, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || before <= 0 {
			return nil, InvalidError("cursor: want the next_cursor of the page before")
		}
		find.Before = before
	}
	return find, nil
}

// Pipeline is the summary of a pipeline the user may read. Its reads are
// six at most: the pipeline, its repo, the user's permission, its
// workflows, their steps and the causes of the failed ones; two more, the settings, for
// a user who may push; two more for one
// with a workflow that did not pass, one for one with a workflow not ended, one
// for one with steps credited of a run before, one for one with workflows taken over,
// one or two for one whose steps have files of others as input, two for one that may name a ticket; of a restart of failed
// workflows four more, for the tries before it: these, their workflows, their steps and
// the causes of those that failed; two or four for one that ended since its steps were
// read; and, once in a while, the names of its agents and the pipeline before it, for
// the ETA of one that runs.
func (s *Service) Pipeline(a *Access, id int64) (*PipelineSummary, error) {
	eventID := s.head()
	p, err := a.Store().GetPipeline(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	repo, err := a.FindRepo(strconv.FormatInt(p.RepoID, 10))
	if err != nil {
		return nil, err
	}
	trees, upTo, err := s.Board.treesFor(a.Store(), p)
	if err != nil {
		return nil, err
	}
	eventID = min(eventID, upTo)
	in := pipelineInputs{links: s.links(repo), now: time.Now(), causes: causesOf(a.Store(), trees, []int64{p.ID})}
	p.Workflows = trees[p.ID]
	in.restarts = restartsOf(a.Store(), p)
	in.waiting = s.waitingOf(a, repo, p, in.now)
	in.credited = creditedOf(a.Store(), p.Workflows)
	in.gone = goneOf(a.Store(), p)
	in.typical = s.Durations.Typical(a.Store(), repo, p)
	mayPush := a.CanPush(repo)
	if mayPush {
		// a name is by default the name of the agent's machine: not for all
		// who may read the repo
		in.agents = s.agents.of(a.Store(), p.Workflows, in.now)
		in.variables = true
	}
	sum := newSummary(repo, p, in, eventID)
	sum.Rights = a.Rights(repo)
	sum.Approval.outdated(a.Store(), repo, p)
	sum.Inputs = summaryInputs(a.Store(), p)
	sum.Tickets = ticketsOf(a.Store(), namedBy(p))[0]
	sum.Deploy = deploymentOf(p)
	if sum.MayRestart, sum.MayDeploy, err = mayRestart(a, repo, p, mayPush); err != nil {
		return nil, err
	}
	if sum.Restart, err = restartOf(a.Store(), p); err != nil {
		return nil, err
	}
	if sum.WaitedForBy, err = waitersOf(a.Store(), p); err != nil {
		return nil, err
	}
	return sum, nil
}

// mayRestart tells whether who may push, or not, may restart the pipeline, and deploy it.
func mayRestart(a *Access, repo *model.Repo, p *model.Pipeline, mayPush bool) (restart, deploy bool, _ error) {
	if !mayPush {
		return false, false, nil
	}
	allowed := false
	if a.bot == nil && !p.FromFork {
		is, err := store.SettingsOf(a.Store(), repo)
		if err != nil {
			return false, false, err
		}
		allowed = model.AcceptDeployments.In(is)
	}
	return allowed || p.Event != model.EventDeploy, allowed && Deployable(p) == nil, nil
}

// waitersOf are the restarts that wait for a workflow of the pipeline, given
// with them; of one whose workflows all ended nothing is read.
func waitersOf(st interface {
	RestartsTakingOver(repoID, afterID int64) ([]*model.Pipeline, error)
}, p *model.Pipeline,
) ([]WaiterView, error) {
	unended := make(map[int64]string)
	for _, w := range p.Workflows {
		if w.Running() {
			unended[w.ID] = strings.TrimSpace(w.Name + " " + VariantOf(w.Environ))
		}
	}
	if len(unended) == 0 {
		return nil, nil
	}
	restarts, err := st.RestartsTakingOver(p.RepoID, p.ID)
	if err != nil {
		return nil, err
	}
	var waiters []WaiterView
	for _, r := range restarts {
		if r.Status.IsDone() {
			continue // canceled
		}
		w := WaiterView{ID: r.ID, Number: r.Number}
		for _, taken := range r.ReusedWorkflows {
			if taken == nil {
				continue
			}
			if name, ok := unended[taken.WorkflowID]; ok {
				w.Workflows = append(w.Workflows, name)
			}
		}
		if len(w.Workflows) > 0 {
			waiters = append(waiters, w)
		}
	}
	slices.SortFunc(waiters, func(a, b WaiterView) int { return cmp.Compare(a.ID, b.ID) })
	return waiters, nil
}

// restartsOf tells how the workflows of the pipelines, given with them, stand
// that did not pass, by the id of the pipeline: of those that did not pass. A
// view that cannot read them is told without them.
func restartsOf(st restarts.Store, pipelines ...*model.Pipeline) map[int64]restarts.State {
	states, err := restarts.Read(st, slices.DeleteFunc(slices.Clone(pipelines), func(p *model.Pipeline) bool { return p.Status == model.StatusSuccess })...)
	if err != nil {
		log.Warn().Err(err).Msg("view: cannot read which workflows were restarted")
		return nil
	}
	return states
}

// StepCauses reads the causes found of failed steps.
type StepCauses interface {
	StepCausesFind(pipelineIDs ...int64) (map[int64]*model.StepCause, error)
}

// causesOf are the causes found of the failed steps of the pipelines, in
// one read, none if no step of them failed. A view that cannot read them is
// told without them: the cause is a hint, /explain tells it as well.
func causesOf(r StepCauses, trees map[int64][]*model.Workflow, ids []int64) Causes {
	var failed []int64
	for _, id := range ids {
		if anyStepFailed(trees[id]) {
			failed = append(failed, id)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	causes, err := r.StepCausesFind(failed...)
	if err != nil {
		log.Warn().Err(err).Msg("view: cannot read the causes of failed steps")
		return nil
	}
	return causes
}

func anyStepFailed(workflows []*model.Workflow) bool {
	for _, w := range workflows {
		for _, step := range w.Children {
			if summary.Failed(step.State) {
				return true
			}
		}
	}
	return false
}

// head is the id of the newest event, read before the store: what is read
// after has the changes of the events up to it.
func (s *Service) head() int64 {
	if s.Hub == nil {
		return 0
	}
	return s.Hub.Head()
}

// links are the links of the pipelines of a repo.
func (s *Service) links(repo *model.Repo) repoLinks {
	l := repoLinks{host: s.Host, old: s.OldUI != nil && s.OldUI()}
	if s.ForgeOf == nil {
		return l
	}
	f, err := s.ForgeOf(repo)
	if err != nil {
		log.Debug().Err(err).Int64("repo", repo.ID).Msg("view: no forge for the links of a repo")
		return l
	}
	if linker, ok := f.(forge.Linker); ok {
		l.commitURL = linker.CommitURL
	}
	if comparer, ok := f.(forge.Comparer); ok {
		l.compareURL = comparer.CompareURL
	}
	if linker, ok := f.(forge.PullLinker); ok {
		l.pullURL = linker.PullURL
	}
	return l
}

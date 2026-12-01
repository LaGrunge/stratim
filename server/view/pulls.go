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

// The open pull requests of repos with the CI of their head commits, as the
// Actions page of the UI groups them, before the server keeps pull requests
// of its own: what the forge lists, joined with the pipelines of the store.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// Bucket is what a pull request waits for, as its CI tells it.
type Bucket string //	@name	Bucket

// The buckets, in the order the list has them.
const (
	// BucketFixCI: its head pipeline failed.
	BucketFixCI Bucket = "fix_ci"
	// BucketRerunCI: no pipeline ran on its head, or the one that did was
	// stopped.
	BucketRerunCI Bucket = "rerun_ci"
	// BucketApprove: its head pipeline waits for an approval.
	BucketApprove Bucket = "approve"
	// BucketRunning: its head pipeline runs or waits to.
	BucketRunning Bucket = "running"
	// BucketGreen: its head pipeline succeeded.
	BucketGreen Bucket = "green"
)

// bucketOrder is the order of the buckets in a list.
var bucketOrder = []Bucket{BucketFixCI, BucketRerunCI, BucketApprove, BucketRunning, BucketGreen}

const (
	// MaxPullsPerRepo are the open pull requests of a repo read from its
	// forge at most.
	MaxPullsPerRepo = 300
	// One read of the forge asks for pullsPerPage pull requests.
	pullsPerPage = 100
	// MaxPullPipelines are the newest pipelines of a pull request its page
	// tells of.
	MaxPullPipelines = 60
	// MaxChipWorkflows are the workflows a row of the list tells of.
	MaxChipWorkflows = 12
	// The reads of the head pipelines of pull requests ask for
	// attemptsPerHead pipelines of each whose head the forge told, and
	// pipelinesPerPull of each other.
	attemptsPerHead  = 4
	pipelinesPerPull = 8
)

// PullsTTL is how long the open pull requests of a repo read from its forge
// are kept: a variable for the tests.
var PullsTTL = time.Minute

// PullView is an open pull request with the CI of its head commit.
type PullView struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	Number int64  `json:"number"`
	// Title is the forge's title of it: text of whoever wrote it.
	Title        string `json:"title"`
	Author       string `json:"author,omitempty"`
	Draft        bool   `json:"draft"`
	SourceBranch string `json:"source_branch,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
	// HeadSHA is the whole sha of the newest commit of the pull request.
	HeadSHA string `json:"head_sha,omitempty"`
	// URL is its page on the forge.
	URL       string `json:"url,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// State is told by the page of one pull request only: open when the
	// forge lists it open, unknown when only its pipelines tell of it.
	State  string `json:"state,omitempty"`
	Bucket Bucket `json:"bucket"`
	// Since is when it came to its bucket: when its head pipeline finished,
	// or was made; when it was updated if no pipeline ran on its head.
	Since string `json:"since,omitempty"`
	// Attempt counts the pipelines of the pull request on its head commit;
	// 0 when none ran.
	Attempt int `json:"attempt"`
	// Head is the newest pipeline of the pull request on its head commit.
	Head *PipelineView `json:"head"`
	// Workflows are those of Head, the worst first.
	Workflows []WorkflowChip `json:"workflows"`
} //	@name	PullView

// WorkflowChip is a workflow of a pipeline by its name and status.
type WorkflowChip struct {
	Name   string `json:"name"`
	Status string `json:"status"`
} //	@name	WorkflowChip

// PullCounts count the open pull requests in scope by bucket, of any author.
type PullCounts struct {
	FixCI   int `json:"fix_ci"`
	RerunCI int `json:"rerun_ci"`
	Approve int `json:"approve"`
	Running int `json:"running"`
	Green   int `json:"green"`
	Total   int `json:"total"`
} //	@name	PullCounts

func (c *PullCounts) add(b Bucket) {
	c.Total++
	switch b {
	case BucketFixCI:
		c.FixCI++
	case BucketRerunCI:
		c.RerunCI++
	case BucketApprove:
		c.Approve++
	case BucketRunning:
		c.Running++
	case BucketGreen:
		c.Green++
	}
}

// RepoError tells of a repo whose pull requests the forge did not list.
type RepoError struct {
	Repo string `json:"repo"`
	// Code is forge_unavailable.
	Code string `json:"code"`
} //	@name	RepoError

// PullList are the open pull requests of repos: those of an author, or all.
type PullList struct {
	Items  []PullView  `json:"items"`
	Counts PullCounts  `json:"counts"`
	Errors []RepoError `json:"errors,omitempty"`
	// EventID is the event the list is as it was after.
	EventID int64 `json:"event_id"`
} //	@name	PullList

// ETag tells whether the list changed, not with its event.
func (l *PullList) ETag() string {
	c := *l
	c.EventID = 0
	return ETagOf(c)
}

// PullQuery asks for the open pull requests of repos.
type PullQuery struct {
	// Repos are the repos by id or full name; none for the user's own.
	Repos []string
	// Author is the forge login of an author; "" for every author.
	Author string
}

// PullsOf reads a page of the open pull requests of a repo on its forge,
// as forge.Forge.PullRequests does.
type PullsOf func(ctx context.Context, repo *model.Repo, page, perPage int) ([]*model.PullRequest, error)

// pullCache keeps the open pull requests of repos for PullsTTL, one read of
// a repo at a time.
type pullCache struct {
	mu      sync.Mutex
	entries map[int64]pullEntry
	reads   singleflight.Group
}

type pullEntry struct {
	at    time.Time
	pulls []*model.PullRequest
}

// open are the open pull requests of the repo, MaxPullsPerRepo at most: from
// the cache, or read page by page.
func (c *pullCache) open(ctx context.Context, read PullsOf, repo *model.Repo) ([]*model.PullRequest, error) {
	c.mu.Lock()
	entry, ok := c.entries[repo.ID]
	c.mu.Unlock()
	if ok && time.Since(entry.at) < PullsTTL {
		return entry.pulls, nil
	}
	v, err, _ := c.reads.Do(strconv.FormatInt(repo.ID, 10), func() (any, error) {
		pulls, err := readAllPulls(ctx, read, repo)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.entries == nil {
			c.entries = make(map[int64]pullEntry)
		}
		c.entries[repo.ID] = pullEntry{at: time.Now(), pulls: pulls}
		c.mu.Unlock()
		return pulls, nil
	})
	if err != nil {
		return nil, err
	}
	pulls, _ := v.([]*model.PullRequest)
	return pulls, nil
}

// readAllPulls reads the pages of open pull requests until one is not
// full, MaxPullsPerRepo of them at most. A forge that cannot list them
// lists none.
func readAllPulls(ctx context.Context, read PullsOf, repo *model.Repo) ([]*model.PullRequest, error) {
	var all []*model.PullRequest
	for page := 1; len(all) < MaxPullsPerRepo; page++ {
		pulls, err := read(ctx, repo, page, pullsPerPage)
		if errors.Is(err, forge_types.ErrNotImplemented) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		all = append(all, pulls...)
		if len(pulls) < pullsPerPage {
			break
		}
	}
	if len(all) > MaxPullsPerRepo {
		all = all[:MaxPullsPerRepo]
	}
	return all, nil
}

// openPulls are the open pull requests of the repo, nil without a forge.
func (s *Service) openPulls(ctx context.Context, a *Access, repo *model.Repo) ([]*model.PullRequest, error) {
	read := s.PullsOf
	if read == nil {
		if s.ForgeOf == nil {
			return nil, nil
		}
		read = s.forgePulls(a.Store())
	}
	return s.pulls.open(ctx, read, repo)
}

// forgePulls reads the open pull requests of a repo on its forge as the
// user of the repo, as the forge's page of them does.
func (s *Service) forgePulls(st store.Store) PullsOf {
	return func(ctx context.Context, repo *model.Repo, page, perPage int) ([]*model.PullRequest, error) {
		f, err := s.ForgeOf(repo)
		if err != nil {
			return nil, err
		}
		user, err := st.GetUser(repo.UserID)
		if err != nil {
			return nil, err
		}
		forge.Refresh(ctx, f, st, user)
		return f.PullRequests(ctx, user, repo, &model.ListOptions{Page: page, PerPage: perPage})
	}
}

// Pulls are the open pull requests of the repos the user may read, with
// the CI of their head commits. A repo whose forge does not answer is told
// in Errors, the others still are.
func (s *Service) Pulls(ctx context.Context, a *Access, q PullQuery) (*PullList, error) {
	eventID := s.head()
	repos, err := scopeRepos(a, q.Repos)
	if err != nil {
		return nil, err
	}
	list := &PullList{Items: []PullView{}, EventID: eventID}
	type row struct {
		repo *model.Repo
		pull *model.PullRequest
		head *model.Pipeline
		n    int
	}
	var rows []row
	for _, repo := range repos {
		pulls, err := s.openPulls(ctx, a, repo)
		if err != nil {
			log.Debug().Err(err).Int64("repo", repo.ID).Msg("view: the forge did not list the pull requests of a repo")
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: "forge_unavailable"})
			continue
		}
		if len(pulls) == 0 {
			continue
		}
		heads, err := headPipelines(a.Store(), repo.ID, pulls)
		if err != nil {
			return nil, err
		}
		for _, pr := range pulls {
			h := heads[string(pr.Index)]
			b := bucketOf(h.newest)
			list.Counts.add(b)
			if q.Author == "" || pr.Author == q.Author {
				rows = append(rows, row{repo: repo, pull: pr, head: h.newest, n: h.attempts})
			}
		}
	}
	// the workflows and causes of the heads listed, in one read
	var ids []int64
	for _, r := range rows {
		if r.head != nil {
			ids = append(ids, r.head.ID)
		}
	}
	trees, err := a.Store().WorkflowTrees(ids...)
	if err != nil {
		return nil, err
	}
	in := pipelineInputs{now: time.Now(), causes: causesOf(a.Store(), trees, ids)}
	linksOf := make(map[int64]repoLinks)
	for _, r := range rows {
		if _, ok := linksOf[r.repo.ID]; !ok {
			linksOf[r.repo.ID] = s.links(r.repo)
		}
		in.links = linksOf[r.repo.ID]
		v := newPullView(r.repo, r.pull)
		v.Attempt = r.n
		v.Bucket = bucketOf(r.head)
		v.Since = TimeAt(r.pull.UpdatedAt)
		v.Workflows = []WorkflowChip{}
		if r.head != nil {
			r.head.Workflows = trees[r.head.ID]
			in.typical, _ = s.Durations.Cached(r.repo, r.head)
			head := newPipelineView(r.repo, r.head, in)
			v.Head = &head
			v.Since = sinceOf(r.head)
			v.Workflows = chipsOf(r.head.Workflows)
		}
		list.Items = append(list.Items, v)
	}
	sortPulls(list.Items)
	return list, nil
}

// headOf is the newest pipeline of a pull request on its head commit and
// how many ran there.
type headOf struct {
	newest   *model.Pipeline
	attempts int
}

// pullEvents are the events of the pipelines of a pull request's commits.
var pullEvents = []model.WebhookEvent{model.EventPull}

// headPipelines are the pipelines of the pull requests on their head
// commits, by number: one read for those whose head the forge told, one for
// the others, whose newest pipeline stands for the head.
func headPipelines(s StorePipelines, repoID int64, pulls []*model.PullRequest) (map[string]headOf, error) {
	var withSHA, numbers, without []string
	shaOf := make(map[string]string, len(pulls))
	for _, pr := range pulls {
		number := string(pr.Index)
		if pr.HeadSHA != "" {
			numbers = append(numbers, number)
			withSHA = append(withSHA, pr.HeadSHA)
			shaOf[number] = pr.HeadSHA
		} else {
			without = append(without, number)
		}
	}
	heads := make(map[string]headOf, len(pulls))
	if len(numbers) > 0 {
		found, err := s.PipelineFind(repoID, &model.PipelineQuery{
			PullRequests: numbers, Commits: withSHA, Events: pullEvents, Limit: max(MaxLimit, attemptsPerHead*len(numbers)),
		})
		if err != nil {
			return nil, err
		}
		for _, p := range found { // newest first
			if shaOf[p.PullRequest] != p.Commit {
				continue // a commit of another of the pull requests
			}
			h := heads[p.PullRequest]
			if h.newest == nil {
				h.newest = p
			}
			h.attempts++
			heads[p.PullRequest] = h
		}
	}
	if len(without) > 0 {
		found, err := s.PipelineFind(repoID, &model.PipelineQuery{
			PullRequests: without, Events: pullEvents, Limit: max(MaxLimit, pipelinesPerPull*len(without)),
		})
		if err != nil {
			return nil, err
		}
		for _, p := range found {
			h := heads[p.PullRequest]
			if h.newest == nil {
				h.newest = p
			}
			if p.Commit == h.newest.Commit {
				h.attempts++
			}
			heads[p.PullRequest] = h
		}
	}
	return heads, nil
}

// StorePipelines finds pipelines.
type StorePipelines interface {
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
}

// bucketOf is the bucket of a pull request whose head pipeline is p, nil
// when none ran on its head.
func bucketOf(p *model.Pipeline) Bucket {
	if p == nil {
		return BucketRerunCI
	}
	switch {
	case summary.Failed(p.Status):
		return BucketFixCI
	case p.Status == model.StatusBlocked:
		return BucketApprove
	case p.Status == model.StatusPending || p.Status == model.StatusRunning || p.Status == model.StatusCreated:
		return BucketRunning
	case p.Status == model.StatusSuccess:
		return BucketGreen
	default: // killed, canceled, declined, skipped
		return BucketRerunCI
	}
}

// sinceOf is when a pull request came to the bucket its head pipeline puts
// it in.
func sinceOf(p *model.Pipeline) string {
	if p.Finished > 0 {
		return TimeAt(p.Finished)
	}
	return TimeAt(p.Created)
}

// statusOrder orders the statuses of workflows: the worst first, those of a
// group alike.
var statusOrder = [][]model.StatusValue{
	{model.StatusFailure, model.StatusTimeout},
	{model.StatusError},
	{model.StatusKilled},
	{model.StatusRunning},
	{model.StatusPending, model.StatusCreated},
	{model.StatusBlocked},
	{model.StatusSuccess},
	{model.StatusSkipped},
}

// rankOf is the place of a status in statusOrder; the others come last.
func rankOf(s model.StatusValue) int {
	for i, group := range statusOrder {
		if slices.Contains(group, s) {
			return i
		}
	}
	return len(statusOrder)
}

// chipsOf are the workflows by name and status, the worst first,
// MaxChipWorkflows at most.
func chipsOf(workflows []*model.Workflow) []WorkflowChip {
	sorted := slices.Clone(workflows)
	slices.SortStableFunc(sorted, func(x, y *model.Workflow) int { return cmp.Compare(rankOf(x.State), rankOf(y.State)) })
	chips := make([]WorkflowChip, 0, min(len(sorted), MaxChipWorkflows))
	for _, w := range sorted {
		if len(chips) == MaxChipWorkflows {
			break
		}
		chips = append(chips, WorkflowChip{Name: w.Name, Status: string(w.State)})
	}
	return chips
}

// sortPulls orders a list: by bucket, then the longest waiting first, then
// by repo and number.
func sortPulls(items []PullView) {
	slices.SortStableFunc(items, func(x, y PullView) int {
		if c := cmp.Compare(slices.Index(bucketOrder, x.Bucket), slices.Index(bucketOrder, y.Bucket)); c != 0 {
			return c
		}
		// RFC 3339 in UTC compares in the order of time; none last
		if (x.Since == "") != (y.Since == "") {
			if x.Since == "" {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(x.Since, y.Since); c != 0 {
			return c
		}
		if c := cmp.Compare(x.Repo, y.Repo); c != 0 {
			return c
		}
		return cmp.Compare(x.Number, y.Number)
	})
}

// newPullView is the view of a pull request the forge told of, without its
// CI.
func newPullView(repo *model.Repo, pr *model.PullRequest) PullView {
	number, _ := strconv.ParseInt(string(pr.Index), 10, 64)
	return PullView{
		Repo: repo.FullName, RepoID: repo.ID, Number: number,
		Title: cut(firstLine(pr.Title)), Author: pr.Author, Draft: pr.Draft,
		SourceBranch: pr.SourceBranch, TargetBranch: pr.TargetBranch, HeadSHA: pr.HeadSHA, URL: pr.URL,
		CreatedAt: TimeAt(pr.CreatedAt), UpdatedAt: TimeAt(pr.UpdatedAt),
	}
}

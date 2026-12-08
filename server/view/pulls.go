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
	"math"
	"slices"
	"strconv"
	"time"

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
	// MaxPullPipelines are the newest pipelines of a pull request its page
	// tells of.
	MaxPullPipelines = 60
	// MaxChipWorkflows are the workflows a row of the list tells of.
	MaxChipWorkflows = 12
)

// PullView is an open pull request with the CI of its head commit.
type PullView struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	Number int64  `json:"number"`
	// Title is the forge's title of it: text of whoever wrote it.
	Title  string `json:"title"`
	Author string `json:"author,omitempty"`
	// AuthorAvatar is the URL of the author's picture: the forge's, else
	// that of the head pipeline's author.
	AuthorAvatar string `json:"author_avatar,omitempty"`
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

// RepoError tells of a repo whose pull requests are not listed.
type RepoError struct {
	Repo string `json:"repo"`
	// Code is forge_unavailable when its forge did not answer, warming
	// while they are read for the first time: ask again in a moment; stale
	// when its forge has not answered for a while: they are listed still,
	// as last read.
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

// repoPulls are the open pull requests of a repo with the newest pipelines
// on their heads, as read from the source and the store.
type repoPulls struct {
	// err is why the source told none: ErrWarming, or the forge's
	err  error
	rows []pullRow
	// causes are those of the failed steps of the heads
	causes Causes
}

// pullRow is an open pull request with the newest pipeline on its head,
// nil when none ran there, and how many did.
type pullRow struct {
	pull *model.PullRequest
	head *model.Pipeline
	n    int
}

// readPulls reads the open pull requests of a repo from the source, none
// without one, and their head pipelines with their workflows and causes
// from the store: the reads are four at most, none when the repo has no
// open pull request.
func readPulls(st store.Store, repo *model.Repo, src *PullSource, read treeReader) (*repoPulls, int64, error) {
	if src == nil {
		return &repoPulls{}, math.MaxInt64, nil
	}
	pulls, err := src.Open(st, repo)
	var stale *StaleError
	if err != nil && !errors.As(err, &stale) {
		return &repoPulls{err: err}, math.MaxInt64, nil
	}
	rp := &repoPulls{err: err, rows: make([]pullRow, 0, len(pulls))}
	if len(pulls) == 0 {
		return rp, math.MaxInt64, nil
	}
	heads, err := headPipelines(st, repo.ID, pulls)
	if err != nil {
		return nil, 0, err
	}
	var ids []int64
	for _, pr := range pulls {
		h := heads[string(pr.Index)]
		rp.rows = append(rp.rows, pullRow{pull: pr, head: h.newest, n: h.attempts})
		if h.newest != nil {
			ids = append(ids, h.newest.ID)
		}
	}
	trees, upTo, err := read(ids...)
	if err != nil {
		return nil, 0, err
	}
	for _, r := range rp.rows {
		if r.head != nil {
			r.head.Workflows = trees[r.head.ID]
		}
	}
	rp.causes = causesOf(st, trees, ids)
	return rp, upTo, nil
}

// openPulls are the open pull requests of the repo as the source last read
// them, none without a source; never waiting for the forge.
func (s *Service) openPulls(a *Access, repo *model.Repo) ([]*model.PullRequest, error) {
	if s.PullSource == nil {
		return nil, nil
	}
	return s.PullSource.Open(a.Store(), repo)
}

// repoErrorCode is how a list tells why the source told no pull requests
// of a repo.
func repoErrorCode(err error) string {
	var stale *StaleError
	switch {
	case errors.Is(err, ErrWarming):
		return "warming"
	case errors.As(err, &stale):
		return "stale"
	}
	return "forge_unavailable"
}

// Pulls are the open pull requests of the repos the user may read, with
// the CI of their head commits, as the board keeps them: no forge is asked
// and, once kept, the store is not read but for the user's repos. A repo
// whose forge does not answer, or whose pull requests are read for the
// first time, is told in Errors, the others still are.
func (s *Service) Pulls(_ context.Context, a *Access, q PullQuery) (*PullList, error) {
	eventID, kept := s.Board.Seen()
	if !kept {
		eventID = s.head()
	}
	repos, err := scopeRepos(a, q.Repos)
	if err != nil {
		return nil, err
	}
	list := &PullList{Items: []PullView{}, EventID: eventID}
	type row struct {
		repo   *model.Repo
		causes Causes
		pullRow
	}
	var rows []row
	for _, repo := range repos {
		rp, upTo, err := s.Board.pullsOf(a.Store(), repo, s.PullSource)
		if err != nil {
			return nil, err
		}
		if kept {
			// the list is as of the oldest event its rows have the changes of
			list.EventID = min(list.EventID, upTo)
		}
		if rp.err != nil {
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: repoErrorCode(rp.err)})
			if len(rp.rows) == 0 {
				continue
			}
		}
		for _, r := range rp.rows {
			list.Counts.add(bucketOf(r.head))
			if q.Author == "" || r.pull.Author == q.Author {
				rows = append(rows, row{repo: repo, causes: rp.causes, pullRow: r})
			}
		}
	}
	in := pipelineInputs{now: time.Now()}
	linksOf := make(map[int64]repoLinks)
	for _, r := range rows {
		if _, ok := linksOf[r.repo.ID]; !ok {
			linksOf[r.repo.ID] = s.links(r.repo)
		}
		in.links, in.causes = linksOf[r.repo.ID], r.causes
		v := newPullView(r.repo, r.pull)
		v.Attempt = r.n
		v.Bucket = bucketOf(r.head)
		v.Since = TimeAt(r.pull.UpdatedAt)
		v.Workflows = []WorkflowChip{}
		if r.head != nil {
			in.typical, _ = s.Durations.Cached(r.repo, r.head)
			head := newPipelineView(r.repo, r.head, in)
			v.Head = &head
			v.adoptHeadAvatar(&head)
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

// headPipelines are the newest pipelines of the pull requests on their head
// commits and how many ran there, by number. The pipelines are counted by
// pull request and commit in the store, so a busy pull request does not
// leave out the others: one count for those whose head the forge told, of
// their heads only, one for the others, whose newest commit with pipelines
// stands for the head; then one read of the newest of each.
func headPipelines(s StorePipelines, repoID int64, pulls []*model.PullRequest) (map[string]headOf, error) {
	var withSHA, shas, without []string
	shaOf := make(map[string]string, len(pulls))
	for _, pr := range pulls {
		number := string(pr.Index)
		if pr.HeadSHA != "" {
			withSHA = append(withSHA, number)
			shas = append(shas, pr.HeadSHA)
			shaOf[number] = pr.HeadSHA
		} else {
			without = append(without, number)
		}
	}
	type head struct {
		newest int64
		n      int
	}
	newest := make(map[string]head, len(pulls))
	if len(withSHA) > 0 {
		groups, err := s.PipelineGroups(repoID, &model.PipelineQuery{PullRequests: withSHA, Commits: shas, Events: pullEvents})
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			// another pull request's head, as stacked branches share commits
			if shaOf[g.PullRequest] == g.Commit {
				newest[g.PullRequest] = head{newest: g.Newest, n: g.Count}
			}
		}
	}
	if len(without) > 0 {
		groups, err := s.PipelineGroups(repoID, &model.PipelineQuery{PullRequests: without, Events: pullEvents})
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			if h, ok := newest[g.PullRequest]; !ok || g.Newest > h.newest {
				newest[g.PullRequest] = head{newest: g.Newest, n: g.Count}
			}
		}
	}
	heads := make(map[string]headOf, len(newest))
	if len(newest) == 0 {
		return heads, nil
	}
	ids := make([]int64, 0, len(newest))
	for _, h := range newest {
		ids = append(ids, h.newest)
	}
	found, err := s.PipelineFind(repoID, &model.PipelineQuery{IDs: ids, Limit: len(ids)})
	if err != nil {
		return nil, err
	}
	for _, p := range found {
		heads[p.PullRequest] = headOf{newest: p, attempts: newest[p.PullRequest].n}
	}
	return heads, nil
}

// StorePipelines finds pipelines and counts them.
type StorePipelines interface {
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
	PipelineGroups(repoID int64, q *model.PipelineQuery) ([]*model.PipelineGroup, error)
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

// adoptHeadAvatar gives a pull request the picture of its head pipeline's
// author when the forge told none of its own, and only when that author is
// the pull request's: someone else's push does not lend their picture.
func (v *PullView) adoptHeadAvatar(head *PipelineView) {
	if v.AuthorAvatar != "" || v.Author == "" || head == nil || head.Author != v.Author {
		return
	}
	v.AuthorAvatar = head.AuthorAvatar
}

// newPullView is the view of a pull request the forge told of, without its
// CI.
func newPullView(repo *model.Repo, pr *model.PullRequest) PullView {
	number, _ := strconv.ParseInt(string(pr.Index), 10, 64)
	return PullView{
		Repo: repo.FullName, RepoID: repo.ID, Number: number,
		Title: cut(firstLine(pr.Title)), Author: pr.Author, AuthorAvatar: pr.AuthorAvatar, Draft: pr.Draft,
		SourceBranch: pr.SourceBranch, TargetBranch: pr.TargetBranch, HeadSHA: pr.HeadSHA, URL: pr.URL,
		CreatedAt: TimeAt(pr.CreatedAt), UpdatedAt: TimeAt(pr.UpdatedAt),
	}
}

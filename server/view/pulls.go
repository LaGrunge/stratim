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
// Actions page of the UI groups them: the pull requests the store keeps
// (server/pulls), joined with its pipelines.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// Bucket is what a pull request waits for, as its CI tells it.
type Bucket string //	@name	Bucket

// The buckets, in the order the list has them.
const (
	// BucketFixCI: its head pipeline failed, or runs and will, as it is in its group.
	BucketFixCI Bucket = "fix_ci"
	// BucketRerunCI: no pipeline ran on its head, or the one that did was
	// stopped.
	BucketRerunCI Bucket = "rerun_ci"
	// BucketApprove: its head pipeline waits for an approval.
	BucketApprove Bucket = "approve"
	// BucketRunning: its head pipeline runs or waits to, and nobody has to fix it yet.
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
	// MaxPullNumbers are the pull requests a list may be asked of by number.
	MaxPullNumbers = 100
	// A list reads pullsReaders repos at once.
	pullsReaders = 8
)

// PullView is a pull request with the CI of its head commit.
type PullView struct {
	Repo   string `json:"repo"`
	RepoID int64  `json:"repo_id"`
	Number int64  `json:"number"`
	// Title is the forge's title of it: text of whoever wrote it.
	Title string `json:"title"`
	// Tickets are those of the trackers of its repo that its title or its source
	// branch names, 8 at most.
	Tickets []TicketView `json:"tickets,omitempty"`
	Author  string       `json:"author,omitempty"`
	// AuthorAvatar is the URL of the author's picture: the forge's, else
	// that of the head pipeline's author.
	AuthorAvatar string `json:"author_avatar,omitempty"`
	// AuthorBot: the author is a bot, which answers nobody.
	AuthorBot    bool   `json:"author_bot,omitempty"`
	Draft        bool   `json:"draft"`
	SourceBranch string `json:"source_branch,omitempty"`
	// FromFork: SourceBranch is a branch of another repo, which a start by
	// hand cannot run.
	FromFork     bool   `json:"from_fork,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
	// HeadSHA is the whole sha of the newest commit of the pull request.
	HeadSHA string `json:"head_sha,omitempty"`
	// URL is its page on the forge.
	URL       string `json:"url,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// State is open, closed or merged, as its forge tells; unknown when only
	// its pipelines tell of it, or it was open when its repo was last active.
	// Those of a list are open.
	State string `json:"state,omitempty"`
	// SyncedAt is when its forge last told of it as it is here. A new one
	// alone does not change an ETag.
	SyncedAt string `json:"synced_at,omitempty"`
	PullReviewView
	PullTurnView
	Bucket Bucket `json:"bucket"`
	// Since is when it came to its bucket: when its head pipeline was seen to
	// fail while it ran, else finished, or was made; when it was updated if no
	// pipeline ran on its head.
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
	// Code is warming while they are read for the first time: ask again in
	// a moment; forge_unavailable when they were never read, its forge not
	// answering; stale when they, or some of them, were not read for a while:
	// they are listed still, as last read; reviews_stale when only their
	// reviews, or whether they merge, are as they were a while ago, the forge not
	// telling (of one alone its reviews_stale tells); inactive when the repo is
	// not active: its pull requests are not read. history_reading, of people
	// only: those that ended are still being read, who took part in no other is
	// left out until then.
	Code string `json:"code"`
} //	@name	RepoError

// PullList are the open pull requests of repos: those of an author, or all.
type PullList struct {
	Items  []PullView `json:"items"`
	Counts PullCounts `json:"counts"`
	// Moves are the pull requests in scope in which the user who asks has
	// something to do, whatever was asked for: a review they owe, or the move. Not
	// told among them are the repair of a default branch, which HeadList tells,
	// and the pipelines to approve.
	Moves int `json:"moves"`
	// Nobody are those in scope that nobody will move, whatever was asked for:
	// each tells why (orphan).
	Nobody int `json:"nobody,omitempty"`
	// ReviewsUnread are those in scope whose reviews are not read yet, so that
	// more moves may come of them; ReviewsUnsupported those of which the forge
	// tells no reviews.
	ReviewsUnread      int         `json:"reviews_unread,omitempty"`
	ReviewsUnsupported int         `json:"reviews_unsupported,omitempty"`
	Errors             []RepoError `json:"errors,omitempty"`
	// ReviewersSilentAfterS is how long, in seconds, reviewers who were asked
	// may be silent before the group is reviewers_silent.
	ReviewersSilentAfterS int64 `json:"reviewers_silent_after_s"`
	// EventID is the event the list is as it was after.
	EventID int64 `json:"event_id"`
} //	@name	PullList

// Encode gives the list as JSON, and its ETag, which tells whether it changed:
// not with its event, nor with when the forge was asked. It is of many rows:
// they are encoded once for both.
func (l *PullList) Encode() (data []byte, etag string, err error) {
	const none = `{"items":[]`
	frame := *l
	frame.Items, frame.EventID = []PullView{}, 0
	tagged, err := json.Marshal(frame)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.New()
	sum.Write(tagged)
	data = append(data, none[:len(none)-1]...)
	for i := range l.Items {
		item := l.Items[i]
		asked, err := json.Marshal(struct {
			SyncedAt      string `json:"synced_at,omitempty"`
			ReviewsReadAt string `json:"reviews_read_at,omitempty"`
		}{item.SyncedAt, item.ReviewsReadAt})
		if err != nil {
			return nil, "", err
		}
		item.SyncedAt, item.ReviewsReadAt = "", ""
		row, err := json.Marshal(&item)
		if err != nil {
			return nil, "", err
		}
		sum.Write(row)
		if i == 0 {
			data = slices.Grow(data, (len(row)+len(asked))*len(l.Items)) // about as long each
		} else {
			data = append(data, ',')
		}
		if len(asked) > len("{}") {
			// one object of both
			row = append(row[:len(row)-1], ',')
			row = append(row, asked[1:]...)
		}
		data = append(data, row...)
	}
	frame.EventID = l.EventID
	rest, err := json.Marshal(frame)
	if err != nil {
		return nil, "", err
	}
	data = append(data, rest[len(none)-1:]...)
	return data, weakETag(sum.Sum(nil)), nil
}

// PullQuery asks for the open pull requests of repos.
type PullQuery struct {
	// Repos are the repos by id or full name; none for the user's own.
	Repos []string
	// Author is the forge login of an author, in any case and also as @login;
	// "" for every author.
	Author string
	// Person is the forge login of who they are to concern: the author, who has
	// the move, owes a review or awaits an answer, given as Author; "" for all.
	// Who may approve pipelines is not known: none is found for it.
	Person string
	// Numbers are those listed, MaxPullNumbers at most; none for all. One of
	// them not listed is not open.
	Numbers []int64
}

// repoPulls are the open pull requests of a repo with the newest pipelines
// on their heads, as read from the store.
type repoPulls struct {
	// sync tells how far they follow the forge, nil when they were not read
	// from it yet
	sync *model.PullSync
	// reviews tells the same of their reviews
	reviews *model.PullReviewSync
	rows    []pullRow
	// causes are those of the failed steps of the heads
	causes Causes
}

// troubleInactive tells of a repo that is not active: its pull requests are
// not read, and those kept are of before, so none is told open.
const troubleInactive pulls.Trouble = "inactive"

// trouble is what a list tells of the pull requests of the repo at now, none
// when they are as its forge tells them. One that the lists leave out while
// the forge does not tell of it is stale by itself.
func (rp *repoPulls) trouble(repo *model.Repo, now time.Time) pulls.Trouble {
	if !repo.IsActive {
		return troubleInactive
	}
	t := pulls.TroubleOf(rp.sync, now)
	if t == "" && slices.ContainsFunc(rp.rows, func(r pullRow) bool {
		return r.pull.UnlistedAt != 0 && pulls.IsStale(pulls.SyncedOf(r.pull, rp.sync), now)
	}) {
		return pulls.Stale
	}
	if t == "" && pulls.ReviewReadsAreStale(rp.reviews, now) &&
		slices.ContainsFunc(rp.rows, func(r pullRow) bool { return pulls.ReviewsAreStale(rp.reviews, r.pull, now) }) {
		return pulls.ReviewsStale
	}
	return t
}

// pullRow is an open pull request with the newest pipeline on its head,
// nil when none ran there, and how many did.
type pullRow struct {
	pull *model.Pull
	head *model.Pipeline
	n    int
}

// readPulls reads the open pull requests of a repo, none until they were read
// whole from its forge, and their head pipelines with their workflows and
// causes from the store: the reads are six at most, two when the repo has no
// open pull request.
func readPulls(st store.Store, repo *model.Repo, read treeReader) (*repoPulls, int64, error) {
	sync, err := pullSyncOf(st, repo.ID)
	if err != nil {
		return nil, 0, err
	}
	rp := &repoPulls{sync: sync}
	if sync == nil || sync.SeededAt == 0 {
		return rp, asOfNow, nil
	}
	open, err := st.PullsOpen(repo.ID)
	if err != nil {
		return nil, 0, err
	}
	if len(open) == 0 {
		return rp, asOfNow, nil
	}
	if rp.reviews, err = st.PullReviewSync(repo.ID); err != nil {
		return nil, 0, err
	}
	var ids []int64
	for _, pr := range open {
		if pr.HeadPipelineID != 0 {
			ids = append(ids, pr.HeadPipelineID)
		}
	}
	heads := make(map[int64]*model.Pipeline, len(ids))
	if len(ids) > 0 {
		found, err := st.PipelineFind(repo.ID, &model.PipelineQuery{IDs: ids, Limit: len(ids)})
		if err != nil {
			return nil, 0, err
		}
		for _, p := range found {
			heads[p.ID] = p
		}
	}
	rp.rows = make([]pullRow, 0, len(open))
	for _, pr := range open {
		row := pullRow{pull: pr, head: heads[pr.HeadPipelineID]}
		if row.head != nil {
			row.n = pr.Attempts
		}
		rp.rows = append(rp.rows, row)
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

// pullSyncOf tells how far the pull requests of the repo follow its forge,
// nil when they were not read from it yet.
func pullSyncOf(st store.Store, repoID int64) (*model.PullSync, error) {
	sync, err := st.PullSyncGet(repoID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil
	}
	return sync, err
}

// Pulls are the open pull requests of the repos the user may read, with
// the CI of their head commits, as the board keeps them: no forge is asked
// and, once kept, the store is not read but for the user's repos. A repo
// whose pull requests are not told, or not as they are now, is told in
// Errors, the others still are.
func (s *Service) Pulls(_ context.Context, a *Access, q PullQuery) (*PullList, error) {
	if len(q.Numbers) > MaxPullNumbers {
		return nil, Errorf(Invalid, "number: at most %d", MaxPullNumbers)
	}
	eventID, kept := s.Board.Seen()
	if !kept {
		eventID = s.head()
	}
	repos, err := scopeRepos(a, q.Repos)
	if err != nil {
		return nil, err
	}
	me := a.login()
	q.Author, q.Person = loginOf(q.Author), loginOf(q.Person)
	list := &PullList{Items: []PullView{}, ReviewersSilentAfterS: int64(pulls.SilentAfter / time.Second), EventID: eventID}
	type row struct {
		repo *model.Repo
		of   *repoPulls
		pullRow
	}
	var rows []row
	now := time.Now()
	read := make([]*repoPulls, len(repos))
	upTo := make([]int64, len(repos))
	// at once: what is not kept is read of the store
	var reads errgroup.Group
	reads.SetLimit(pullsReaders)
	for i, repo := range repos {
		reads.Go(func() (err error) {
			read[i], upTo[i], err = s.Board.pullsOf(a.Store(), repo)
			return err
		})
	}
	if err := reads.Wait(); err != nil {
		return nil, err
	}
	for i, repo := range repos {
		rp := read[i]
		if kept {
			// the list is as of the oldest event its rows have the changes of
			list.EventID = min(list.EventID, upTo[i])
		}
		if trouble := rp.trouble(repo, now); trouble != "" {
			list.Errors = append(list.Errors, RepoError{Repo: repo.FullName, Code: string(trouble)})
			if trouble == troubleInactive {
				continue
			}
		}
		for _, r := range rp.rows {
			list.Counts.add(bucketOf(r.pull, r.head))
			if pulls.HasMove(r.pull, me) {
				list.Moves++
			}
			if r.pull.Orphan != "" {
				list.Nobody++
			}
			switch r.pull.Reviews {
			case model.PullReviewsRead:
			case model.PullReviewsUnsupported:
				list.ReviewsUnsupported++
			default:
				list.ReviewsUnread++
			}
			if (q.Author == "" || strings.EqualFold(r.pull.Author, q.Author)) && (q.Person == "" || concerns(r.pull, q.Person)) &&
				(len(q.Numbers) == 0 || slices.Contains(q.Numbers, r.pull.Number)) {
				rows = append(rows, row{repo: repo, of: rp, pullRow: r})
			}
		}
	}
	in := pipelineInputs{now: now}
	linksOf := make(map[int64]repoLinks)
	for _, r := range rows {
		if _, ok := linksOf[r.repo.ID]; !ok {
			linksOf[r.repo.ID] = s.links(r.repo)
		}
		in.links, in.causes = linksOf[r.repo.ID], r.of.causes
		v := newPullView(r.repo, r.pull, r.of.sync)
		v.ReviewsStale = pulls.ReviewsAreStale(r.of.reviews, r.pull, now)
		v.Attempt = r.n
		v.Bucket = bucketOf(r.pull, r.head)
		v.Since = TimeAt(r.pull.ForgeUpdatedAt)
		v.Workflows = []WorkflowChip{}
		if r.head != nil {
			in.typical, _ = s.Durations.Cached(r.repo, r.head)
			head := newPipelineView(r.repo, r.head, in)
			v.Head = &head
			v.adoptHead(&head)
			v.Since = sinceOf(r.pull, r.head)
			v.Workflows = chipsOf(r.head.Workflows)
		}
		list.Items = append(list.Items, v)
	}
	sortPulls(list.Items)
	return list, nil
}

// failingAt is since when p, the head pipeline of the pull request, fails, which
// was seen while it ran; 0 when it was not, or the pull request has no row.
func failingAt(row *model.Pull, p *model.Pipeline) int64 {
	if row == nil || row.HeadPipelineID != p.ID {
		return 0
	}
	if ci := pulls.CIOf(p.Status); ci != pulls.CIRunning && ci != pulls.CIRed {
		return 0 // ended since the row was read
	}
	return row.HeadFailingAt
}

// bucketOf is the bucket of a pull request, nil when it has no row, whose head
// pipeline is p, nil when none ran on its head.
func bucketOf(row *model.Pull, p *model.Pipeline) Bucket {
	if p == nil {
		return BucketRerunCI
	}
	if failingAt(row, p) != 0 {
		return BucketFixCI
	}
	switch pulls.CIOf(p.Status) {
	case pulls.CIRed:
		return BucketFixCI
	case pulls.CIBlocked:
		return BucketApprove
	case pulls.CIRunning:
		return BucketRunning
	case pulls.CIGreen:
		return BucketGreen
	default:
		return BucketRerunCI
	}
}

// sinceOf is when a pull request came to the bucket its head pipeline puts
// it in.
func sinceOf(row *model.Pull, p *model.Pipeline) string {
	if at := failingAt(row, p); at != 0 {
		return TimeAt(at)
	}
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

// adoptHead gives a pull request what its head pipeline tells and the forge's
// list may leave out: that it is from a fork, and the picture of the
// pipeline's author when the forge told none, and only when that author is
// the pull request's: someone else's push does not lend their picture.
func (v *PullView) adoptHead(head *PipelineView) {
	if head == nil {
		return
	}
	v.FromFork = v.FromFork || head.FromFork
	if v.AuthorAvatar != "" || v.Author == "" || head.Author != v.Author {
		return
	}
	v.AuthorAvatar = head.AuthorAvatar
}

// newPullView is the view of a pull request without its CI, those of its repo
// read as sync tells. Whether one is open still is unknown once its repo is
// not active.
func newPullView(repo *model.Repo, pr *model.Pull, sync *model.PullSync) PullView {
	state := string(pr.State)
	if !repo.IsActive && pr.State == model.PullOpen {
		state = PullStateUnknown
	}
	v := PullView{
		Repo: repo.FullName, RepoID: repo.ID, Number: pr.Number,
		Title: cut(firstLine(pr.Title)), Author: pr.Author, AuthorAvatar: pr.AuthorAvatar, AuthorBot: pr.ByBot(), Draft: pr.Draft,
		SourceBranch: pr.HeadRef, FromFork: pr.FromFork, TargetBranch: pr.BaseRef, HeadSHA: pr.HeadSHA, URL: pr.URL,
		CreatedAt: TimeAt(pr.CreatedAt), UpdatedAt: TimeAt(pr.ForgeUpdatedAt),
		State: state, SyncedAt: TimeAt(pulls.SyncedOf(pr, sync)), PullReviewView: newPullReviewView(pr),
	}
	if repo.IsActive {
		v.PullTurnView, v.Tickets = newPullTurnView(pr), ticketViews(pr.Tickets)
	}
	return v
}

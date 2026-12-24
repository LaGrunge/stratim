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

package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/common"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// A query asks for snapshotsAtOnce pull requests: some 5 of the 5000
	// points a token has an hour.
	snapshotsAtOnce = 10
	// The threads and events of a pull request past the first page are asked
	// for page by page, for snapshotMaxPages more; the oldest events and the
	// last threads past those are not told.
	snapshotMaxPages = 10
	// The pages of open pull requests whose merge state is asked for at most, of
	// mergesPerPage; as few as mergesPageMin when more are too heavy.
	mergesMaxPages = 50
	mergesPerPage  = 100
	mergesPageMin  = 10
	// The comments of a thread the first page has: the last ones.
	threadComments = 50
	// The most requested reviewers GitHub tells at once.
	requestsAtOnce = 100
)

const (
	graphUser    = `__typename login avatarUrl`
	graphMerge   = `mergeable mergeStateStatus baseRef{id}`
	graphAsked   = `requestedReviewer{__typename ... on User{login avatarUrl} ... on Mannequin{login avatarUrl} ... on Bot{login avatarUrl} ... on Team{combinedSlug avatarUrl}}`
	graphReview  = `pageInfo{hasNextPage endCursor} nodes{id isResolved resolvedBy{login} path line comments(last:50){totalCount nodes{` + graphComment + `}}}`
	graphComment = `author{` + graphUser + `} publishedAt state url`
	graphEvents  = `itemTypes:[HEAD_REF_FORCE_PUSHED_EVENT,READY_FOR_REVIEW_EVENT,CONVERT_TO_DRAFT_EVENT,REVIEW_REQUESTED_EVENT,REVIEW_REQUEST_REMOVED_EVENT,PULL_REQUEST_REVIEW,REVIEW_DISMISSED_EVENT,CLOSED_EVENT,REOPENED_EVENT,ISSUE_COMMENT]`
	graphEvent   = `pageInfo{hasPreviousPage startCursor} nodes{__typename
 ... on HeadRefForcePushedEvent{createdAt actor{` + graphUser + `}}
 ... on ReadyForReviewEvent{createdAt actor{` + graphUser + `}}
 ... on ConvertToDraftEvent{createdAt actor{` + graphUser + `}}
 ... on ReviewRequestedEvent{createdAt actor{` + graphUser + `} ` + graphAsked + `}
 ... on ReviewRequestRemovedEvent{createdAt actor{` + graphUser + `} ` + graphAsked + `}
 ... on PullRequestReview{id state submittedAt body author{` + graphUser + `} authorAssociation}
 ... on ReviewDismissedEvent{createdAt actor{` + graphUser + `} previousReviewState review{id author{` + graphUser + `}}}
 ... on ClosedEvent{createdAt actor{` + graphUser + `}}
 ... on ReopenedEvent{createdAt actor{` + graphUser + `}}
 ... on IssueComment{createdAt body author{` + graphUser + `} authorAssociation}}`

	graphPull = `fragment pull on PullRequest{number title state isDraft url createdAt updatedAt closedAt mergedAt
 headRefOid headRefName isCrossRepository baseRefName author{` + graphUser + `} ` + graphMerge + `
 commits(last:1){nodes{commit{oid committedDate}}}
 reviewRequests(first:100){totalCount nodes{` + graphAsked + `}}
 timelineItems(last:100,` + graphEvents + `){` + graphEvent + `}
 reviewThreads(first:50){` + graphReview + `}}`

	graphMerges = `query($owner:String!,$name:String!,$first:Int!,$after:String){` + graphRate + ` repository(owner:$owner,name:$name){databaseId
 pullRequests(states:OPEN,first:$first,after:$after){pageInfo{hasNextPage endCursor} nodes{number headRefOid ` + graphMerge + `}}}}`
	graphUp          = `query($owner:String!,$name:String!){` + graphRate + ` repository(owner:$owner,name:$name){databaseId}}`
	graphFirst       = `query($ids:[ID!]!){` + graphRate + ` nodes(ids:$ids){... on PullRequestReviewThread{id comments(first:1){nodes{` + graphComment + `}}}}}`
	graphMoreThreads = `query($owner:String!,$name:String!,$number:Int!,$cursor:String){` + graphRate + ` repository(owner:$owner,name:$name){
 pullRequest(number:$number){reviewThreads(first:50,after:$cursor){` + graphReview + `}}}}`
	graphMoreEvents = `query($owner:String!,$name:String!,$number:Int!,$cursor:String){` + graphRate + ` repository(owner:$owner,name:$name){
 pullRequest(number:$number){timelineItems(last:100,before:$cursor,` + graphEvents + `){` + graphEvent + `}}}}`
)

var (
	_ forge.PullSnapshotter = (*client)(nil)
	_ forge.HookUpdater     = (*client)(nil)
)

type graphActor struct {
	Typename     string `json:"__typename"`
	Login        string `json:"login"`
	AvatarURL    string `json:"avatarUrl"`
	CombinedSlug string `json:"combinedSlug"` // of a team
}

// user is the account, one without a login when it was deleted. A bot has the
// login REST tells.
func (a *graphActor) user() forge_types.PullUser {
	if a == nil {
		return forge_types.PullUser{}
	}
	u := forge_types.PullUser{Login: a.Login, Avatar: a.AvatarURL, Bot: a.Typename == "Bot"}
	if u.Bot && !strings.HasSuffix(u.Login, "[bot]") {
		u.Login += "[bot]"
	}
	return u
}

// reviewer is who a review is requested of. A team the token may not read is
// not told.
func (a *graphActor) reviewer() forge_types.PullReviewer {
	if a != nil && a.CombinedSlug != "" {
		return forge_types.PullReviewer{Login: a.CombinedSlug, Avatar: a.AvatarURL, Team: true}
	}
	return forge_types.PullReviewer{PullUser: a.user()}
}

type graphPage struct {
	HasNextPage     bool   `json:"hasNextPage"`
	EndCursor       string `json:"endCursor"`
	HasPreviousPage bool   `json:"hasPreviousPage"`
	StartCursor     string `json:"startCursor"`
}

type graphMergeable struct {
	Mergeable        string    `json:"mergeable"`
	MergeStateStatus string    `json:"mergeStateStatus"`
	BaseRef          *struct{} `json:"baseRef"`
}

func (m *graphMergeable) merge() forge_types.PullMerge {
	told := forge_types.PullMerge{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown, BaseGone: m.BaseRef == nil}
	switch m.Mergeable {
	case "MERGEABLE":
		told.Mergeable = model.PullMergeableYes
	case "CONFLICTING":
		told.Mergeable = model.PullMergeableNo
	default:
		return told
	}
	told.MergeState = PullMergeStateOf(m.MergeStateStatus)
	return told
}

type graphThreads struct {
	PageInfo graphPage      `json:"pageInfo"`
	Nodes    []*graphThread `json:"nodes"`
}

type graphThread struct {
	ID         string      `json:"id"`
	IsResolved bool        `json:"isResolved"`
	ResolvedBy *graphActor `json:"resolvedBy"`
	Path       string      `json:"path"`
	Line       int64       `json:"line"`
	Comments   struct {
		TotalCount int                  `json:"totalCount"`
		Nodes      []graphThreadComment `json:"nodes"`
	} `json:"comments"`
}

type graphThreadComment struct {
	Author      *graphActor `json:"author"`
	PublishedAt time.Time   `json:"publishedAt"`
	State       string      `json:"state"`
	URL         string      `json:"url"`
}

type graphTimeline struct {
	PageInfo graphPage `json:"pageInfo"`
	Nodes    []struct {
		Typename            string      `json:"__typename"`
		ID                  string      `json:"id"`
		CreatedAt           time.Time   `json:"createdAt"`
		SubmittedAt         time.Time   `json:"submittedAt"`
		Actor               *graphActor `json:"actor"`
		Author              *graphActor `json:"author"`
		AuthorAssociation   string      `json:"authorAssociation"`
		RequestedReviewer   *graphActor `json:"requestedReviewer"`
		State               string      `json:"state"`
		PreviousReviewState string      `json:"previousReviewState"`
		Body                string      `json:"body"`
		Review              *struct {
			ID     string      `json:"id"`
			Author *graphActor `json:"author"`
		} `json:"review"`
	} `json:"nodes"`
}

type graphPullRequest struct {
	Number      int64       `json:"number"`
	Title       string      `json:"title"`
	State       string      `json:"state"`
	IsDraft     bool        `json:"isDraft"`
	URL         string      `json:"url"`
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
	ClosedAt    time.Time   `json:"closedAt"`
	MergedAt    time.Time   `json:"mergedAt"`
	HeadRefOid  string      `json:"headRefOid"`
	HeadRefName string      `json:"headRefName"`
	FromFork    bool        `json:"isCrossRepository"`
	BaseRefName string      `json:"baseRefName"`
	Author      *graphActor `json:"author"`
	graphMergeable
	Commits struct {
		Nodes []struct {
			Commit struct {
				Oid           string    `json:"oid"`
				CommittedDate time.Time `json:"committedDate"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	ReviewRequests struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			RequestedReviewer *graphActor `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	TimelineItems graphTimeline `json:"timelineItems"`
	ReviewThreads graphThreads  `json:"reviewThreads"`
}

// PullSnapshots are the pull requests of the repo with the numbers, with their
// reviews (forge.PullSnapshotter).
func (c *client) PullSnapshots(ctx context.Context, u *model.User, r *model.Repo, numbers []int64) (*forge_types.PullSnapshots, forge_types.CallBudget, error) {
	g, err := c.newGraph(ctx, common.UserToken(ctx, r, u))
	if err != nil {
		return new(forge_types.PullSnapshots), forge_types.CallBudget{}, err
	}
	all := new(snapshots)
	for batch := range slices.Chunk(numbers, snapshotsAtOnce) {
		if err = g.snapshots(ctx, r, batch, all); err != nil {
			break
		}
	}
	return &all.PullSnapshots, g.budget, err
}

// snapshots is an answer as it is put together.
type snapshots struct {
	forge_types.PullSnapshots
	// up tells GitHub answers of the repo: what it does not is the query's.
	up bool
}

// snapshots asks for the pull requests at once, or, when that is too heavy for
// GitHub, for each half of them. One that is so by itself is a failure of that
// one, if GitHub answers at all.
func (g *graph) snapshots(ctx context.Context, r *model.Repo, numbers []int64, all *snapshots) error {
	err := g.snapshotsAtOnce(ctx, r, numbers, all)
	switch {
	case !errors.Is(err, errTooHeavy):
		return err
	case len(numbers) == 1:
		if !all.up {
			if upErr := g.answers(ctx, r); upErr != nil {
				return upErr
			}
			all.up = true
		}
		all.Fail(numbers[0], err)
		return nil
	}
	half := len(numbers) / 2 //nolint:mnd
	if err := g.snapshots(ctx, r, numbers[:half], all); err != nil {
		return err
	}
	return g.snapshots(ctx, r, numbers[half:], all)
}

// answers asks for next to nothing of the repo: an error when GitHub does not
// answer.
func (g *graph) answers(ctx context.Context, r *model.Repo) error {
	var data struct {
		Repository *graphRepo `json:"repository"`
	}
	errs, err := g.query(ctx, graphUp, map[string]any{"owner": r.Owner, "name": r.Name}, &data)
	if err == nil && data.Repository == nil {
		err = repoError(errs)
	}
	return err
}

func (g *graph) snapshotsAtOnce(ctx context.Context, r *model.Repo, numbers []int64, all *snapshots) error {
	var query strings.Builder
	query.WriteString("query($owner:String!,$name:String!){" + graphRate + " repository(owner:$owner,name:$name){databaseId}")
	query.WriteString(" pulls:repository(owner:$owner,name:$name){")
	for _, number := range numbers {
		fmt.Fprintf(&query, " p%d:pullRequest(number:%d){...pull}", number, number)
	}
	query.WriteString("}}\n" + graphPull)

	var data struct {
		Repository *graphRepo                   `json:"repository"`
		Pulls      map[string]*graphPullRequest `json:"pulls"`
	}
	errs, err := g.query(ctx, query.String(), map[string]any{"owner": r.Owner, "name": r.Name}, &data)
	if err != nil {
		return err
	}
	if data.Repository == nil {
		return repoError(errs)
	}
	all.up = true
	for _, number := range numbers {
		field := fmt.Sprintf("p%d", number)
		pr := data.Pulls[field]
		err := pullErrorOf(errs, field, pr != nil)
		if err == nil {
			err = g.rest(ctx, r, pr)
		}
		_, ofPull := errors.AsType[*graphError](err)
		switch {
		case err == nil:
			if n := pr.ReviewRequests.TotalCount; n > requestsAtOnce {
				log.Warn().Str("repo", r.FullName).Int64("pull", number).Int("requested", n).Msg("github: more reviews are requested of a pull request than are read")
			}
			all.Told = append(all.Told, pr.snapshot(data.Repository.id()))
		case errors.Is(err, forge_types.ErrPullRequestNotFound):
			all.Missing = append(all.Missing, number)
		case errors.Is(err, forge_types.ErrRateLimited) || !ofPull && !errors.Is(err, errTooHeavy):
			return err
		default:
			all.Fail(number, err)
		}
	}
	return nil
}

type graphRepo struct {
	DatabaseID int64 `json:"databaseId"`
}

func (r *graphRepo) id() model.ForgeRemoteID {
	return model.ForgeRemoteID(fmt.Sprint(r.DatabaseID))
}

// repoError is why an answer tells no repo.
func repoError(errs []*graphError) error {
	for _, e := range errs {
		if e.Type != "NOT_FOUND" {
			return e
		}
	}
	return forge_types.ErrRepoNotFound
}

// errNotTold is a pull request GitHub gave neither nor told why.
var errNotTold = &graphError{Message: "the pull request is not told"}

// pullErrorOf is why the pull request of the field is not told, or not whole:
// types.ErrPullRequestNotFound only when GitHub says it is not there. A reviewer
// the token may not read is no error.
func pullErrorOf(errs []*graphError, field string, told bool) error {
	for _, e := range errs {
		switch {
		case !e.at(field) || e.at("requestedReviewer"):
		case e.Type == "NOT_FOUND" && e.is(field):
			return forge_types.ErrPullRequestNotFound
		default:
			return e
		}
	}
	if !told {
		return errNotTold
	}
	return nil
}

// rest asks for the threads and the events past the first page, and for how the
// long threads began.
func (g *graph) rest(ctx context.Context, r *model.Repo, pr *graphPullRequest) error {
	var data struct {
		Repository *struct {
			PullRequest *struct {
				TimelineItems graphTimeline `json:"timelineItems"`
				ReviewThreads graphThreads  `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	ask := func(query, cursor string) error {
		data.Repository = nil
		errs, err := g.query(ctx, query, map[string]any{"owner": r.Owner, "name": r.Name, "number": pr.Number, "cursor": cursor}, &data)
		switch {
		case err != nil:
			return err
		case data.Repository == nil:
			return repoError(errs)
		}
		return pullErrorOf(errs, "pullRequest", data.Repository.PullRequest != nil)
	}
	for page, n := pr.ReviewThreads.PageInfo, 0; page.HasNextPage && n < snapshotMaxPages; n++ {
		if err := ask(graphMoreThreads, page.EndCursor); err != nil {
			return err
		}
		more := data.Repository.PullRequest.ReviewThreads
		pr.ReviewThreads.Nodes = append(pr.ReviewThreads.Nodes, more.Nodes...)
		page = more.PageInfo
	}
	for page, n := pr.TimelineItems.PageInfo, 0; page.HasPreviousPage && n < snapshotMaxPages; n++ {
		if err := ask(graphMoreEvents, page.StartCursor); err != nil {
			return err
		}
		more := data.Repository.PullRequest.TimelineItems
		pr.TimelineItems.Nodes = append(more.Nodes, pr.TimelineItems.Nodes...)
		page = more.PageInfo
	}
	return g.firstComments(ctx, pr.ReviewThreads.Nodes)
}

// firstComments puts the first comment before the last ones of the threads that
// have more.
func (g *graph) firstComments(ctx context.Context, threads []*graphThread) error {
	long := make(map[string]*graphThread)
	var ids []string
	for _, t := range threads {
		if t != nil && len(t.Comments.Nodes) >= threadComments && t.Comments.TotalCount > len(t.Comments.Nodes) {
			long[t.ID] = t
			ids = append(ids, t.ID)
		}
	}
	for ids := range slices.Chunk(ids, 100) { //nolint:mnd // the most GitHub takes
		var data struct {
			Nodes []*graphThread `json:"nodes"`
		}
		errs, err := g.query(ctx, graphFirst, map[string]any{"ids": ids}, &data)
		if err != nil {
			return err
		}
		if len(errs) > 0 {
			return errs[0]
		}
		for _, first := range data.Nodes {
			if first == nil || long[first.ID] == nil {
				continue
			}
			t := long[first.ID]
			t.Comments.Nodes = append(first.Comments.Nodes, t.Comments.Nodes...)
		}
	}
	return nil
}

func (pr *graphPullRequest) snapshot(repo model.ForgeRemoteID) *forge_types.PullSnapshot {
	author := pr.Author.user()
	told := &forge_types.PullSnapshot{
		PullRequest: forge_types.PullRequest{
			PullRequest: model.PullRequest{
				Index: model.ForgeRemoteID(fmt.Sprint(pr.Number)), Title: pr.Title, Author: author.Login, Draft: pr.IsDraft,
				HeadSHA: pr.HeadRefOid, SourceBranch: pr.HeadRefName, FromFork: pr.FromFork, TargetBranch: pr.BaseRefName, URL: pr.URL,
				CreatedAt: unixTime(pr.CreatedAt), UpdatedAt: unixTime(pr.UpdatedAt),
			},
			State: model.PullState(strings.ToLower(pr.State)), ClosedAt: unixTime(pr.ClosedAt), MergedAt: unixTime(pr.MergedAt),
			BaseRepoID: repo, AuthorBot: author.Bot,
			// REST has another picture of the author, and an author where an
			// account was deleted
			Partial: true,
		},
		PullMerge: pr.merge(),
		Events:    pr.TimelineItems.events(),
		Threads:   pr.ReviewThreads.threads(),
	}
	if commits := pr.Commits.Nodes; len(commits) > 0 && commits[0].Commit.Oid == pr.HeadRefOid {
		told.HeadCommittedAt = unixTime(commits[0].Commit.CommittedDate)
	}
	for _, asked := range pr.ReviewRequests.Nodes {
		if who := asked.RequestedReviewer.reviewer(); who.Login != "" {
			told.Requested = append(told.Requested, who)
		}
	}
	return told
}

func (t *graphTimeline) events() []forge_types.PullEvent {
	// a review that was dismissed tells no more what it was
	dismissed := make(map[string]model.PullReviewState)
	for _, n := range t.Nodes {
		if n.Typename == "ReviewDismissedEvent" && n.Review != nil {
			dismissed[n.Review.ID] = reviewStateOf(n.PreviousReviewState)
		}
	}
	events := make([]forge_types.PullEvent, 0, len(t.Nodes))
	for _, n := range t.Nodes {
		e := forge_types.PullEvent{At: unixTime(n.CreatedAt), Actor: n.Actor.user()}
		switch n.Typename {
		case "HeadRefForcePushedEvent":
			e.Kind = forge_types.PullEventForcePush
		case "ReadyForReviewEvent":
			e.Kind = forge_types.PullEventReady
		case "ConvertToDraftEvent":
			e.Kind = forge_types.PullEventDraft
		case "ReviewRequestedEvent":
			e.Kind, e.Subject = forge_types.PullEventRequested, n.RequestedReviewer.reviewer()
		case "ReviewRequestRemovedEvent":
			e.Kind, e.Subject = forge_types.PullEventUnrequested, n.RequestedReviewer.reviewer()
		case "PullRequestReview":
			e.Kind, e.State, e.Dismissed = forge_types.PullEventReview, reviewStateOf(n.State), dismissed[n.ID]
			e.At = unixTime(n.SubmittedAt)
			if e.State == "" {
				continue // not submitted: only who writes it is to see it
			}
		case "ReviewDismissedEvent":
			e.Kind, e.State = forge_types.PullEventDismissed, reviewStateOf(n.PreviousReviewState)
			if n.Review != nil {
				e.Subject.PullUser = n.Review.Author.user()
			}
		case "ClosedEvent":
			e.Kind = forge_types.PullEventClosed
		case "ReopenedEvent":
			e.Kind = forge_types.PullEventReopened
		case "IssueComment":
			e.Kind = forge_types.PullEventComment
		default:
			continue
		}
		if n.Author != nil {
			e.Actor = n.Author.user()
		}
		e.Body = n.Body
		e.Maintainer = slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, n.AuthorAssociation)
		events = append(events, e)
	}
	return events
}

// reviewStateOf translates the state of a review, "" for one not submitted.
func reviewStateOf(state string) model.PullReviewState {
	switch state {
	case "APPROVED":
		return model.PullReviewApproved
	case "CHANGES_REQUESTED":
		return model.PullReviewChangesRequested
	case "COMMENTED":
		return model.PullReviewCommented
	case "DISMISSED":
		return model.PullReviewDismissed
	default: // PENDING
		return ""
	}
}

func (t *graphThreads) threads() []forge_types.PullThread {
	threads := make([]forge_types.PullThread, 0, len(t.Nodes))
	for _, n := range t.Nodes {
		if n == nil {
			continue
		}
		thread := forge_types.PullThread{
			ID: n.ID, Path: n.Path, Line: n.Line, Resolved: n.IsResolved, ResolvedBy: n.ResolvedBy.user().Login, Total: n.Comments.TotalCount,
		}
		for _, c := range n.Comments.Nodes {
			if c.State == "PENDING" || c.PublishedAt.IsZero() {
				thread.Total-- // not published: only who writes it is to see it
				continue
			}
			if thread.URL == "" {
				thread.URL = c.URL
			}
			thread.Comments = append(thread.Comments, forge_types.PullComment{Author: c.Author.user(), At: unixTime(c.PublishedAt)})
		}
		if len(thread.Comments) > 0 {
			threads = append(threads, thread)
		}
	}
	return threads
}

func unixTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// PullMerges tells of each open pull request of the repo whether it merges
// (forge.PullSnapshotter).
func (c *client) PullMerges(ctx context.Context, u *model.User, r *model.Repo) ([]forge_types.PullMergeOf, forge_types.CallBudget, error) {
	g, err := c.newGraph(ctx, common.UserToken(ctx, r, u))
	if err != nil {
		return nil, forge_types.CallBudget{}, err
	}
	var all []forge_types.PullMergeOf
	first := mergesPerPage
	variables := map[string]any{"owner": r.Owner, "name": r.Name}
	for page := 0; page < mergesMaxPages; {
		var data struct {
			Repository *struct {
				graphRepo
				PullRequests struct {
					PageInfo graphPage `json:"pageInfo"`
					Nodes    []*struct {
						Number     int64  `json:"number"`
						HeadRefOid string `json:"headRefOid"`
						graphMergeable
					} `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"repository"`
		}
		variables["first"] = first
		errs, err := g.query(ctx, graphMerges, variables, &data)
		if errors.Is(err, errTooHeavy) && first/2 >= mergesPageMin {
			first /= 2
			continue
		}
		switch {
		case err != nil:
			return all, g.budget, err
		case data.Repository == nil:
			return all, g.budget, repoError(errs)
		case r.ForgeRemoteID.IsValid() && data.Repository.id() != r.ForgeRemoteID:
			return nil, g.budget, fmt.Errorf("%w: the name is another repo's now", forge_types.ErrRepoNotFound)
		}
		failed := make(map[int]bool)
		for _, e := range errs {
			node, ok := e.node()
			if !ok {
				return all, g.budget, e // of all of them
			}
			failed[node] = true
			log.Debug().Err(e).Str("repo", r.FullName).Msg("github: whether a pull request merges is not told")
		}
		pulls := data.Repository.PullRequests
		for i, n := range pulls.Nodes {
			if n != nil && !failed[i] {
				all = append(all, forge_types.PullMergeOf{Number: n.Number, HeadSHA: n.HeadRefOid, PullMerge: n.merge()})
			}
		}
		if !pulls.PageInfo.HasNextPage {
			break
		}
		variables["after"] = pulls.PageInfo.EndCursor
		page++
	}
	return all, g.budget, nil
}

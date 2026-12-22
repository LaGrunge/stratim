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
	// The pages of open pull requests whose merge state is asked for at most.
	mergesMaxPages = 50
)

const (
	graphUser   = `__typename login avatarUrl`
	graphMerge  = `mergeable mergeStateStatus baseRef{id}`
	graphAsked  = `requestedReviewer{__typename ... on User{login avatarUrl} ... on Mannequin{login avatarUrl} ... on Bot{login avatarUrl} ... on Team{combinedSlug avatarUrl}}`
	graphThread = `pageInfo{hasNextPage endCursor} nodes{id isResolved resolvedBy{login} path line comments(last:50){totalCount nodes{author{` + graphUser + `} publishedAt state url}}}`
	graphEvents = `itemTypes:[HEAD_REF_FORCE_PUSHED_EVENT,READY_FOR_REVIEW_EVENT,CONVERT_TO_DRAFT_EVENT,REVIEW_REQUESTED_EVENT,REVIEW_REQUEST_REMOVED_EVENT,PULL_REQUEST_REVIEW,REVIEW_DISMISSED_EVENT,ISSUE_COMMENT]`
	graphEvent  = `pageInfo{hasPreviousPage startCursor} nodes{__typename
 ... on HeadRefForcePushedEvent{createdAt actor{` + graphUser + `}}
 ... on ReadyForReviewEvent{createdAt actor{` + graphUser + `}}
 ... on ConvertToDraftEvent{createdAt actor{` + graphUser + `}}
 ... on ReviewRequestedEvent{createdAt actor{` + graphUser + `} ` + graphAsked + `}
 ... on ReviewRequestRemovedEvent{createdAt actor{` + graphUser + `} ` + graphAsked + `}
 ... on PullRequestReview{id state submittedAt body author{` + graphUser + `} authorAssociation}
 ... on ReviewDismissedEvent{createdAt previousReviewState review{id}}
 ... on IssueComment{createdAt body author{` + graphUser + `} authorAssociation}}`

	graphPull = `fragment pull on PullRequest{number title state isDraft url createdAt updatedAt closedAt mergedAt
 headRefOid headRefName baseRefName author{` + graphUser + `} ` + graphMerge + `
 commits(last:1){nodes{commit{oid committedDate}}}
 reviewRequests(first:50){nodes{` + graphAsked + `}}
 timelineItems(last:100,` + graphEvents + `){` + graphEvent + `}
 reviewThreads(first:50){` + graphThread + `}}`

	graphMerges = `query($owner:String!,$name:String!,$after:String){` + graphRate + ` repository(owner:$owner,name:$name){databaseId
 pullRequests(states:OPEN,first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{number headRefOid ` + graphMerge + `}}}}`
	graphMoreThreads = `query($owner:String!,$name:String!,$number:Int!,$cursor:String){` + graphRate + ` repository(owner:$owner,name:$name){
 pullRequest(number:$number){reviewThreads(first:50,after:$cursor){` + graphThread + `}}}}`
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
		return forge_types.PullReviewer{PullUser: forge_types.PullUser{Login: a.CombinedSlug, Avatar: a.AvatarURL}, Team: true}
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
	PageInfo graphPage `json:"pageInfo"`
	Nodes    []struct {
		ID         string      `json:"id"`
		IsResolved bool        `json:"isResolved"`
		ResolvedBy *graphActor `json:"resolvedBy"`
		Path       string      `json:"path"`
		Line       int64       `json:"line"`
		Comments   struct {
			TotalCount int `json:"totalCount"`
			Nodes      []struct {
				Author      *graphActor `json:"author"`
				PublishedAt time.Time   `json:"publishedAt"`
				State       string      `json:"state"`
				URL         string      `json:"url"`
			} `json:"nodes"`
		} `json:"comments"`
	} `json:"nodes"`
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
			ID string `json:"id"`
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
		Nodes []struct {
			RequestedReviewer *graphActor `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	TimelineItems graphTimeline `json:"timelineItems"`
	ReviewThreads graphThreads  `json:"reviewThreads"`
}

// PullSnapshots are the pull requests of the repo with the numbers, with their
// reviews (forge.PullSnapshotter).
func (c *client) PullSnapshots(ctx context.Context, u *model.User, r *model.Repo, numbers []int64) ([]*forge_types.PullSnapshot, forge_types.CallBudget, error) {
	g, err := c.newGraph(ctx, common.UserToken(ctx, r, u))
	if err != nil {
		return nil, forge_types.CallBudget{}, err
	}
	var all []*forge_types.PullSnapshot
	for batch := range slices.Chunk(numbers, snapshotsAtOnce) {
		var told []*forge_types.PullSnapshot
		told, err = g.snapshots(ctx, r, batch)
		all = append(all, told...)
		if err != nil {
			break
		}
	}
	return all, g.budget, errors.Join(append(g.failed, err)...)
}

// snapshots asks for the pull requests at once, or, when that takes GitHub too
// long, for each half of them. Its error is of the calls; those of single pull
// requests are kept in failed.
func (g *graph) snapshots(ctx context.Context, r *model.Repo, numbers []int64) ([]*forge_types.PullSnapshot, error) {
	told, err := g.snapshotsAtOnce(ctx, r, numbers)
	if !errors.Is(err, errTooHeavy) || len(told) > 0 || len(numbers) == 1 {
		return told, err
	}
	half := len(numbers) / 2
	if told, err = g.snapshots(ctx, r, numbers[:half]); err != nil {
		return told, err
	}
	rest, err := g.snapshots(ctx, r, numbers[half:])
	return append(told, rest...), err
}

func (g *graph) snapshotsAtOnce(ctx context.Context, r *model.Repo, numbers []int64) ([]*forge_types.PullSnapshot, error) {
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
		return nil, err
	}
	if data.Repository == nil {
		return nil, repoError(errs)
	}
	var told []*forge_types.PullSnapshot
	for _, number := range numbers {
		field := fmt.Sprintf("p%d", number)
		pr, err := data.Pulls[field], pullErrorOf(errs, field)
		if err == nil && pr != nil {
			err = g.rest(ctx, r, pr)
		}
		_, ofPull := errors.AsType[*graphError](err)
		switch {
		case errors.Is(err, forge_types.ErrPullRequestNotFound):
			// gone meanwhile
		case err != nil && (!ofPull || errors.Is(err, forge_types.ErrRateLimited)):
			return told, err
		case err != nil:
			g.failed = append(g.failed, fmt.Errorf("pull request %d: %w", number, err))
		case pr != nil:
			told = append(told, pr.snapshot(data.Repository.id()))
		}
	}
	return told, nil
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

// pullErrorOf is the error of the pull request of the field, nil when it was
// told, or is not there. A reviewer the token may not read is no error.
func pullErrorOf(errs []*graphError, field string) error {
	for _, e := range errs {
		if e.at(field) && !e.at("requestedReviewer") && (e.Type != "NOT_FOUND" || len(e.Path) > 2) {
			return e
		}
	}
	return nil
}

// rest asks for the threads and the events past the first page.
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
		if err == nil {
			err = pullErrorOf(errs, "pullRequest")
		}
		if err == nil && (data.Repository == nil || data.Repository.PullRequest == nil) {
			err = forge_types.ErrPullRequestNotFound
		}
		return err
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
	return nil
}

func (pr *graphPullRequest) snapshot(repo model.ForgeRemoteID) *forge_types.PullSnapshot {
	author := pr.Author.user()
	told := &forge_types.PullSnapshot{
		PullRequest: forge_types.PullRequest{
			PullRequest: model.PullRequest{
				Index: model.ForgeRemoteID(fmt.Sprint(pr.Number)), Title: pr.Title, Author: author.Login, Draft: pr.IsDraft,
				HeadSHA: pr.HeadRefOid, SourceBranch: pr.HeadRefName, TargetBranch: pr.BaseRefName, URL: pr.URL,
				CreatedAt: unixTime(pr.CreatedAt), UpdatedAt: unixTime(pr.UpdatedAt),
			},
			State: model.PullState(strings.ToLower(pr.State)), ClosedAt: unixTime(pr.ClosedAt), MergedAt: unixTime(pr.MergedAt),
			BaseRepoID: repo,
			// REST has another picture of the author, and an author where an
			// account was deleted
			Partial: true,
		},
		AuthorBot: author.Bot,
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
	variables := map[string]any{"owner": r.Owner, "name": r.Name}
	for range mergesMaxPages {
		var data struct {
			Repository *struct {
				graphRepo
				PullRequests struct {
					PageInfo graphPage `json:"pageInfo"`
					Nodes    []struct {
						Number     int64  `json:"number"`
						HeadRefOid string `json:"headRefOid"`
						graphMergeable
					} `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"repository"`
		}
		errs, err := g.query(ctx, graphMerges, variables, &data)
		switch {
		case err != nil:
			return all, g.budget, err
		case data.Repository == nil:
			return all, g.budget, repoError(errs)
		case len(errs) > 0:
			return all, g.budget, errs[0]
		case r.ForgeRemoteID.IsValid() && data.Repository.id() != r.ForgeRemoteID:
			return nil, g.budget, fmt.Errorf("%w: the name is another repo's now", forge_types.ErrRepoNotFound)
		}
		page := data.Repository.PullRequests
		for _, n := range page.Nodes {
			all = append(all, forge_types.PullMergeOf{Number: n.Number, HeadSHA: n.HeadRefOid, PullMerge: n.merge()})
		}
		if !page.PageInfo.HasNextPage {
			break
		}
		variables["after"] = page.PageInfo.EndCursor
	}
	return all, g.budget, nil
}

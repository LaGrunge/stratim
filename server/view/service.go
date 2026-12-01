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
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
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
	// ForgeOf is the forge of a repo, which may tell the links of its
	// commits (forge.Linker); none if nil.
	ForgeOf func(*model.Repo) (forge.Forge, error)
	// Host is the address of this server with its root path, for the links to
	// its pages.
	Host string

	// the waits for one pipeline share their reads of it
	loads singleflight.Group
}

// PipelineQuery asks for a page of the pipelines of a repo, newest first.
type PipelineQuery struct {
	// Repo is the id or the full name of the repo.
	Repo string
	// Branch, Commit (a whole sha or its start, 4 hex digits at least),
	// PullRequest (its number) and Statuses select the pipelines with
	// those; an empty one selects any.
	Branch      string
	Commit      string
	PullRequest string
	Statuses    []string
	// HeadBranch selects the work on a branch: the pushes to it and the
	// pull requests from it.
	HeadBranch string
	// Cursor is the NextCursor of the page before; "" for the first page.
	Cursor string
	// Limit is how many pipelines a page has at most: DefaultLimit when 0.
	Limit int
}

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{4,64}$`)
	numberPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
)

// Pipelines is a page of the pipelines of a repo the user may read. Its
// reads are six at most: the repo, the user's permission, the pipelines,
// their workflows, their steps and the causes of their failed steps.
func (s *Service) Pipelines(a *Access, q PipelineQuery) (*PipelinePage, error) {
	find, err := q.find()
	if err != nil {
		return nil, err
	}
	if q.Repo == "" {
		return nil, InvalidError("repo: give the id or the full name of a repo")
	}
	eventID := s.head()
	repo, err := a.FindRepo(q.Repo)
	if err != nil {
		return nil, err
	}
	// one more, to tell whether there is a next page
	find.Limit++
	pipelines, err := a.Store().PipelineFind(repo.ID, find)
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
	trees, err := a.Store().WorkflowTrees(ids...)
	if err != nil {
		return nil, err
	}
	in := pipelineInputs{links: s.links(repo), now: time.Now(), causes: causesOf(a.Store(), trees, ids)}
	for _, p := range pipelines {
		p.Workflows = trees[p.ID]
		// the ETA of a page is what is known without a read
		in.typical, _ = s.Durations.Cached(repo, p)
		page.Items = append(page.Items, newPipelineView(repo, p, in))
	}
	return page, nil
}

// find checks the query and makes the query of the store of it.
func (q PipelineQuery) find() (*model.PipelineQuery, error) {
	// a sha as a forge shows it, or as it was copied
	q.Commit = strings.ToLower(q.Commit)
	find := &model.PipelineQuery{Branch: q.Branch, HeadBranch: q.HeadBranch, Commit: q.Commit, PullRequest: q.PullRequest, Limit: q.Limit}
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
// workflows, their steps and the causes of the failed ones; and the
// pipeline before it, for the ETA of one that runs, once in a while.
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
	trees, err := a.Store().WorkflowTrees(p.ID)
	if err != nil {
		return nil, err
	}
	in := pipelineInputs{links: s.links(repo), now: time.Now(), causes: causesOf(a.Store(), trees, []int64{p.ID})}
	p.Workflows = trees[p.ID]
	in.typical = s.Durations.Typical(a.Store(), repo, p)
	return newSummary(repo, p, in, eventID), nil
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
func (s *Service) links(repo *model.Repo) links {
	l := links{host: s.Host}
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
	return l
}

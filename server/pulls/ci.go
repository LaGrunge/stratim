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

package pulls

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// unchanged is the change of a row nothing was told of: only its CI is written
// anew.
func unchanged(*model.Pull) bool { return false }

// Refold writes the CI of the pull request the pipeline was of, once it is
// deleted: another may be its newest now. One of the default branch may have been
// why that is broken.
func (s *Reader) Refold(repo *model.Repo, deleted *model.Pipeline) {
	number := deleted.PullNumber()
	if number == 0 {
		s.mainRan(repo, deleted)
		return
	}
	if _, err := s.writer.Apply(repo, number, nil, unchanged); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Int64("pipeline", deleted.ID).Msg("pulls: cannot write the CI of a pull request whose pipeline is deleted")
	}
}

// HeadObserver writes the CI of the pull requests as their pipelines change.
// It is to observe a pipeline before the hub of the events does: the row has
// the change before anybody is told of it.
type HeadObserver struct {
	reader *Reader

	mu sync.Mutex
	// status are the pipelines that did not end, as last written
	status map[int64]model.StatusValue
	// ran are the last runs of the default branches and the crons taken as ended,
	// at most ranKept, ended their ids, the oldest first
	ran   map[int64]model.StatusValue
	ended []int64
}

// ranKept are the runs known to have ended: those stopped have their steps told
// one after another after that.
const ranKept = 1000

// NewHeadObserver makes a HeadObserver that writes as reader does, and tells it
// what else the end of a pipeline changes.
func NewHeadObserver(reader *Reader) *HeadObserver {
	return &HeadObserver{reader: reader, status: make(map[int64]model.StatusValue), ran: make(map[int64]model.StatusValue)}
}

// Observe takes the next snapshot of a pipeline, stored already.
func (o *HeadObserver) Observe(repo *model.Repo, pipeline *model.Pipeline) {
	number := pipeline.PullNumber()
	if number == 0 {
		if pipeline.Status.IsDone() && (pipeline.Event == model.EventCron || ofMain(repo, pipeline)) && o.firstEnd(pipeline) {
			o.reader.mainRan(repo, pipeline)
		}
		return
	}
	o.mu.Lock()
	same := o.status[pipeline.ID] == pipeline.Status
	o.mu.Unlock()
	if same {
		return // a step of it changed
	}
	if _, err := o.reader.writer.Apply(repo, number, nil, unchanged); err != nil {
		// written with the next change of it, or read of the forge
		log.Error().Err(err).Str("repo", repo.FullName).Int64("pipeline", pipeline.ID).Msg("pulls: cannot write the CI of a pull request")
		return
	}
	if pipeline.Status == model.StatusSuccess {
		o.reader.headPassed(repo, number)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if pipeline.Status.IsDone() {
		delete(o.status, pipeline.ID)
	} else {
		o.status[pipeline.ID] = pipeline.Status
	}
}

// firstEnd tells whether the pipeline was not taken as ended so yet.
func (o *HeadObserver) firstEnd(p *model.Pipeline) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	was, known := o.ran[p.ID]
	if known && was == p.Status {
		return false
	}
	if !known {
		if o.ended = append(o.ended, p.ID); len(o.ended) > ranKept {
			delete(o.ran, o.ended[0])
			o.ended = o.ended[1:]
		}
	}
	o.ran[p.ID] = p.Status
	return true
}

// refoldAll writes the CI of the open pull requests of the active repos, and what
// they wait for, where the rows have another.
func (s *Reader) refoldAll(ctx context.Context) {
	repos, err := s.store.RepoListAll(true, &model.ListOptionsWithAll{All: true})
	if err != nil {
		log.Error().Err(err).Msg("pulls: cannot list the repos to write the CI of the pull requests of")
		return
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			return
		}
		if err := s.refold(ctx, repo); err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Msg("pulls: cannot write the CI of the pull requests of a repo")
		}
	}
}

// refold is refoldAll of one repo, in a few reads and one or two for each cron
// when all rows are right and neither its default branch nor a cron is red. The
// settings are read first: a write that took older ones is over then, and its
// row among those read. A row that fails does not stop the others.
func (s *Reader) refold(ctx context.Context, repo *model.Repo) error {
	broken, err := s.judgeMain(repo)
	if err != nil {
		return err
	}
	settings, err := s.store.PullSettings(repo)
	if err != nil {
		return err
	}
	open, err := s.store.PullsOpen(repo.ID)
	if err != nil || len(open) == 0 {
		return err
	}
	heads, err := s.heads(repo.ID, open)
	if err != nil {
		return err
	}
	var (
		next   = make([]model.Pull, len(open))
		folded = make([]bool, len(open))
		red    []int64
	)
	for i, row := range open {
		h := heads[row.Number]
		next[i] = *row
		folded[i] = next[i].FoldHead(h.newest, h.attempts)
		if broken != nil && broken.Confirmed && next[i].MayBlameMain(repo) {
			red = append(red, next[i].HeadPipelineID)
		}
	}
	failed, err := s.store.PullFailedSteps(red...)
	if err != nil {
		return err
	}
	settle := s.writer.settle(repo)
	var first error
	left := 0
	for i := range next {
		row := &next[i]
		around := model.PullAround{MainOwner: broken.OwnerFor(row, failed[row.HeadPipelineID]), Settings: settings}
		if !folded[i] && !settle(row, around) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := s.writer.Apply(repo, row.Number, nil, unchanged); err != nil {
			first = cmp.Or(first, err)
			left++
		}
	}
	if first != nil {
		return fmt.Errorf("%d pull requests are not written, the first: %w", left, first)
	}
	return nil
}

// head is the newest pipeline of a pull request on its head commit and how
// many ran there.
type head struct {
	newest   *model.Pipeline
	attempts int
}

// heads are the heads of the open pull requests, by number. The pipelines are
// counted by pull request and commit in the store: one count for those whose
// head the forge told, of their heads only, one for the others, whose newest
// commit with pipelines stands for the head; then one read of the newest of
// each.
func (s *Reader) heads(repoID int64, open []*model.Pull) (map[int64]head, error) {
	var told, shas, untold []string
	shaOf := make(map[string]string, len(open))
	for _, row := range open {
		number := strconv.FormatInt(row.Number, 10)
		if row.HeadSHA == "" {
			untold = append(untold, number)
			continue
		}
		told, shas = append(told, number), append(shas, row.HeadSHA)
		shaOf[number] = row.HeadSHA
	}
	newest := make(map[string]*model.PipelineGroup, len(open))
	for _, q := range []*model.PipelineQuery{{PullRequests: told, Commits: shas}, {PullRequests: untold}} {
		if len(q.PullRequests) == 0 {
			continue
		}
		q.Events = model.PullHeadEvents
		groups, err := s.store.PipelineGroups(repoID, q)
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			if sha, ok := shaOf[g.PullRequest]; ok && sha != g.Commit {
				continue // another's head, as stacked branches share commits
			}
			if was := newest[g.PullRequest]; was == nil || g.Newest > was.Newest {
				newest[g.PullRequest] = g
			}
		}
	}
	heads := make(map[int64]head, len(newest))
	if len(newest) == 0 {
		return heads, nil
	}
	ids := make([]int64, 0, len(newest))
	for _, g := range newest {
		ids = append(ids, g.Newest)
	}
	found, err := s.store.PipelineFind(repoID, &model.PipelineQuery{IDs: ids, Limit: len(ids)})
	if err != nil {
		return nil, err
	}
	for _, p := range found {
		if number, err := strconv.ParseInt(p.PullRequest, 10, 64); err == nil {
			heads[number] = head{newest: p, attempts: newest[p.PullRequest].Count}
		}
	}
	return heads, nil
}

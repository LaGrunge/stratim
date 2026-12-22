// Copyright 2021 Woodpecker Authors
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

package datastore

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"xorm.io/builder"
	"xorm.io/xorm"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func (s storage) GetPipeline(id int64) (*model.Pipeline, error) {
	pipeline := &model.Pipeline{}
	return pipeline, wrapGet(s.engine.ID(id).Get(pipeline))
}

func (s storage) GetPipelineNumber(repo *model.Repo, num int64) (*model.Pipeline, error) {
	pipeline := new(model.Pipeline)
	return pipeline, wrapGet(s.engine.Where(
		builder.Eq{"repo_id": repo.ID, "number": num},
	).Get(pipeline))
}

func (s storage) GetPipelineBadge(repo *model.Repo, branch string, events []model.WebhookEvent) (*model.Pipeline, error) {
	pipeline := new(model.Pipeline)
	return pipeline, wrapGet(s.engine.
		Desc("number").
		Where(builder.Eq{"repo_id": repo.ID, "branch": branch}).
		Where(builder.In("event", events)).
		Where(builder.Neq{"status": model.StatusBlocked}).
		Get(pipeline))
}

func (s storage) GetPipelineLastByBranch(repo *model.Repo, branch string) (*model.Pipeline, error) {
	pipeline := new(model.Pipeline)
	return pipeline, wrapGet(s.engine.
		Desc("number").
		Where(builder.Eq{"repo_id": repo.ID, "branch": branch, "event": model.EventPush}).
		Get(pipeline))
}

// GetPipelineLastBefore returns the pipeline of a branch that precedes the
// given pipeline number.
func (s storage) GetPipelineLastBefore(repo *model.Repo, branch string, num int64) (*model.Pipeline, error) {
	pipeline := new(model.Pipeline)
	return pipeline, wrapGet(s.engine.
		Desc("number").
		Where(builder.Lt{"number": num}.
			And(builder.Eq{"repo_id": repo.ID, "branch": branch})).
		Get(pipeline))
}

// checkoutBaselineWindow is how many pipelines of a repo back the previous
// pipeline of a line with a checkout is looked for.
const checkoutBaselineWindow = 1000

func (s storage) PipelineCheckoutBaseline(p *model.Pipeline) (*model.Pipeline, error) {
	// the last checkoutBaselineWindow pipelines of the repo only: a line
	// that did not check out for long, or never, is not read to its start
	cond := builder.Eq{"repo_id": p.RepoID}.And(builder.Lt{"number": p.Number}, builder.Gte{"number": p.Number - checkoutBaselineWindow})
	switch {
	case p.PullRequest != "":
		cond = cond.And(builder.Eq{"pull_request": p.PullRequest})
	case p.Event == model.EventCron:
		cond = cond.And(builder.Eq{"cron": p.Cron, "event": p.Event})
	default:
		cond = cond.And(builder.Eq{"branch": p.Branch, "event": p.Event})
	}
	// an empty slice is stored as null, or as nothing on a row from before
	// the column
	cond = cond.And(builder.NotIn("checkout", "", "null", "[]"))
	prev := new(model.Pipeline)
	return prev, wrapGet(s.engine.Desc("number").Where(cond).Get(prev))
}

func (s storage) PipelineCheckoutUpdate(p *model.Pipeline) error {
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(p.ID).Cols("checkout").Update(p))
	})
}

// PipelineFind finds the pipelines of a repo a query selects, newest first
// (oldest first with Oldest). Branch, Commit, PullRequest, Statuses, Events,
// Author and Cron each have an index of (repo_id, field), Number the unique
// one of (repo_id, number). On MariaDB and MySQL (InnoDB) and on SQLite the
// id of a row is in each of them too, so that newest first is an ordered
// read of the index; on Postgres it is not, and the rows the index finds
// are sorted by id.
// HeadBranch has two, see pipelinesOfHeadBranch, and so has BranchContains,
// see pipelinesOfBranchesWith. Author is an exact match of
// the login, as cased as the collation of the database tells: MariaDB and
// MySQL ignore case, Postgres and sqlite do not.
func (s storage) PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	cond := s.pipelineCond(repoID, q)
	if q.HeadBranch != "" {
		return s.pipelinesOfHeadBranch(cond, q.HeadBranch, q.Limit)
	}
	if q.BranchContains != "" {
		return s.pipelinesOfBranchesWith(repoID, q, cond)
	}
	pipelines := make([]*model.Pipeline, 0, q.Limit)
	sess := s.engine.Where(cond)
	if q.Oldest {
		sess = sess.Asc("id")
	} else {
		sess = sess.Desc("id")
	}
	return pipelines, sess.Limit(q.Limit).Find(&pipelines)
}

// PipelineGroups count the pipelines a query selects by pull request and
// commit, each with the id of its newest; HeadBranch, BranchContains, Limit
// and Oldest do not apply. One read of the index of (repo_id, pull_request).
func (s storage) PipelineGroups(repoID int64, q *model.PipelineQuery) ([]*model.PipelineGroup, error) {
	commit := s.engine.Dialect().Quoter().Quote("commit")
	groups := make([]*model.PipelineGroup, 0)
	return groups, s.engine.Table(new(model.Pipeline)).
		Select("pull_request, " + commit + ", MAX(id) AS newest, COUNT(*) AS n").
		Where(s.pipelineCond(repoID, q)).
		GroupBy("pull_request, " + commit).
		Find(&groups)
}

// pipelineCond is what a query selects of the pipelines of a repo.
func (s storage) pipelineCond(repoID int64, q *model.PipelineQuery) builder.Cond {
	cond := builder.NewCond().And(builder.Eq{"repo_id": repoID})
	if q.Before > 0 {
		cond = cond.And(builder.Lt{"id": q.Before})
	}
	if q.After > 0 {
		cond = cond.And(builder.Gt{"id": q.After})
	}
	if len(q.IDs) > 0 {
		cond = cond.And(builder.In("id", q.IDs))
	}
	if q.Branch != "" {
		cond = cond.And(builder.Eq{"branch": q.Branch})
	}
	if q.Commit != "" {
		// the start of a sha, hex digits: a range of the index
		cond = cond.And(builder.Like{s.engine.Dialect().Quoter().Quote("commit"), q.Commit + "%"})
	}
	if q.PullRequest != "" {
		cond = cond.And(builder.Eq{"pull_request": q.PullRequest})
	}
	if len(q.Statuses) > 0 {
		cond = cond.And(builder.In("status", q.Statuses))
	}
	if q.Number > 0 {
		cond = cond.And(builder.Eq{"number": q.Number})
	}
	if len(q.Events) > 0 {
		cond = cond.And(builder.In("event", q.Events))
	}
	if q.Author != "" {
		cond = cond.And(builder.Eq{"author": q.Author})
	}
	if len(q.PullRequests) > 0 {
		cond = cond.And(builder.In("pull_request", q.PullRequests))
	}
	if len(q.Commits) > 0 {
		cond = cond.And(builder.In(s.engine.Dialect().Quoter().Quote("commit"), q.Commits))
	}
	if q.Cron != "" {
		cond = cond.And(builder.Eq{"cron": q.Cron})
	}
	return cond
}

// pullEvents are the events of pull requests.
var pullEvents = []model.WebhookEvent{model.EventPull, model.EventPullClosed, model.EventPullMetadata}

// pipelinesOfHeadBranch are the pipelines cond selects of the work on a
// branch, newest first: the pull requests from it, not from a fork, and the
// pipelines of it that are not of a pull request, whose branch is the
// source on some forges and the target on others. Two queries, each a
// range of an index of (repo_id, branch) or (repo_id, source_branch).
func (s storage) pipelinesOfHeadBranch(cond builder.Cond, branch string, limit int) ([]*model.Pipeline, error) {
	prs := make([]*model.Pipeline, 0, limit)
	if err := s.engine.Where(cond.And(builder.Eq{"source_branch": branch, "from_fork": false})).
		Desc("id").Limit(limit).Find(&prs); err != nil {
		return nil, err
	}
	others := make([]*model.Pipeline, 0, limit)
	if err := s.engine.Where(cond.And(builder.Eq{"branch": branch}, builder.NotIn("event", pullEvents))).
		Desc("id").Limit(limit).Find(&others); err != nil {
		return nil, err
	}
	pipelines := make([]*model.Pipeline, 0, min(len(prs)+len(others), limit))
	for len(pipelines) < limit && (len(prs) > 0 || len(others) > 0) {
		if len(others) == 0 || len(prs) > 0 && prs[0].ID > others[0].ID {
			pipelines, prs = append(pipelines, prs[0]), prs[1:]
		} else {
			pipelines, others = append(pipelines, others[0]), others[1:]
		}
	}
	return pipelines, nil
}

// pipelinesOfBranchesWith are the pipelines cond selects of the work on the
// branches with q.BranchContains in their name, newest first: the pull
// requests from them, and the pipelines of them that are not of a pull
// request.
func (s storage) pipelinesOfBranchesWith(repoID int64, q *model.PipelineQuery, cond builder.Cond) ([]*model.Pipeline, error) {
	isPull := func(event model.WebhookEvent) bool { return slices.Contains(pullEvents, event) }
	isOther := func(event model.WebhookEvent) bool { return !isPull(event) }
	var prs, others []int64
	var err error
	if len(q.Events) == 0 || slices.ContainsFunc(q.Events, isPull) {
		if prs, err = s.pipelineIDsByName(repoID, q, "source_branch", cond); err != nil {
			return nil, err
		}
	}
	if len(q.Events) == 0 || slices.ContainsFunc(q.Events, isOther) {
		if others, err = s.pipelineIDsByName(repoID, q, "branch", cond.And(builder.NotIn("event", pullEvents))); err != nil {
			return nil, err
		}
	}
	ids := newestIDs(q.Limit, prs, others)
	pipelines := make([]*model.Pipeline, 0, len(ids))
	if len(ids) == 0 {
		return pipelines, nil
	}
	return pipelines, s.engine.In("id", ids).Desc("id").Find(&pipelines)
}

const (
	// How many names of branches at most the pipelines are read by.
	maxNames = 500
	// How many of them one query reads by.
	namesAtOnce = 50
)

// pipelineIDsByName are the ids of the newest pipelines cond selects with
// q.BranchContains in the column, branch or source_branch, q.Limit at most.
//
// No index finds a part of a name, and the rows are wide. So the names are
// looked for in the index of (repo_id, column) alone, which is all that is
// read when there is none. Then the pipelines are read by name, those with
// the newest ones first, each an ordered read of the index that ends at the
// limit, until the names left have older pipelines only. Where maxNames did
// not fill the page, what cond selects is rare, and an index of it is read.
func (s storage) pipelineIDsByName(repoID int64, q *model.PipelineQuery, column string, cond builder.Cond) ([]int64, error) {
	like := builder.Expr("LOWER("+column+") LIKE ? ESCAPE '!'", "%"+likeEscaper.Replace(strings.ToLower(q.BranchContains))+"%")
	named := builder.Eq{"repo_id": repoID}.And(like)
	if q.Before > 0 {
		named = named.And(builder.Lt{"id": q.Before})
	}
	var names []branchName
	// one more, to tell whether there are others
	err := s.engine.Table(new(model.Pipeline)).Select(column + " AS name, MAX(id) AS newest").
		Where(named).GroupBy(column).OrderBy("newest DESC").Limit(maxNames + 1).Find(&names)
	if err != nil {
		return nil, err
	}

	var ids []int64
	for at := 0; at < min(len(names), maxNames); at += namesAtOnce {
		if len(ids) == q.Limit && ids[len(ids)-1] > names[at].Newest {
			return ids, nil
		}
		found, err := s.pipelineIDsOfNames(column, names[at:min(at+namesAtOnce, len(names), maxNames)], cond, q.Limit)
		if err != nil {
			return nil, err
		}
		ids = newestIDs(q.Limit, ids, found)
	}
	if len(names) <= maxNames {
		return ids, nil
	}

	rest := cond.And(like, builder.Lte{"id": names[maxNames].Newest})
	if len(ids) == q.Limit {
		rest = rest.And(builder.Gt{"id": ids[len(ids)-1]})
	}
	var found []int64
	// not by the bare id: MariaDB would read the wide rows from the newest on
	// to the first ones, rather than the index of what is rare
	err = s.engine.Table(new(model.Pipeline)).Cols("id").Where(rest).OrderBy("id + 0 DESC").Limit(q.Limit).Find(&found)
	return newestIDs(q.Limit, ids, found), err
}

// branchName is a name of a branch with the id of its newest pipeline.
type branchName struct {
	Name   string `xorm:"name"`
	Newest int64  `xorm:"newest"`
}

// pipelineIDsOfNames are the ids of the pipelines cond selects of each name
// in the column, the newest of each, limit at most of each.
func (s storage) pipelineIDsOfNames(column string, names []branchName, cond builder.Cond, limit int) ([]int64, error) {
	var (
		query strings.Builder
		args  []any
	)
	for i, name := range names {
		// from its newest on, should the plan be to read the rows by id
		where, whereArgs, err := builder.ToSQL(cond.And(builder.Eq{column: name.Name}, builder.Lte{"id": name.Newest}))
		if err != nil {
			return nil, err
		}
		if i > 0 {
			query.WriteString(" UNION ALL ")
		}
		fmt.Fprintf(&query, "SELECT id FROM (SELECT id FROM pipelines WHERE %s ORDER BY id DESC LIMIT %d) AS n%d", where, limit, i)
		args = append(args, whereArgs...)
	}
	var ids []int64
	return ids, s.engine.SQL(query.String(), args...).Find(&ids)
}

// likeEscaper escapes a text for a LIKE with ESCAPE '!'.
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// newestIDs are the highest of the ids, each once, limit at most.
func newestIDs(limit int, lists ...[]int64) []int64 {
	ids := slices.Concat(lists...)
	slices.SortFunc(ids, func(a, b int64) int { return cmp.Compare(b, a) })
	ids = slices.Compact(ids)
	return ids[:min(len(ids), limit)]
}

func (s storage) GetPipelineList(repo *model.Repo, p *model.ListOptionsWithAll, f *model.PipelineFilter) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0, 16)

	cond := builder.NewCond().And(builder.Eq{"repo_id": repo.ID})

	if f != nil {
		if f.After != 0 {
			cond = cond.And(builder.Gt{"created": f.After})
		}

		if f.Before != 0 {
			cond = cond.And(builder.Lt{"created": f.Before})
		}

		if f.Branch != "" {
			cond = cond.And(builder.Eq{"branch": f.Branch})
		}

		switch f.Status {
		case "":
		case model.StatusFailure:
			// a timeout is a failure with a known cause
			cond = cond.And(builder.In("status", model.StatusFailure, model.StatusTimeout))
		default:
			cond = cond.And(builder.Eq{"status": f.Status})
		}

		if len(f.Events) != 0 {
			cond = cond.And(builder.In("event", f.Events))
		}

		if f.RefContains != "" {
			cond = cond.And(builder.Like{"ref", f.RefContains})
		}
	}

	return pipelines, s.paginate(p).Where(cond).
		Desc("number").
		Find(&pipelines)
}

// GetRepoLatestPipelines get the latest pipeline for each repo.
func (s storage) GetRepoLatestPipelines(repoIDs []int64) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0, len(repoIDs))

	// The latest pipeline of a repo is the one holding the highest number,
	// which is assigned per repo in the order pipelines are created.
	type repoLatest struct {
		RepoID int64 `xorm:"repo_id"`
		Number int64 `xorm:"number"`
	}

	latest := make([]*repoLatest, 0, len(repoIDs))
	if err := s.engine.Select("repo_id, MAX(number) AS number").
		Table("pipelines").
		Where(builder.In("repo_id", repoIDs)).
		GroupBy("repo_id").
		Find(&latest); err != nil {
		return nil, err
	}

	if len(latest) == 0 {
		return pipelines, nil
	}

	cond := builder.NewCond()
	for _, l := range latest {
		cond = cond.Or(builder.Eq{"repo_id": l.RepoID, "number": l.Number})
	}

	return pipelines, s.engine.Where(cond).Find(&pipelines)
}

// GetActivePipelineList get all pipelines that are pending, running or blocked.
func (s storage) GetActivePipelineList(repo *model.Repo) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0)
	query := s.engine.
		Where("repo_id = ?", repo.ID).
		In("status", model.StatusPending, model.StatusRunning, model.StatusBlocked).
		Desc("number")
	return pipelines, query.Find(&pipelines)
}

func (s storage) GetPipelineCount() (int64, error) {
	return s.engine.Count(new(model.Pipeline))
}

// CreatePipeline creates a new pipeline with retry logic for unique constraint errors.
func (s storage) CreatePipeline(pipeline *model.Pipeline, stepList ...*model.Step) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return wrapUpdate(0, err)
		}

		repoExist, err := sess.Where("id = ?", pipeline.RepoID).Exist(&model.Repo{})
		if err != nil {
			return wrapUpdate(0, err)
		}

		if !repoExist {
			return ErrorRepoNotExist{RepoID: pipeline.RepoID}
		}

		if pipeline.PullRequest == "" {
			pipeline.PullRequest = model.PullRequestOf(pipeline.Event, pipeline.Ref)
		}
		if pipeline.SourceBranch == "" {
			pipeline.SourceBranch = model.SourceBranchOf(pipeline.Event, pipeline.Refspec)
		}

		// calc pipeline number
		var number int64
		if _, err := sess.Select("MAX(number)").
			Table(new(model.Pipeline)).
			Where("repo_id = ?", pipeline.RepoID).
			Get(&number); err != nil {
			return wrapUpdate(0, err)
		}
		pipeline.Number = number + 1

		pipeline.Created = time.Now().UTC().Unix()
		pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
		// only Insert set auto created ID back to object
		if err := wrapInsert(sess.Insert(pipeline)); err != nil {
			return err
		}

		for i := range stepList {
			stepList[i].PipelineID = pipeline.ID
			// only Insert set auto created ID back to object
			if err := wrapInsert(sess.Insert(stepList[i])); err != nil {
				return err
			}
		}

		return wrapUpdate(0, sess.Commit())
	})
}

func (s storage) UpdatePipeline(pipeline *model.Pipeline) error {
	// the errors are kept as the column holds them, on MariaDB too
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	return retryWrite(func() error {
		// the checkout has its own writer, PipelineCheckoutUpdate: a copy
		// read before it was stored must not clear it
		return wrapUpdate(s.engine.ID(pipeline.ID).AllCols().Omit("checkout").Update(pipeline))
	})
}

func (s storage) UpdatePipelineStatus(pipeline *model.Pipeline) error {
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	return retryWrite(func() error {
		return wrapUpdate(s.engine.ID(pipeline.ID).Cols("status", "errors", "started", "finished").Update(pipeline))
	})
}

func (s storage) DeletePipeline(pipeline *model.Pipeline) error {
	return retryWrite(func() error {
		return s.deletePipeline(s.engine.NewSession(), pipeline.ID)
	})
}

func (s storage) deletePipeline(sess *xorm.Session, pipelineID int64) error {
	if err := s.workflowsDelete(sess, pipelineID); err != nil {
		return err
	}

	var confIDs []int64
	if err := sess.Table(new(model.PipelineConfig)).Select("config_id").Where("pipeline_id = ?", pipelineID).Find(&confIDs); err != nil {
		return err
	}
	for _, confID := range confIDs {
		exist, err := sess.Where(builder.Eq{"config_id": confID}.And(builder.Neq{"pipeline_id": pipelineID})).Exist(new(model.PipelineConfig))
		if err != nil {
			return err
		}
		if !exist {
			// this config is only used for this pipeline. so delete it
			if _, err := sess.Where(builder.Eq{"id": confID}).Delete(new(model.Config)); err != nil {
				return err
			}
		}
	}

	if _, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.PipelineConfig)); err != nil {
		return err
	}
	return wrapDelete(sess.ID(pipelineID).Delete(new(model.Pipeline)))
}

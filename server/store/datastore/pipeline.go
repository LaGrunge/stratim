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
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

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

// pipelinesBatch are the ids of one statement.
const pipelinesBatch = 500

// PipelinesKept tells which of the pipelines with the ids are not deleted.
func (s storage) PipelinesKept(ids ...int64) (map[int64]bool, error) {
	kept := make(map[int64]bool, len(ids))
	for batch := range slices.Chunk(ids, pipelinesBatch) {
		var found []int64
		if err := s.engine.Table("pipelines").In("id", batch).Cols("id").Find(&found); err != nil {
			return nil, err
		}
		for _, id := range found {
			kept[id] = true
		}
	}
	return kept, nil
}

func (s storage) PipelineNumbers(ids ...int64) (map[int64]int64, error) {
	numbers := make(map[int64]int64, len(ids))
	for batch := range slices.Chunk(ids, pipelinesBatch) {
		var found []*model.Pipeline
		if err := s.engine.Cols("id", "number").In("id", batch).Find(&found); err != nil {
			return nil, err
		}
		for _, p := range found {
			numbers[p.ID] = p.Number
		}
	}
	return numbers, nil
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

func (s storage) DeployTargets(repoID int64, limit int) ([]string, error) {
	var targets []string
	err := s.engine.Table("pipelines").
		Where(builder.Eq{"repo_id": repoID, "event": model.EventDeploy}.And(builder.Neq{"deploy": ""})).
		Cols("deploy").GroupBy("deploy").OrderBy("MAX(number) DESC").Limit(limit).
		Find(&targets)
	return targets, err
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
	if s.engine.Dialect().URI().DBType == schemas.POSTGRES {
		// of type json there, which holds no empty text and does not compare
		cond = cond.And(builder.Expr("CAST(checkout AS TEXT) NOT IN ('null', '[]')"))
	} else {
		cond = cond.And(builder.NotIn("checkout", "", "null", "[]"))
	}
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
// HeadBranch has two, see pipelinesOfHeadBranch; BranchContains has one of
// (repo_id, event, branch) too, see pipelinesOfBranchesWith. Author is an
// exact match of the login, as cased as the collation of the database tells:
// MariaDB and MySQL ignore case, Postgres and sqlite do not.
func (s storage) PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	cond := s.pipelineCond(repoID, q)
	if q.HeadBranch != "" {
		return s.pipelinesOfHeadBranch(cond, q.HeadBranch, q.Limit)
	}
	if q.BranchContains != "" {
		return s.pipelinesOfBranchesWith(repoID, q)
	}
	pipelines := make([]*model.Pipeline, 0, q.Limit)
	sess := s.engine.Where(cond)
	if q.Bare {
		sess = sess.Cols("id", "number", "partial_restart")
	}
	if len(q.Events) > 0 && (q.Branch == "" || q.Cron != "") && s.engine.Dialect().URI().DBType == schemas.MYSQL {
		// MariaDB takes the first made of the two indexes that begin with
		// the event, and this one has the pipelines in the order of the
		// branches: it would read those of all repos by id then
		sess = sess.IndexHint("IGNORE", "", "IDX_pipelines_pipelines_repo_event_branch")
	}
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
	narrow, wide := s.pipelineFilters(q)
	cond := pipelineRange(repoID, q, "id").And(narrow...).And(wide...)
	if len(q.Events) > 0 {
		cond = cond.And(builder.In("event", q.Events))
	}
	return cond
}

// anyID is the id where it is not to choose how the pipelines are read: for a
// range of ids MariaDB would read the wide rows, and for the order of them
// SQLite an index that has them ordered, rather than the index of the repo
// that has all that is asked for.
const anyID = "id + 0"

// pipelineRange is the repo and the ids a query selects, the id as given.
func pipelineRange(repoID int64, q *model.PipelineQuery, id string) builder.Cond {
	cond := builder.NewCond().And(builder.Eq{"repo_id": repoID})
	if q.Before > 0 {
		cond = cond.And(builder.Lt{id: q.Before})
	}
	if q.After > 0 {
		cond = cond.And(builder.Gt{id: q.After})
	}
	if len(q.IDs) > 0 {
		cond = cond.And(builder.In(id, q.IDs))
	}
	return cond
}

// exactly is that the column is the value by its very letters: the collation of
// MariaDB finds Main for main, which its index is read by.
func (s storage) exactly(column, value string) builder.Cond {
	is := builder.NewCond().And(builder.Eq{column: value})
	if s.engine.Dialect().URI().DBType == schemas.MYSQL {
		is = is.And(builder.Expr(column+" = CAST(? AS BINARY)", value))
	}
	return is
}

// pipelineFilters are the other conditions of a query but the events, of
// one field each: each has an index of (repo_id, field). The wide ones may
// select most of the pipelines of a repo.
func (s storage) pipelineFilters(q *model.PipelineQuery) (narrow, wide []builder.Cond) {
	commit := s.engine.Dialect().Quoter().Quote("commit")
	add := func(is bool, cond builder.Cond) {
		if is {
			narrow = append(narrow, cond)
		}
	}
	// the start of a sha, hex digits: a range of the index
	add(q.Commit != "", builder.Like{commit, q.Commit + "%"})
	add(q.PullRequest != "", builder.Eq{"pull_request": q.PullRequest})
	add(q.Number > 0, builder.Eq{"number": q.Number})
	add(q.First > 0, builder.Eq{"number": q.First}.Or(builder.Eq{"first_number": q.First}))
	add(q.Author != "", builder.Eq{"author": q.Author})
	add(len(q.PullRequests) > 0, builder.In("pull_request", q.PullRequests))
	add(len(q.Commits) > 0, builder.In(commit, q.Commits))
	add(q.Cron != "", s.exactly("cron", q.Cron))
	add(len(q.Statuses) > 0 && !slices.Contains(q.Statuses, model.StatusSuccess), builder.In("status", q.Statuses))
	if q.Branch != "" {
		// the default one, say
		wide = append(wide, s.exactly("branch", q.Branch))
	}
	if slices.Contains(q.Statuses, model.StatusSuccess) {
		wide = append(wide, builder.In("status", q.Statuses))
	}
	return narrow, wide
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

// pipelinesOfBranchesWith are the pipelines a query with BranchContains
// selects, newest first: the pull requests from the branches with it in
// their name, and the pipelines of them that are not of a pull request.
//
// No index finds a part of a name, and the rows are wide: a read of many of
// them takes seconds. So a page is looked for in the last pipelines, see
// idsOfLast, and else its ids are found in indexes alone, whatever the other
// filters are, and only the pipelines of the page are read. (Postgres has no
// ids in its indexes and reads the rows for them.)
func (s storage) pipelinesOfBranchesWith(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error) {
	var pulls, others []model.WebhookEvent
	for _, event := range model.WebhookEvents {
		switch {
		case len(q.Events) > 0 && !slices.Contains(q.Events, event):
		case slices.Contains(pullEvents, event):
			pulls = append(pulls, event)
		default:
			others = append(others, event)
		}
	}
	ids, ok, err := s.idsOfLast(repoID, pulls, others, q)
	if err == nil && !ok {
		ids, err = s.idsOfBranchesWith(repoID, pulls, others, q)
	}
	if err != nil {
		return nil, err
	}

	pipelines := make([]*model.Pipeline, 0, len(ids))
	if len(ids) == 0 {
		return pipelines, nil
	}
	if err := s.engine.In("id", ids).Desc("id").Find(&pipelines); err != nil {
		return nil, err
	}
	if missed := len(ids) - len(pipelines); missed > 0 && len(ids) == q.Limit {
		// deleted since: a page that is not full would be the last one
		rest := *q
		rest.Before, rest.Limit = ids[len(ids)-1], missed
		more, err := s.pipelinesOfBranchesWith(repoID, &rest)
		if err != nil {
			return nil, err
		}
		pipelines = append(pipelines, more...)
	}
	return pipelines, nil
}

// lastWindow is how many pipelines a page of pipelinesOfBranchesWith is looked
// for in themselves, before the indexes are.
const lastWindow = 1000

// idsOfLast looks for a page of pipelinesOfBranchesWith in the last
// lastWindow pipelines of the repo, or in the last before q.Before; ok tells
// whether the ids are the page, for one that is not full may have others
// further back. What is often there is found at once so, and what is not
// costs no more than these rows.
func (s storage) idsOfLast(repoID int64, pulls, others []model.WebhookEvent, q *model.PipelineQuery) (ids []int64, ok bool, err error) {
	top, err := s.lastNumber(repoID, q.Before)
	if err != nil || top == 0 {
		return nil, true, err
	}

	window, windowArgs, err := builder.ToSQL(builder.Eq{"repo_id": repoID}.And(builder.Lte{"number": top}, builder.Gt{"number": top - lastWindow}))
	if err != nil {
		return nil, false, err
	}
	narrow, wide := s.pipelineFilters(q)
	named := builder.NewCond()
	if len(pulls) > 0 {
		named = named.Or(s.nameContains("source_branch", q.BranchContains).And(eventsCond(pulls)))
	}
	if len(others) > 0 {
		named = named.Or(s.nameContains("branch", q.BranchContains).And(eventsCond(others)))
	}
	where, args, err := builder.ToSQL(pipelineRange(repoID, q, anyID).And(narrow...).And(wide...).And(named))
	if err != nil {
		return nil, false, err
	}
	// the filters are outside, where no database reads by them: it is the
	// rows of the window that are read, and their columns with an index
	commit := s.engine.Dialect().Quoter().Quote("commit")
	query := fmt.Sprintf("SELECT id FROM (SELECT id, repo_id, number, event, status, author, branch, source_branch, pull_request, cron, %s"+
		" FROM pipelines WHERE %s ORDER BY number DESC LIMIT %d) AS lasts WHERE %s ORDER BY id DESC LIMIT %d", commit, window, lastWindow, where, q.Limit)
	err = s.engine.SQL(query, append(windowArgs, args...)...).Find(&ids)
	return ids, len(ids) == q.Limit || top <= lastWindow, err
}

// lastNumber is the number of the newest pipeline of the repo, or of the
// newest before the id, which may be of another repo or deleted; 0 if none.
// The numbers of a repo are in the order of the ids, but for a restart of failed
// workflows: it has its number before it is planned, and its id once it is stored. The
// pipelines made meanwhile are before it by their ids, and have higher numbers.
func (s storage) lastNumber(repoID, before int64) (number int64, err error) {
	numbers := func() *xorm.Session {
		return s.engine.Table(new(model.Pipeline)).Where(builder.Eq{"repo_id": repoID})
	}
	if before == 0 {
		_, err = numbers().Select("MAX(number)").Get(&number)
		return number, err
	}
	at := new(model.Pipeline)
	found, err := numbers().And(builder.Eq{"id": before}).Cols("number", "partial_restart").Get(at)
	if err != nil {
		return 0, err
	}
	if found && at.PartialRestart {
		// the next that is in order: the few made while the restart was planned are read
		next := new(model.Pipeline)
		found, err = numbers().And(builder.Gt{"number": at.Number}, builder.Gt{anyID: before}, builder.Eq{"partial_restart": false}).
			Cols("number").Asc("number").Limit(1).Get(next)
		if err != nil {
			return 0, err
		}
		at = next
	}
	if found {
		return at.Number - 1, nil
	}
	// by the index of the numbers alone, down to the id
	_, err = numbers().And(builder.Lt{anyID: before}).Select("number").Desc("number").Limit(1).Get(&number)
	return number, err
}

// idsOfBranchesWith are the ids of the page of pipelinesOfBranchesWith,
// newest first, of all the pipelines of the repo.
func (s storage) idsOfBranchesWith(repoID int64, pulls, others []model.WebhookEvent, q *model.PipelineQuery) ([]int64, error) {
	// the newest of the pull requests, by their source, and of the others
	newest := func(limit int, find func(column string, events []model.WebhookEvent) ([]int64, error)) ([]int64, error) {
		var ids []int64
		if len(pulls) > 0 {
			// only a pull request has a source
			found, err := find("source_branch", nil)
			if err != nil {
				return nil, err
			}
			ids = found
		}
		if len(others) > 0 {
			found, err := find("branch", others)
			if err != nil {
				return nil, err
			}
			ids = append(ids, found...)
		}
		slices.SortFunc(ids, func(a, b int64) int { return cmp.Compare(b, a) })
		return ids[:min(len(ids), limit)], nil
	}

	narrow, wide := s.pipelineFilters(q)
	if len(pulls) > 0 && len(pulls) < len(pullEvents) {
		// the index of the sources does not tell the events of a pull
		// request, of which few but EventPull are
		event := builder.In("event", q.Events)
		if slices.Contains(pulls, model.EventPull) || len(others) > 0 {
			wide = append(wide, event)
		} else {
			narrow = append(narrow, event)
		}
	}
	if len(narrow)+len(wide) == 0 {
		return newest(q.Limit, func(column string, events []model.WebhookEvent) ([]int64, error) {
			return s.newestIDsByName(repoID, column, events, q)
		})
	}
	if len(wide) > 0 {
		// most of the pipelines, or many: to look at the newest of the
		// others' takes less than to intersect them
		ids, err := newest(lastWindow, func(column string, events []model.WebhookEvent) ([]int64, error) {
			return s.newestIDsOfAll(repoID, column, events, narrow, q, lastWindow)
		})
		if err != nil || len(ids) == 0 {
			return nil, err
		}
		var found []int64
		if err := s.engine.Table(new(model.Pipeline)).Cols("id").Where(builder.In("id", ids).And(wide...)).
			Desc("id").Limit(q.Limit).Find(&found); err != nil {
			return nil, err
		}
		if len(found) == q.Limit || len(ids) < lastWindow {
			return found, nil
		}
		// not so wide here
		narrow = append(narrow, wide...)
	}
	return newest(q.Limit, func(column string, events []model.WebhookEvent) ([]int64, error) {
		return s.newestIDsOfAll(repoID, column, events, narrow, q, q.Limit)
	})
}

// newestIDsOfAll are the ids of the newest pipelines of the repo, limit at
// most, that have q.BranchContains in the column, of the events (any if
// none), and that each of the filters selects.
//
// Each condition is a read of its index alone, and the database intersects
// them: a join, or a subquery, MariaDB may turn into reads of the wide rows
// by id, and to get the ids here takes longer than to find them. The first
// of them is what MariaDB keeps, in a table of its own: the filters, which
// select less than the names do, go before them.
func (s storage) newestIDsOfAll(repoID int64, column string, events []model.WebhookEvent, filters []builder.Cond, q *model.PipelineQuery, limit int) ([]int64, error) {
	var (
		parts []string
		args  []any
	)
	for _, cond := range append(slices.Clone(filters), s.nameContains(column, q.BranchContains).And(eventsCond(events))) {
		where, whereArgs, err := builder.ToSQL(pipelineRange(repoID, q, anyID).And(cond))
		if err != nil {
			return nil, err
		}
		parts = append(parts, "SELECT "+anyID+" AS id FROM pipelines WHERE "+where)
		args = append(args, whereArgs...)
	}
	var ids []int64
	query := strings.Join(parts, " INTERSECT ") + fmt.Sprintf(" ORDER BY id DESC LIMIT %d", limit)
	return ids, s.engine.SQL(query, args...).Find(&ids)
}

// newestIDsByName are the ids of the newest pipelines of the repo that have
// q.BranchContains in the column, of the events (any if none); more than
// q.Limit, of which the newest are the right ones. A page of n pipelines is
// of the n names with the newest ones: each is an ordered read of the index
// of (repo_id, event, branch) or (repo_id, source_branch) that ends at n.
func (s storage) newestIDsByName(repoID int64, column string, events []model.WebhookEvent, q *model.PipelineQuery) ([]int64, error) {
	key := column
	if len(events) > 0 {
		key = "event, " + column
	}
	contains := s.nameContains(column, q.BranchContains)
	var names []struct {
		Event  model.WebhookEvent `xorm:"event"`
		Name   string             `xorm:"name"`
		Newest int64              `xorm:"newest"`
	}
	err := s.engine.Table(new(model.Pipeline)).Select(key + " AS name, MAX(id) AS newest").
		Where(pipelineRange(repoID, q, anyID).And(contains, eventsCond(events))).GroupBy(key).OrderBy("newest DESC").Limit(q.Limit).Find(&names)
	if err != nil {
		return nil, err
	}

	// not more in one query: SQLite takes 500 at most
	const namesAtOnce = 50
	var ids []int64
	for part := range slices.Chunk(names, namesAtOnce) {
		var (
			query strings.Builder
			args  []any
		)
		for i, name := range part {
			// the part of the name again: names that differ by an accent are
			// the same to MariaDB
			of := pipelineRange(repoID, q, "id").And(contains, builder.Eq{column: name.Name}, builder.Lte{"id": name.Newest})
			if name.Event != "" {
				of = of.And(builder.Eq{"event": name.Event})
			}
			where, whereArgs, err := builder.ToSQL(of)
			if err != nil {
				return nil, err
			}
			if i > 0 {
				query.WriteString(" UNION ALL ")
			}
			fmt.Fprintf(&query, "SELECT id FROM (SELECT id FROM pipelines WHERE %s ORDER BY id DESC LIMIT %d) AS n%d", where, q.Limit, i)
			args = append(args, whereArgs...)
		}
		if err := s.engine.SQL(query.String(), args...).Find(&ids); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// eventsCond selects the events, any if none.
func eventsCond(events []model.WebhookEvent) builder.Cond {
	if len(events) == 0 {
		return builder.NewCond()
	}
	return builder.In("event", events)
}

// nameContains selects the names in the column with the text in them,
// whatever its case, but not whatever its accents, as the web tells it.
func (s storage) nameContains(column, text string) builder.Cond {
	pattern := func(text string) string { return "%" + likeEscaper.Replace(text) + "%" }
	lower := pattern(strings.ToLower(text))
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL:
		// its collation would find e for é
		return builder.Expr("LOWER("+column+") LIKE CAST(? AS BINARY) ESCAPE '!'", lower)
	case schemas.SQLITE:
		// it knows the case of ASCII only: other letters are found as given,
		// or in lower case
		return builder.Expr("("+column+" LIKE ? ESCAPE '!' OR "+column+" LIKE ? ESCAPE '!')", pattern(text), lower)
	default:
		contains := builder.Expr("LOWER("+column+") LIKE ? ESCAPE '!'", lower)
		if strings.IndexFunc(text, func(r rune) bool { return r > unicode.MaxASCII }) < 0 {
			return contains
		}
		// and so does Postgres of the locale C
		return contains.Or(builder.Expr(column+" LIKE ? ESCAPE '!'", pattern(text)))
	}
}

// likeEscaper escapes a text for a LIKE with ESCAPE '!'.
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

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

		if f.Whole {
			cond = cond.And(builder.Eq{"partial_restart": false})
		}
	}

	return pipelines, s.paginate(p).Where(cond).
		Desc("number").
		Find(&pipelines)
}

// GetRepoLatestPipelines get the latest pipeline for each repo.
func (s storage) GetRepoLatestPipelines(repoIDs []int64) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0, len(repoIDs))

	// The latest pipeline of a repo is the one holding the highest number. A restart of
	// failed workflows has its number before pushes made while it is planned: these, of
	// newer code, are later.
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

func (s storage) PipelinesActive(repoIDs ...int64) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0)
	if len(repoIDs) == 0 {
		return pipelines, nil
	}
	return pipelines, s.engine.
		In("repo_id", repoIDs).
		In("status", model.StatusPending, model.StatusRunning, model.StatusBlocked).
		Asc("repo_id").Desc("number").
		Find(&pipelines)
}

func (s storage) PipelinesUnfinished(repoIDs ...int64) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0)
	if len(repoIDs) == 0 {
		return pipelines, nil
	}
	return pipelines, s.engine.Cols("id", "repo_id", "number", "status").
		In("repo_id", repoIDs).
		And(builder.In("status", model.StatusCreated, model.StatusPending, model.StatusRunning, model.StatusBlocked).
			Or(builder.In("id", builder.Select("pipeline_id").From("workflows").Where(builder.In("state", unfinished))))).
		Asc("repo_id").Desc("number").
		Find(&pipelines)
}

func (s storage) ReposHeld() ([]int64, error) {
	ids := make([]int64, 0)
	return ids, s.engine.Table("pipelines").Where("status = ?", model.StatusBlocked).Distinct("repo_id").Asc("repo_id").Find(&ids)
}

func (s storage) PipelinesCreated(numbers map[int64][]int64) (map[model.InRepo]int64, error) {
	created := make(map[model.InRepo]int64)
	return created, eachInRepos(numbers, func(cond builder.Cond) error {
		var found []*model.Pipeline
		if err := s.engine.Cols("repo_id", "number", "created").Where(cond).Find(&found); err != nil {
			return err
		}
		for _, p := range found {
			created[model.InRepo{RepoID: p.RepoID, Number: p.Number}] = p.Created
		}
		return nil
	})
}

// eachInRepos calls find with the conditions that find the rows with the numbers, by
// repo: with as many repos in one as each database takes.
func eachInRepos(numbers map[int64][]int64, find func(cond builder.Cond) error) error {
	const atOnce = 400
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(numbers)), atOnce) {
		cond := builder.NewCond()
		for _, id := range ids {
			cond = cond.Or(builder.Eq{"repo_id": id}.And(builder.In("number", numbers[id])))
		}
		if err := find(cond); err != nil {
			return err
		}
	}
	return nil
}

func (s storage) GetPipelineCount() (int64, error) {
	return s.engine.Count(new(model.Pipeline))
}

// CreatePipeline creates a new pipeline with retry logic for unique constraint errors.
func (s storage) CreatePipeline(pipeline *model.Pipeline, stepList ...*model.Step) error {
	return retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return wrapUpdate(0, err)
		}

		var err error
		if pipeline.Number, err = s.nextNumber(sess, pipeline.RepoID); err != nil {
			return lockErr(err)
		}
		pipeline.Created = time.Now().UTC().Unix()
		if err := insertPipeline(sess, pipeline); err != nil {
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

// NextPipelineNumber gives a number no other pipeline of the repo gets.
func (s storage) NextPipelineNumber(repoID int64) (number int64, err error) {
	err = retryWrite(func() error {
		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		var err error
		if number, err = s.nextNumber(sess, repoID); err != nil {
			return lockErr(err)
		}
		return lockErr(sess.Commit())
	})
	return number, err
}

// nextNumber gives the number of the next pipeline of the repo, if that is there. Others
// wait for theirs until the transaction ends, and so does the end of the repo, whose row
// goes before that of its numbers. MariaDB is to read what was committed last: by a
// snapshot, the number another took since is an error.
func (s storage) nextNumber(sess *xorm.Session, repoID int64) (int64, error) {
	var number int64 // before the first was counted
	if _, err := sess.Select("MAX(number)").Table(new(model.Pipeline)).Where("repo_id = ?", repoID).Get(&number); err != nil {
		return 0, err
	}
	taken := " ON CONFLICT (repo_id) DO UPDATE SET last_number = pipeline_numbers.last_number + 1"
	if s.engine.Dialect().URI().DBType == schemas.MYSQL {
		taken = " ON DUPLICATE KEY UPDATE last_number = last_number + 1"
	}
	if err := exec(sess, "INSERT INTO pipeline_numbers (repo_id, last_number) VALUES (?, ?)"+taken, repoID, number+1); err != nil {
		return 0, err
	}
	if err := repoIsThere(sess, repoID); err != nil {
		return 0, err
	}
	_, err := sess.Table(new(model.PipelineNumber)).Cols("last_number").Where("repo_id = ?", repoID).Get(&number)
	return number, err
}

func repoIsThere(sess *xorm.Session, repoID int64) error {
	exists, err := sess.Where("id = ?", repoID).Exist(new(model.Repo))
	if err != nil {
		return lockErr(err)
	}
	if !exists {
		return ErrorRepoNotExist{RepoID: repoID}
	}
	return nil
}

// insertPipeline stores the pipeline with the number it has, and the request that makes
// it.
func insertPipeline(sess *xorm.Session, pipeline *model.Pipeline) error {
	if pipeline.PullRequest == "" {
		pipeline.PullRequest = model.PullRequestOf(pipeline.Event, pipeline.Ref)
	}
	if pipeline.SourceBranch == "" {
		pipeline.SourceBranch = model.SourceBranchOf(pipeline.Event, pipeline.Refspec)
	}
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	// only Insert set auto created ID back to object
	pipeline.Updated = time.Now().Unix()
	if err := wrapInsert(sess.NoAutoTime().Insert(pipeline)); err != nil { // created as it says
		return err
	}
	return insertRequestKey(sess, pipeline)
}

func (s storage) UpdatePipeline(pipeline *model.Pipeline) error {
	// the errors are kept as the column holds them, on MariaDB too
	pipeline.Errors = pipeline_errors.Bounded(pipeline.Errors)
	return retryWrite(func() error {
		// the checkout and the path scope have their own writers: a copy read
		// before they were stored must not clear them
		return wrapUpdate(s.engine.ID(pipeline.ID).AllCols().Omit("checkout", "path_scope").Update(pipeline))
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
	// a request whose pipeline did not stay makes another when sent again
	if _, err := sess.Where("pipeline_id = ?", pipelineID).Delete(new(model.RequestKey)); err != nil {
		return err
	}
	return wrapDelete(sess.ID(pipelineID).Delete(new(model.Pipeline)))
}

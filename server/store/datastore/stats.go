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

package datastore

import (
	"context"
	"slices"
	"strconv"

	"xorm.io/builder"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// statsBatch are the rows of days written by one statement.
const statsBatch = 100

// StatsAdd counts a pipeline that ended whole: its row, and what it adds to
// the days. False, and nothing written, if it was counted already or its repo
// is gone.
func (s storage) StatsAdd(ctx context.Context, p *model.StatsPipeline, days []*model.StatsDay) (bool, error) {
	added := false
	err := retryWriteCtx(ctx, func() error {
		added = false
		sess := s.engine.NewSession().Context(ctx)
		defer sess.Close()
		if err := sess.BeginTx(s.claimTxOptions()); err != nil {
			return lockErr(err)
		}
		// locks the row of the repo until the commit: its pipelines are
		// counted one at a time, each reading the days the one before wrote
		if _, err := sess.Exec("UPDATE repos SET active = active WHERE id = ?", p.RepoID); err != nil {
			return lockErr(err)
		}
		if exist, err := sess.Table("repos").Where("id = ?", p.RepoID).Exist(); err != nil || !exist {
			return lockErr(err)
		}
		if counted, err := sess.Table("stats_pipelines").
			Where("repo_id = ? AND day = ? AND pipeline_id = ?", p.RepoID, p.Day, p.PipelineID).Exist(); err != nil || counted {
			return lockErr(err)
		}
		if _, err := sess.Insert(p); err != nil {
			return lockErr(err)
		}

		if err := addDays(sess, p, days); err != nil {
			return lockErr(err)
		}
		if err := sess.Commit(); err != nil {
			return lockErr(err)
		}
		added = true
		return nil
	})
	return added, err
}

// addDays adds the days, all of the repo and the day of p, to those stored.
func addDays(sess *xorm.Session, p *model.StatsPipeline, days []*model.StatsDay) error {
	if len(days) == 0 {
		return nil
	}
	type key struct{ scope, hash string }
	var scopes []string
	for _, d := range days {
		if !slices.Contains(scopes, d.Scope) {
			scopes = append(scopes, d.Scope)
		}
	}
	var stored []*model.StatsDay
	if err := sess.Where("repo_id = ? AND day = ?", p.RepoID, p.Day).In("scope", scopes).Find(&stored); err != nil {
		return err
	}
	was := make(map[key]*model.StatsDay, len(stored))
	for _, d := range stored {
		was[key{d.Scope, d.KeyHash}] = d
	}
	rows := make([]*model.StatsDay, 0, len(days))
	var replaced []*model.StatsDay
	for _, d := range days {
		row := *d
		if old := was[key{d.Scope, d.KeyHash}]; old != nil {
			row.Add(old)
			replaced = append(replaced, old)
		}
		rows = append(rows, &row)
	}
	// replaced whole: an upsert is written otherwise by each store
	for batch := range slices.Chunk(replaced, statsBatch) {
		hashes := make(map[string][]string)
		for _, d := range batch {
			hashes[d.Scope] = append(hashes[d.Scope], d.KeyHash)
		}
		keys := builder.NewCond()
		for scope, of := range hashes {
			keys = keys.Or(builder.Eq{"repo_id": p.RepoID, "day": p.Day, "scope": scope, "key_hash": of})
		}
		if _, err := sess.Where(keys).Delete(new(model.StatsDay)); err != nil {
			return err
		}
	}
	for batch := range slices.Chunk(rows, statsBatch) {
		if _, err := sess.Insert(batch); err != nil {
			return err
		}
	}
	return nil
}

// statsOldest are the first pipelines created since a time among which the one
// with the lowest id is looked for: ids and times are not quite in one order.
const statsOldest = 1000

// statsUncounted tells the pipelines not counted.
const statsUncounted = "NOT EXISTS (SELECT 1 FROM stats_pipelines s WHERE s.repo_id = pipelines.repo_id" +
	" AND s.day = pipelines.created - pipelines.created % 86400 AND s.pipeline_id = pipelines.id)"

// StatsUncounted lists at most limit pipelines created since (unix seconds)
// with an id below beforeID, the newest first, that ended whole before
// endedBefore and are not counted: their ids and times created.
func (s storage) StatsUncounted(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error) {
	return s.uncounted(ctx, since, beforeID, endedBefore, limit, statsUncounted)
}

// StatsMissed lists as StatsUncounted does those that ended whole from
// endedFrom, up to but not at endedBefore, the last to end first.
func (s storage) StatsMissed(ctx context.Context, endedFrom, endedBefore int64, limit int) ([]*model.Pipeline, error) {
	return s.missed(ctx, endedFrom, endedBefore, limit, statsUncounted)
}

// uncounted lists the pipelines left as StatsUncounted does.
func (s storage) uncounted(ctx context.Context, since, beforeID, endedBefore int64, limit int, left string) ([]*model.Pipeline, error) {
	// the primary key is read down to that id, not through all older ones
	var oldest int64
	if _, err := s.engine.Context(ctx).SQL("SELECT COALESCE(MIN(o.id), 0) FROM (SELECT id FROM pipelines WHERE created >= ?"+
		" ORDER BY created LIMIT ?) o", since, statsOldest).Get(&oldest); err != nil {
		return nil, err
	}
	return endedWhole(s.engine.Context(ctx).
		Where("id >= ? AND id < ? AND created >= ? AND finished > 0 AND finished < ?", oldest, beforeID, since, endedBefore).
		Desc("id"), limit, left)
}

// missed lists the pipelines left as StatsMissed does.
func (s storage) missed(ctx context.Context, endedFrom, endedBefore int64, limit int, left string) ([]*model.Pipeline, error) {
	return endedWhole(s.engine.Context(ctx).
		Where("finished >= ? AND finished < ?", max(endedFrom, 1), endedBefore).
		Desc("finished", "id"), limit, left)
}

// leftByDay counts the pipelines created since that ended whole before
// endedBefore and are left, by repo and day, and those of them that ended
// before givenUp.
func (s storage) leftByDay(ctx context.Context, since, endedBefore, givenUp int64, left string) ([]*model.FlakeLeft, int64, error) {
	var rows []*struct {
		model.FlakeLeft `xorm:"extends"`
		GivenUp         int64 `xorm:"'given_up'"`
	}
	day := "created - created % 86400"
	if err := wholeAndLeft(s.engine.Context(ctx).Table("pipelines").
		Where("created >= ? AND finished > 0 AND finished < ?", since, endedBefore), left).
		Select("repo_id, " + day + " AS day, COUNT(*) AS pipelines, SUM(CASE WHEN finished < " + strconv.FormatInt(givenUp, 10) + " THEN 1 ELSE 0 END) AS given_up").
		GroupBy("repo_id, " + day).Find(&rows); err != nil {
		return nil, 0, err
	}
	days, gone := make([]*model.FlakeLeft, 0, len(rows)), int64(0)
	for _, row := range rows {
		days, gone = append(days, &row.FlakeLeft), gone+row.GivenUp
	}
	return days, gone, nil
}

// endedWhole lists those of the pipelines that ended whole and are left.
func endedWhole(of *xorm.Session, limit int, left string) ([]*model.Pipeline, error) {
	pipelines := make([]*model.Pipeline, 0, limit)
	return pipelines, wholeAndLeft(of, left).Cols("id", "created", "finished").Limit(limit).Find(&pipelines)
}

func wholeAndLeft(of *xorm.Session, left string) *xorm.Session {
	return of.In("status", model.StatsStatuses).
		And("NOT EXISTS (SELECT 1 FROM workflows w WHERE w.pipeline_id = pipelines.id AND w.state IN (?, ?))",
			model.StatusPending, model.StatusRunning).
		And(left)
}

// StatsPulls are the pull requests of the repos whose pipelines of the days
// from, up to but not to, took most, that first: at most limit.
func (s storage) StatsPulls(repoIDs []int64, from, to int64, limit int) ([]*model.StatsPull, error) {
	pulls := make([]*model.StatsPull, 0)
	if len(repoIDs) == 0 {
		return pulls, nil
	}
	if err := s.engine.Table("stats_pipelines").
		Select("repo_id, pull_request, COUNT(*) AS runs, SUM(agent_s) AS agent_s,"+
			" SUM(CASE WHEN superseded THEN agent_s ELSE 0 END) AS superseded_s, MAX(day) AS day, MAX(pipeline_id) AS pipeline_id").
		In("repo_id", repoIDs).And("day >= ? AND day < ? AND pull_request <> ''", from, to).
		GroupBy("repo_id, pull_request").
		OrderBy("SUM(agent_s) DESC, repo_id, MAX(pipeline_id) DESC").
		Limit(limit).Find(&pulls); err != nil || len(pulls) == 0 {
		return pulls, err
	}
	// a pipeline created later has the higher id, but for two created at once
	// around midnight
	newest := builder.NewCond()
	for _, p := range pulls {
		newest = newest.Or(builder.Eq{"repo_id": p.RepoID, "day": []int64{p.Day - model.DaySeconds, p.Day}, "pipeline_id": p.PipelineID})
	}
	var rows []*model.StatsPipeline
	if err := s.engine.Where(newest).Cols("pipeline_id", "title", "author").Find(&rows); err != nil {
		return nil, err
	}
	byID := make(map[int64]*model.StatsPipeline, len(rows))
	for _, row := range rows {
		byID[row.PipelineID] = row
	}
	for _, p := range pulls {
		if row := byID[p.PipelineID]; row != nil {
			p.Title, p.Author = row.Title, row.Author
		}
	}
	return pulls, nil
}

// StatsTrunk are the pushes to the default branches of the repos, of the days
// from, up to but not to, that had their outcome, the oldest first: without
// their titles and authors.
func (s storage) StatsTrunk(repoIDs []int64, from, to int64) ([]*model.StatsPipeline, error) {
	rows := make([]*model.StatsPipeline, 0)
	if len(repoIDs) == 0 {
		return rows, nil
	}
	return rows, s.engine.In("repo_id", repoIDs).And("day >= ? AND day < ? AND trunk = ?", from, to, true).
		Omit("title", "author").Asc("repo_id", "day", "pipeline_id").Find(&rows)
}

// StatsSlowest are the pipelines of each repo of the days from, up to but not
// to, whose verdict took longest, the oldest first of those that took as
// long: only their repo, number and verdict.
func (s storage) StatsSlowest(repoIDs []int64, from, to int64) ([]*model.StatsPipeline, error) {
	rows := make([]*model.StatsPipeline, 0)
	if len(repoIDs) == 0 {
		return rows, nil
	}
	of, args, err := builder.ToSQL(builder.In("repo_id", repoIDs).
		And(builder.Gte{"day": from}, builder.Lt{"day": to}, builder.Gte{"verdict_s": 0}))
	if err != nil {
		return nil, err
	}
	// read once: joined with the longest of each, a planner that takes the
	// table for a small one reads it anew for each row
	return rows, s.engine.SQL("SELECT repo_id, number, verdict_s FROM (SELECT repo_id, number, verdict_s, pipeline_id,"+
		" RANK() OVER (PARTITION BY repo_id ORDER BY verdict_s DESC) AS place FROM stats_pipelines WHERE "+of+") ranked"+
		" WHERE place = 1 ORDER BY pipeline_id", args...).Find(&rows)
}

// StatsDays are the rows of the scope of the repos of the days from, up to
// but not to.
func (s storage) StatsDays(repoIDs []int64, scope string, from, to int64) ([]*model.StatsDay, error) {
	rows := make([]*model.StatsDay, 0)
	if len(repoIDs) == 0 {
		return rows, nil
	}
	return rows, s.engine.In("repo_id", repoIDs).And("scope = ? AND day >= ? AND day < ?", scope, from, to).Find(&rows)
}

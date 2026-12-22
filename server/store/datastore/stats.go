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

	"xorm.io/builder"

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

		scopes := make(map[string][]*model.StatsDay)
		for _, d := range days {
			scopes[d.Scope] = append(scopes[d.Scope], d)
		}
		for scope, add := range scopes {
			var stored []*model.StatsDay
			if err := sess.Where("repo_id = ? AND scope = ? AND day = ?", p.RepoID, scope, p.Day).Find(&stored); err != nil {
				return lockErr(err)
			}
			byKey := make(map[string]*model.StatsDay, len(stored))
			for _, d := range stored {
				byKey[d.KeyHash] = d
			}
			rows := make([]*model.StatsDay, 0, len(add))
			keys := make([]string, 0, len(add))
			for _, d := range add {
				row := *d
				if was := byKey[d.KeyHash]; was != nil {
					row.Add(was)
				}
				rows, keys = append(rows, &row), append(keys, d.KeyHash)
			}
			// replaced whole: an upsert is written otherwise by each store
			for from := 0; from < len(rows); from += statsBatch {
				to := min(from+statsBatch, len(rows))
				if len(stored) > 0 {
					if _, err := sess.Where("repo_id = ? AND scope = ? AND day = ?", p.RepoID, scope, p.Day).
						In("key_hash", keys[from:to]).Delete(new(model.StatsDay)); err != nil {
						return lockErr(err)
					}
				}
				if _, err := sess.Insert(rows[from:to]); err != nil {
					return lockErr(err)
				}
			}
		}
		if err := sess.Commit(); err != nil {
			return lockErr(err)
		}
		added = true
		return nil
	})
	return added, err
}

// StatsUncounted lists the ids, the newest first, of at most limit pipelines
// created since (unix seconds) with an id below beforeID that ended whole
// before endedBefore and are not counted.
func (s storage) StatsUncounted(since, beforeID, endedBefore int64, limit int) ([]int64, error) {
	var ids []int64
	return ids, s.engine.Table("pipelines").Cols("id").
		Where("created >= ? AND id < ? AND finished > 0 AND finished < ?", since, beforeID, endedBefore).
		In("status", model.StatsStatuses).
		And("NOT EXISTS (SELECT 1 FROM workflows w WHERE w.pipeline_id = pipelines.id AND w.state IN (?, ?))",
			model.StatusPending, model.StatusRunning).
		And("NOT EXISTS (SELECT 1 FROM stats_pipelines s WHERE s.repo_id = pipelines.repo_id" +
			" AND s.day = pipelines.created - pipelines.created % 86400 AND s.pipeline_id = pipelines.id)").
		Desc("id").Limit(limit).Find(&ids)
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
	days := builder.In("repo_id", repoIDs).And(builder.Gte{"day": from}, builder.Lt{"day": to}, builder.Gte{"verdict_s": 0})
	longest, args, err := builder.ToSQL(days)
	if err != nil {
		return nil, err
	}
	return rows, s.engine.Where(days).
		And("(repo_id, verdict_s) IN (SELECT repo_id, MAX(verdict_s) FROM stats_pipelines WHERE "+longest+" GROUP BY repo_id)", args...).
		Cols("repo_id", "number", "verdict_s").Asc("pipeline_id").Find(&rows)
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

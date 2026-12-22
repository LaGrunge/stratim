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

// The pipelines that ended whole of which something is not kept yet: what tells
// those left is the condition of who keeps it.

import (
	"context"
	"strconv"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// oldestOf are the first pipelines created since a time among which the one
// with the lowest id is looked for: ids and times are not quite in one order.
const oldestOf = 1000

// uncounted lists the pipelines left as StatsUncounted does.
func (s storage) uncounted(ctx context.Context, since, beforeID, endedBefore int64, limit int, left string) ([]*model.Pipeline, error) {
	// the primary key is read down to that id, not through all older ones
	var oldest int64
	if _, err := s.engine.Context(ctx).SQL("SELECT COALESCE(MIN(o.id), 0) FROM (SELECT id FROM pipelines WHERE created >= ?"+
		" ORDER BY created LIMIT ?) o", since, oldestOf).Get(&oldest); err != nil {
		return nil, err
	}
	return endedWhole(s.engine.Context(ctx).
		Where("id >= ? AND id < ? AND created >= ? AND finished > 0 AND finished < ?", oldest, beforeID, since, endedBefore).
		Desc("id"), limit, left)
}

// missed lists the pipelines left as StatsMissed does.
func (s storage) missed(ctx context.Context, endedFrom, endedBefore, beforeID int64, limit int, left string) ([]*model.Pipeline, error) {
	return endedWhole(s.engine.Context(ctx).
		Where("finished >= ? AND finished <= ? AND (finished < ? OR id < ?)", max(endedFrom, 1), endedBefore, endedBefore, beforeID).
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

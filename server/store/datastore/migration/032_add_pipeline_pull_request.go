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

package migration

import (
	"regexp"

	"github.com/rs/zerolog/log"
	"src.techknowlogick.com/xormigrate"
	"xorm.io/xorm"
)

const pullRequestBatch = 1000

type pipelinesV032 struct {
	ID          int64  `xorm:"pk autoincr 'id'"`
	PullRequest string `xorm:"'pull_request'"`
}

func (pipelinesV032) TableName() string { return "pipelines" }

type pullRequestRowV032 struct {
	ID  int64  `xorm:"'id'"`
	Ref string `xorm:"'ref'"`
}

// pullRequestNumberV032 is model.PullRequestOf as it was when this
// migration was written: the first digits of the ref.
var pullRequestNumberV032 = regexp.MustCompile(`\d+`)

// addPipelinePullRequest adds pipelines.pull_request, the number of the
// pull request of a pipeline, and fills it in for the pipelines of pull
// requests there are: from their refs, as CI_COMMIT_PULL_REQUEST is. Its
// indexes come with the sync of the model after the migrations.
var addPipelinePullRequest = xormigrate.Migration{
	ID: "add-pipeline-pull-request",
	MigrateSession: func(sess *xorm.Session) error {
		// the column alone: a plain Sync of the partial struct would drop
		// every other index of the table
		if _, err := sess.SyncWithOptions(xorm.SyncOptions{IgnoreDropIndices: true, IgnoreConstrains: true}, new(pipelinesV032)); err != nil {
			return err
		}
		n, err := fillPullRequests(sess)
		if err != nil {
			return err
		}
		log.Info().Msgf("pipelines: the pull request of %d filled in", n)
		return nil
	},
}

// fillPullRequests fills in the pull request of the pipelines of pull
// requests that have none, a batch at a time by id: a DDL statement ends
// the transaction on MariaDB, so a migration that failed halfway may run
// again. It returns how many it filled in.
func fillPullRequests(sess *xorm.Session) (int, error) {
	filled := 0
	var after int64
	for {
		var rows []*pullRequestRowV032
		err := sess.Table("pipelines").Select("id, ref").
			Where("id > ? AND event IN (?, ?, ?) AND (pull_request = '' OR pull_request IS NULL)",
				after, "pull_request", "pull_request_closed", "pull_request_metadata").
			Asc("id").Limit(pullRequestBatch).Find(&rows)
		if err != nil {
			return filled, err
		}
		if len(rows) == 0 {
			return filled, nil
		}
		after = rows[len(rows)-1].ID
		for _, r := range rows {
			number := pullRequestNumberV032.FindString(r.Ref)
			if number == "" {
				continue
			}
			if _, err := sess.Exec("UPDATE pipelines SET pull_request = ? WHERE id = ?", number, r.ID); err != nil {
				return filled, err
			}
			filled++
		}
	}
}

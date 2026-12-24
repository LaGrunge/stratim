// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package migration

import (
	"testing"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type mainBreakV032 struct {
	RepoID int64  `xorm:"pk 'repo_id'"`
	Branch string `xorm:"NOT NULL VARCHAR(255) 'branch'"`
}

func (mainBreakV032) TableName() string { return "main_breaks" }

// TestDropMainBreaks: after it, a repo has a row for each cron too; without the
// table it does nothing.
func TestDropMainBreaks(t *testing.T) {
	engine, closeDB := testDB(t, true)
	defer closeDB()
	require.NoError(t, engine.DropTables(new(mainBreakV032)))
	require.NoError(t, engine.Sync(new(mainBreakV032)))
	_, err := engine.Insert(&mainBreakV032{RepoID: 32001, Branch: "main"})
	require.NoError(t, err)

	for range 2 {
		sess := engine.NewSession()
		require.NoError(t, dropMainBreaks.MigrateSession(sess))
		require.NoError(t, sess.Commit())
		sess.Close()
	}
	require.NoError(t, engine.Sync(new(model.MainBreak)))
	for _, b := range []*model.MainBreak{{RepoID: 32001, Kind: "branch", Name: "main"}, {RepoID: 32001, Kind: "cron", Name: "main"}, {RepoID: 32001, Kind: "cron", Name: "b"}} {
		_, err := engine.Insert(b)
		require.NoError(t, err)
	}
	require.NoError(t, engine.DropTables(new(model.MainBreak)))
}

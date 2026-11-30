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
	"bytes"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

func TestStatementKind(t *testing.T) {
	for sql, kind := range map[string]string{
		"SELECT `id` FROM `repos`":             "select",
		"  insert INTO x VALUES (?)":           "insert",
		"UPDATE x SET a=?":                     "update",
		"DELETE FROM x":                        "delete",
		"WITH t AS (SELECT 1) SELECT * FROM t": "select",
		"(SELECT 1) UNION (SELECT 2)":          "select",
		"BEGIN TRANSACTION":                    "begin",
		"COMMIT":                               "commit",
		"ROLLBACK":                             "rollback",
		"CREATE TABLE x (id INTEGER)":          "other",
		"":                                     "other",
	} {
		assert.Equal(t, kind, statementKind(sql), sql)
	}
}

func TestTimingHookObservesEveryQuery(t *testing.T) {
	store := NewTestStore(t) // made by NewEngine, as the server's
	count, _ := sli.Totals(sli.DB.WithLabelValues("select"))
	_, err := store.GetRepoCount()
	require.NoError(t, err)
	after, _ := sli.Totals(sli.DB.WithLabelValues("select"))
	assert.Greater(t, after, count)
}

func TestTimingHookLogsSlowQueries(t *testing.T) {
	var logs bytes.Buffer
	orig := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = orig })

	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h := newTimingHook(200*time.Millisecond, func() sql.DBStats { return sql.DBStats{InUse: 20, MaxOpenConnections: 20, WaitCount: 7} })
	h.now = func() time.Time { return at }
	query := func(took time.Duration) {
		require.NoError(t, h.AfterProcess(&contexts.ContextHook{
			SQL: "SELECT * FROM `secrets` WHERE `name` = ?", Args: []any{"the-secret-value"}, ExecuteTime: took,
		}))
	}

	query(10 * time.Millisecond) // fast: not logged
	query(300 * time.Millisecond)
	query(400 * time.Millisecond) // the same instant: skipped
	at = at.Add(slowLogEvery)
	query(500 * time.Millisecond)

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], `"took":300`)
	assert.Contains(t, lines[0], `"skipped":0`)
	assert.Contains(t, lines[0], "SELECT * FROM `secrets`")
	assert.Contains(t, lines[0], `"pool_in_use":20`, "a wait for a connection told from slow SQL")
	assert.Contains(t, lines[0], `"pool_waits":7`)
	assert.Contains(t, lines[1], `"took":500`)
	assert.Contains(t, lines[1], `"skipped":1`, "the one skipped is counted in the next")
	assert.NotContains(t, logs.String(), "the-secret-value", "arguments are never logged")

	logs.Reset()
	off := newTimingHook(0, nil)
	require.NoError(t, off.AfterProcess(&contexts.ContextHook{SQL: "SELECT 1", ExecuteTime: time.Hour}))
	assert.Empty(t, logs.String(), "0 logs none")
}

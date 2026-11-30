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
	"database/sql"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

const (
	// How much of a slow query's statement is logged.
	maxSlowSQL = 1000
	// How often a slow query is logged at most; the ones skipped meanwhile
	// are counted in the next.
	slowLogEvery = 100 * time.Millisecond
)

// timingHook times each query into sli.DB, by kind of statement, and logs
// the ones slower than slow; none if slow is 0. The arguments are never
// logged: they may hold secrets.
//
// A query is timed as xorm does: from asking the pool for a connection,
// so a wait for one counts, to its result, or its first rows for a read
// (not the time it takes to read them all). A slow query is logged with
// the pool's state, which tells a wait for a connection from slow SQL.
type timingHook struct {
	slow  time.Duration
	now   func() time.Time
	stats func() sql.DBStats

	mu      sync.Mutex
	logged  time.Time // when a slow query was logged last
	skipped int       // slow queries not logged since
}

func newTimingHook(slow time.Duration, stats func() sql.DBStats) *timingHook {
	return &timingHook{slow: slow, now: time.Now, stats: stats}
}

func (h *timingHook) BeforeProcess(c *contexts.ContextHook) (context.Context, error) {
	return c.Ctx, nil
}

func (h *timingHook) AfterProcess(c *contexts.ContextHook) error {
	sli.DB.WithLabelValues(statementKind(c.SQL)).Observe(c.ExecuteTime.Seconds())
	if h.slow > 0 && c.ExecuteTime >= h.slow {
		h.logSlow(c)
	}
	return nil
}

func (h *timingHook) logSlow(c *contexts.ContextHook) {
	now := h.now()
	h.mu.Lock()
	if now.Sub(h.logged) < slowLogEvery {
		h.skipped++
		h.mu.Unlock()
		return
	}
	skipped := h.skipped
	h.logged, h.skipped = now, 0
	h.mu.Unlock()

	sql := c.SQL
	if len(sql) > maxSlowSQL {
		sql = sql[:maxSlowSQL] + "…"
	}
	event := log.Warn().Dur("took", c.ExecuteTime).Int("skipped", skipped).Err(c.Err).Str("sql", sql)
	if h.stats != nil {
		pool := h.stats()
		event = event.Int("pool_in_use", pool.InUse).Int("pool_open", pool.OpenConnections).
			Int("pool_max_open", pool.MaxOpenConnections).Int64("pool_waits", pool.WaitCount).Dur("pool_waited", pool.WaitDuration)
	}
	event.Msg("slow query")
}

// statementKind is the kind of a statement by its first word: select (a
// WITH or a parenthesized SELECT too), insert, update, delete, begin,
// commit, rollback, or other (DDL, say).
func statementKind(sql string) string {
	word, _, _ := strings.Cut(strings.TrimLeft(strings.TrimSpace(sql), "( "), " ")
	switch kind := strings.ToLower(word); kind {
	case "select", "insert", "update", "delete", "commit", "rollback":
		return kind
	case "with":
		return "select"
	case "begin", "start":
		return "begin"
	default:
		return "other"
	}
}

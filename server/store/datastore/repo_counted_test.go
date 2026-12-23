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
	"fmt"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// countedTables are those of what is counted of a repo, and of its pull
// requests.
var countedTables = []string{
	"stats_pipelines", "stats_days", "flake_workflows", "flake_series", "flake_steps", "flake_failures", "flake_days", "flake_repo_days",
	"flake_codes", "flake_left", "pulls", "pull_syncs", "pull_asks", "main_breaks",
}

// countedRepo is a repo with runs counted: of more days, codes and steps than
// one batch deletes, if big.
func countedRepo(t *testing.T, s *storage, name string, big bool) *model.Repo {
	t.Helper()
	repo := newStatsRepo(t, s, name)
	n := 3
	if big {
		n = 2*countedBatch + 7
	}
	run := flakeRunOf(repo.ID, repo.ID*1_000_000, "build", "c", "test- lint+")
	added, err := s.FlakesAdd(t.Context(), run)
	require.NoError(t, err)
	require.True(t, added)
	seriesID := run.Steps[0].SeriesID
	var (
		steps     []*model.FlakeStep
		failures  []*model.FlakeFailure
		workflows []*model.FlakeWorkflow
		codes     []*model.FlakeCode
		pipelines []*model.StatsPipeline
		days      []*model.StatsDay
	)
	for i := range int64(n) {
		id := repo.ID*1_000_000 + 1 + i
		steps = append(steps, &model.FlakeStep{StepID: id, SeriesID: seriesID, WorkflowID: id, RepoID: repo.ID})
		failures = append(failures, &model.FlakeFailure{StepID: id, SeriesID: seriesID, WorkflowID: id, RepoID: repo.ID})
		workflows = append(workflows, &model.FlakeWorkflow{WorkflowID: id, RepoID: repo.ID})
		codes = append(codes, &model.FlakeCode{RepoID: repo.ID, Code: fmt.Sprint(i)})
		pipelines = append(pipelines, &model.StatsPipeline{RepoID: repo.ID, Day: i % 2 * model.DaySeconds, PipelineID: id})
		days = append(days, &model.StatsDay{RepoID: repo.ID, Scope: fmt.Sprint(i % 2), Day: i * model.DaySeconds, KeyHash: "k"})
	}
	insertRows(t, s, steps)
	insertRows(t, s, failures)
	insertRows(t, s, workflows)
	insertRows(t, s, codes)
	insertRows(t, s, pipelines)
	insertRows(t, s, days)
	insertRows(t, s, []*model.FlakeLeft{{RepoID: repo.ID, Pipelines: 1}})
	insertRows(t, s, []*model.MainBreak{{RepoID: repo.ID}})
	writePull(t, s, repo, 1)
	return repo
}

// writePull writes an open pull request of the repo, as a read of them all and
// as asked for by itself.
func writePull(t *testing.T, s *storage, repo *model.Repo, number int64) {
	t.Helper()
	saved, err := savePull(s, repo, &model.Pull{Number: number, State: model.PullOpen}, 0)
	assert.NoError(t, err)
	assert.True(t, saved)
	_, err = s.PullSyncSave(repo, &model.PullSync{SeededAt: 1})
	assert.NoError(t, err)
	_, err = s.PullSyncAsk(&model.PullAsk{RepoID: repo.ID, Number: number, AskedAt: 1}, 1)
	assert.NoError(t, err)
}

func insertRows[T any](t *testing.T, s *storage, rows []T) {
	t.Helper()
	for len(rows) > 0 {
		n := min(len(rows), 50)
		_, err := s.engine.Insert(rows[:n])
		require.NoError(t, err)
		rows = rows[n:]
	}
}

func countedRows(t *testing.T, s *storage, repoID int64) map[string]int64 {
	t.Helper()
	counts := make(map[string]int64)
	for _, table := range countedTables {
		n, err := s.engine.Table(table).Where("repo_id = ?", repoID).Count()
		require.NoError(t, err)
		if n > 0 {
			counts[table] = n
		}
	}
	return counts
}

// What is counted of a repo goes with it, a batch at a time, and nothing of
// another repo.
func TestRepoDeleteCounted(t *testing.T) {
	s := statsServers(t)[0]
	gone, kept := countedRepo(t, s, "gone", true), countedRepo(t, s, "kept", false)
	want := countedRows(t, s, kept.ID)
	require.Len(t, want, len(countedTables))
	require.Len(t, countedRows(t, s, gone.ID), len(countedTables))
	queries := CountQueries(t, s)
	require.NoError(t, s.DeleteRepo(gone))
	statements := queries.Take()
	assert.Empty(t, countedRows(t, s, gone.ID))
	assert.Equal(t, want, countedRows(t, s, kept.ID))

	// by the indexes: a table without one on the repo is not asked by it
	byRepo := regexp.MustCompile(`(?i)(FROM|DELETE).*flake_(steps|days)\b.*WHERE.*repo_id`)
	deleted := 0
	for _, sql := range statements {
		assert.NotRegexp(t, byRepo, sql)
		if regexp.MustCompile("(?i)^DELETE FROM .?flake_steps").MatchString(sql) {
			deleted++
		}
	}
	assert.GreaterOrEqual(t, deleted, 3, "in batches")
}

// atSQL calls do once, before a statement that matches.
type atSQL struct {
	sql  *regexp.Regexp
	once sync.Once
	do   func()
}

func (a *atSQL) BeforeProcess(h *contexts.ContextHook) (context.Context, error) {
	if a.sql.MatchString(h.SQL) {
		a.once.Do(a.do)
	}
	return h.Ctx, nil
}

func (a *atSQL) AfterProcess(*contexts.ContextHook) error { return nil }

// What another server counts of a repo, and its pull requests, while the first rows of it are deleted
// goes with the repo.
func TestRepoDeleteCountedMeanwhile(t *testing.T) {
	servers := statsServers(t)
	gone := countedRepo(t, servers[0], "gone", false)
	counted := false
	servers[0].engine.AddHook(&atSQL{sql: regexp.MustCompile("(?i)^DELETE FROM .?repos"), do: func() {
		added, err := servers[1].FlakesAdd(t.Context(), flakeRunOf(gone.ID, gone.ID*1_000_000+500_000, "build", "c", "test- lint+"))
		assert.NoError(t, err)
		_, err = servers[1].StatsAdd(t.Context(), &model.StatsPipeline{RepoID: gone.ID, Day: model.DaySeconds, PipelineID: 1}, nil)
		assert.NoError(t, err)
		writePull(t, servers[1], gone, 2)
		counted = added
	}})
	require.NoError(t, servers[0].DeleteRepo(gone))
	require.True(t, counted)
	assert.Empty(t, countedRows(t, servers[0], gone.ID))
}

// A run being kept, its steps found, while the first rows of the repo are
// deleted: what it writes after that goes too.
func TestRepoDeleteWhileKeeping(t *testing.T) {
	servers := statsServers(t)
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		t.Skip("sqlite has one writer")
	}
	gone := countedRepo(t, servers[0], "gone", false)
	found, deleting := make(chan struct{}), make(chan struct{})
	servers[1].engine.AddHook(&atSQL{sql: regexp.MustCompile("(?i)^INSERT INTO .?flake_workflows"), do: func() {
		close(found)
		<-deleting
	}})
	servers[0].engine.AddHook(&atSQL{sql: regexp.MustCompile("(?i)^DELETE FROM .?repos"), do: func() { close(deleting) }})
	kept := make(chan error, 1)
	go func() {
		added, err := servers[1].FlakesAdd(t.Context(), flakeRunOf(gone.ID, gone.ID*1_000_000+500_000, "build", "c", "test- lint+"))
		assert.True(t, added)
		kept <- err
	}()
	<-found
	require.NoError(t, servers[0].DeleteRepo(gone))
	require.NoError(t, <-kept)
	assert.Empty(t, countedRows(t, servers[0], gone.ID))
}

// The runs of another repo are kept while the rows of one are deleted: none of
// theirs is locked.
func TestRepoDeleteLocksItsOwn(t *testing.T) {
	servers := statsServers(t)
	if driver, _ := testDriverConfig(); driver == "sqlite3" {
		t.Skip("sqlite has one writer")
	}
	s := servers[0]
	gone, kept := countedRepo(t, s, "gone", false), countedRepo(t, s, "kept", false)
	sess := s.engine.NewSession()
	defer sess.Close()
	require.NoError(t, sess.BeginTx(s.claimTxOptions()))
	require.NoError(t, s.deleteRepoRow(sess, gone.ID)) // held until the rollback
	done := make(chan error, 1)
	go func() {
		_, err := servers[1].FlakesAdd(t.Context(), flakeRunOf(kept.ID, kept.ID*1_000_000+500_000, "build", "c", "test+ lint- new-"))
		if err == nil {
			_, err = servers[1].StatsAdd(t.Context(), &model.StatsPipeline{RepoID: kept.ID, Day: model.DaySeconds, PipelineID: 1}, nil)
		}
		if err == nil {
			_, err = savePull(servers[1], kept, &model.Pull{Number: 2, State: model.PullOpen}, 0)
		}
		done <- err
	}()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Error("the runs of another repo wait for the deletion")
	}
	require.NoError(t, sess.Rollback())
	if t.Failed() {
		t.Log(<-done)
	}
}

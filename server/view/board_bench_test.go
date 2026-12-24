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

//go:build test

package view

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore/testdb"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

// benchStore is an empty store on the MariaDB database STRATIM_BENCH_DATASOURCE
// names, dropped first, else on sqlite in memory.
func benchStore(b *testing.B) store.Store {
	b.Helper()
	opts := &store.Opts{Driver: "sqlite3", Config: ":memory:", XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1}}
	if source := os.Getenv("STRATIM_BENCH_DATASOURCE"); source != "" {
		testdb.RecreateMySQL(b, source)
		opts = &store.Opts{Driver: "mysql", Config: source, XORM: store.XORM{MaxOpenConns: 20, MaxIdleConns: 20}}
	}
	st, err := datastore.NewEngine(opts)
	require.NoError(b, err)
	require.NoError(b, st.Migrate(b.Context(), true))
	b.Cleanup(func() { _ = st.Close() })
	return st
}

// benchPulls stores so many open pull requests in each of the private repos of a
// user, the head pipeline of each of 10 workflows of 6 steps, among 200 ended
// ones and 200 other pipelines of each repo.
func benchPulls(b *testing.B, st store.Store, repos, open int) *model.User {
	b.Helper()
	const ended = 200
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(b, st.CreateUser(user))
	now := time.Now().Unix()
	for r := range repos {
		name := fmt.Sprintf("r%d", r)
		repo := &model.Repo{
			UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name,
			IsActive: true, ForgeVisibility: model.VisibilityPrivate,
		}
		require.NoError(b, st.CreateRepo(repo))
		require.NoError(b, st.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Synced: now}))
		_, err := st.PullSyncSave(repo, &model.PullSync{SeededAt: now, ListSyncedAt: now})
		require.NoError(b, err)
		for n := range int64(open + ended) {
			head := fmt.Sprintf("%040x", n)
			pull := &model.Pull{
				RepoID: repo.ID, Number: n + 1, State: model.PullOpen, Title: "A change of the optimizer", Author: "me", HeadSHA: head,
				HeadRef: "feature", BaseRef: "main", URL: "https://forge.example.test/pull", CreatedAt: now, ForgeUpdatedAt: now,
				ReviewOf: now, ReviewReadAt: now, OpenThreads: 2, Reviewers: []model.PullReviewer{
					{Login: "anna", Avatar: "https://forge.example.test/anna", State: model.PullReviewApproved, StateAt: now, ReviewedAt: now},
					{Login: "bert", Avatar: "https://forge.example.test/bert", Requested: true, RequestedAt: now},
					{Login: "me/reviewers", Team: true, Requested: true},
				},
				Group: model.PullGroupReadyRed, MoverRole: model.PullRoleAuthor, Movers: []string{"me"}, WaitingSince: now, FlipAt: now + 1000,
				Also:  []model.PullTag{model.PullTagOpenThreads, model.PullTagBehind},
				Tasks: []model.PullTask{{Login: "bert", Kind: model.PullTaskReview, Since: now}},
			}
			if n >= int64(open) {
				pull.State = model.PullMerged
			}
			p := &model.Pipeline{
				RepoID: repo.ID, Event: model.EventPull, Branch: "main", Commit: head, PullRequest: fmt.Sprint(n + 1),
				Status: model.StatusFailure, Created: now, Started: now, Finished: now, Message: "a change",
			}
			require.NoError(b, st.CreatePipeline(p))
			_, is, err := st.PullApply(repo, pull.Number, 0, func(row *model.Pull) bool {
				*row = *pull
				return true
			}, nil)
			require.NoError(b, err)
			require.NotNil(b, is)
			if n >= int64(open) {
				continue
			}
			var workflows []*model.Workflow
			for w := range 10 {
				pid := w*10 + 1
				wf := &model.Workflow{PipelineID: p.ID, PID: pid, Name: fmt.Sprintf("build-%d", w), State: model.StatusSuccess, Started: now, Finished: now}
				if w == 0 {
					wf.State = model.StatusFailure
				}
				for s := range 6 {
					wf.Children = append(wf.Children, &model.Step{
						UUID: fmt.Sprintf("%d-%d-%d", p.ID, w, s), PipelineID: p.ID, PID: pid + s + 1, PPID: pid, Name: fmt.Sprintf("step-%d", s),
						State: wf.State, Started: now, Finished: now, Failure: model.FailureFail,
					})
				}
				workflows = append(workflows, wf)
			}
			require.NoError(b, st.WorkflowsCreate(workflows))
		}
	}
	return user
}

// BenchmarkPulls: the list of 200 open pull requests in 20 repos.
func BenchmarkPulls(b *testing.B) { benchmarkPulls(b, MaxRepos, 10) }

// BenchmarkPullsOfMany: the list of 600, 200 in each of 3 repos.
func BenchmarkPullsOfMany(b *testing.B) { benchmarkPulls(b, 3, 200) }

// benchmarkPulls: the list of the open pull requests of repos, as /pulls
// answers it: kept by the board; not asked for in a while, only the workflows
// of their pipelines kept; and asked for as the server starts.
func benchmarkPulls(b *testing.B, repos, open int) {
	b.Helper()
	st := benchStore(b)
	user := benchPulls(b, st, repos, open)
	run := func(b *testing.B, prepare func(ctx context.Context) *Service) {
		b.Helper()
		var took []time.Duration
		for b.Loop() {
			b.StopTimer()
			ctx, stop := context.WithCancelCause(b.Context())
			s := prepare(ctx)
			b.StartTimer()
			start := time.Now()
			list, err := s.Pulls(ctx, NewAccess(st, Principal{User: user}), PullQuery{})
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := list.Encode(); err != nil {
				b.Fatal(err)
			}
			took = append(took, time.Since(start))
			b.StopTimer()
			stop(nil)
			if len(list.Items) != repos*open || len(list.Errors) != 0 {
				b.Fatalf("%d pull requests, errors %v", len(list.Items), list.Errors)
			}
			b.StartTimer()
		}
		slices.Sort(took)
		b.ReportMetric(float64(took[len(took)*95/100].Microseconds())/1000, "p95-ms")
	}
	service := func(ctx context.Context) *Service {
		hub := events.NewHub(events.Options{})
		board := NewBoard(hub, st)
		board.Start(ctx)
		return &Service{Hub: hub, Board: board, Durations: summary.NewDurations(0)}
	}
	b.Run("kept", func(b *testing.B) {
		s := service(b.Context())
		_, err := s.Pulls(b.Context(), NewAccess(st, Principal{User: user}), PullQuery{})
		require.NoError(b, err)
		run(b, func(context.Context) *Service { return s })
	})
	b.Run("idle", func(b *testing.B) {
		s := service(b.Context())
		run(b, func(ctx context.Context) *Service {
			_, err := s.Pulls(ctx, NewAccess(st, Principal{User: user}), PullQuery{})
			require.NoError(b, err)
			s.Board.mu.Lock()
			defer s.Board.mu.Unlock()
			clear(s.Board.repos)
			return s
		})
	})
	b.Run("start", func(b *testing.B) { run(b, service) })
}

// BenchmarkBoardKept: the heads of a repo kept, as /heads reads them.
func BenchmarkBoardKept(b *testing.B) {
	board := NewBoard(events.NewHub(events.Options{}), nil)
	board.live = true
	repo := &model.Repo{ID: 1, Branch: "main"}
	keepHeads(board, repo)
	read := func(*model.Repo) ([]headRow, int64, error) { return nil, 0, errors.New("read, not kept") }
	of := func(e *boardEntry) *kept[[]headRow] { return &e.heads }
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := held(board, repo, "main", of, read); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkHeads: the default branch and 3 crons of each of 20 repos, all broken,
// with 60 runs each, as /heads answers them: kept by the board, and read anew.
func BenchmarkHeads(b *testing.B) {
	st := benchStore(b)
	user := &model.User{Login: "me", ForgeRemoteID: "u1", Hash: "h1"}
	require.NoError(b, st.CreateUser(user))
	now := time.Now().Unix()
	crons := []string{"asan", "nightly", "soak"}
	for r := range MaxRepos {
		name := fmt.Sprintf("r%d", r)
		repo := &model.Repo{
			UserID: user.ID, ForgeRemoteID: model.ForgeRemoteID(name), Owner: "me", Name: name, FullName: "me/" + name,
			IsActive: true, ForgeVisibility: model.VisibilityPrivate, Branch: "main",
		}
		require.NoError(b, st.CreateRepo(repo))
		require.NoError(b, st.PermUpsert(&model.Perm{UserID: user.ID, RepoID: repo.ID, Pull: true, Synced: now}))
		for _, cron := range crons {
			require.NoError(b, st.CronCreate(&model.Cron{RepoID: repo.ID, Name: cron, Schedule: "@daily", Enabled: true}, model.ChangedBy{}))
		}
		for n := range 60 {
			for _, cron := range append([]string{""}, crons...) {
				p := &model.Pipeline{
					RepoID: repo.ID, Event: model.EventPush, Branch: "main", Commit: fmt.Sprintf("%040x", n), Author: "anna", Sender: "anna",
					Status: model.StatusFailure, Message: "A change of the optimizer (#7)", Cron: cron, Created: now, Started: now, Finished: now,
				}
				if cron != "" {
					p.Event = model.EventCron
				}
				if n == 30 {
					p.Status = model.StatusSuccess
				}
				require.NoError(b, st.CreatePipeline(p))
				w := &model.Workflow{PipelineID: p.ID, PID: 1, Name: "test", State: p.Status}
				for s := range 10 {
					w.Children = append(w.Children, &model.Step{UUID: fmt.Sprintf("%d-%d", p.ID, s), PipelineID: p.ID, PID: s + 2, PPID: 1, Name: fmt.Sprint("s", s), State: p.Status, Failure: model.FailureFail})
				}
				require.NoError(b, st.WorkflowsCreate([]*model.Workflow{w}))
			}
		}
		_, err := st.PullMainJudge(repo)
		require.NoError(b, err)
	}
	hub := events.NewHub(events.Options{})
	board := NewBoard(hub, st)
	board.Start(b.Context())
	s := &Service{Hub: hub, Board: board, Durations: summary.NewDurations(0)}
	for _, anew := range []bool{false, true} {
		b.Run(map[bool]string{false: "kept", true: "anew"}[anew], func(b *testing.B) {
			var took []time.Duration
			for b.Loop() {
				if anew {
					board.mu.Lock()
					clear(board.repos)
					clear(board.trees)
					board.mu.Unlock()
				}
				start := time.Now()
				list, err := s.Heads(NewAccess(st, Principal{User: user}), nil)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := json.Marshal(list); err != nil || list.ETag() == "" {
					b.Fatal(err)
				}
				took = append(took, time.Since(start))
				if len(list.Items) != 4*MaxRepos || list.Items[0].Break == nil {
					b.Fatalf("%d rows", len(list.Items))
				}
			}
			slices.Sort(took)
			b.ReportMetric(float64(took[len(took)*95/100].Microseconds())/1000, "p95-ms")
		})
	}
	b.Run("states", func(b *testing.B) {
		for b.Loop() {
			list, err := s.RepoStates(NewAccess(st, Principal{User: user}), nil)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := json.Marshal(list); err != nil || list.ETag() == "" || list.Items[0].CronsRed != 3 {
				b.Fatal(err, list.Items[0])
			}
		}
	})
	b.Run("judge", func(b *testing.B) {
		for b.Loop() {
			if _, err := st.PullMainJudge(&model.Repo{ID: 1, ForgeRemoteID: "r0", Branch: "main"}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

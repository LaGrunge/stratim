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

package view

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// BenchmarkBoardKept: the heads of a repo kept, as /heads reads them.
func BenchmarkBoardKept(b *testing.B) {
	board := NewBoard(events.NewHub(events.Options{}), nil, nil)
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

// BenchmarkPullSourceOpen: the open pull requests of a repo, once read, as
// /pulls reads them.
func BenchmarkPullSourceOpen(b *testing.B) {
	f := &fakeForge{}
	pulls := make([]*model.PullRequest, 50)
	for i := range pulls {
		pulls[i] = &model.PullRequest{Index: model.ForgeRemoteID(fmt.Sprint(i))}
	}
	f.set(pulls, nil)
	src := NewPullSource(f.read, time.Minute)
	repo := &model.Repo{ID: 7}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := src.Open(nil, repo); err == nil {
			break
		}
		if time.Now().After(deadline) {
			b.Fatal("never read")
		}
		time.Sleep(time.Millisecond)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := src.Open(nil, repo); err != nil {
			b.Fatal(err)
		}
	}
}

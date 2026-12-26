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

package events

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// BenchmarkHubDeliver: an event appended to 200 subscribers of every event and
// read by each of them, as 200 streams of the UI and agents do. The next one
// waits until all have it: whether they sleep by then is not left to chance.
func BenchmarkHubDeliver(b *testing.B) {
	const subscribers = 200
	h := NewHub(Options{})
	ctx, cancel := context.WithCancelCause(b.Context())
	var readers, reading sync.WaitGroup
	for range subscribers {
		sub, _ := h.Subscribe(Filter{MinSeverity: Debug}, Cursor{})
		readers.Go(func() {
			defer sub.Close()
			for {
				if _, err := sub.Next(ctx); err != nil {
					return
				}
				reading.Done()
			}
		})
	}
	e := Event{Type: StepStarted, Severity: Debug, RepoID: 1, PipelineID: 2}
	b.ReportAllocs()
	for b.Loop() {
		reading.Add(subscribers)
		h.Append(e)
		reading.Wait()
	}
	b.StopTimer()
	cancel(nil)
	readers.Wait()
}

// BenchmarkEncode: a failed step with its cause, as a stream writes it.
func BenchmarkEncode(b *testing.B) {
	e := Event{
		ID: 42, Type: StepFailed, Severity: Error, RepoID: 1, Repo: "owner/repo", PipelineID: 2,
		Branch: "main", Status: string(model.StatusFailure), TS: "2027-01-15T08:00:00Z",
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Encode(e); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDifferObserve: the snapshot of a workflow of 200 steps, as each
// step's change of it is observed.
func BenchmarkDifferObserve(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	d := NewDiffer(1000, now)
	w := &model.Workflow{ID: 1, PID: 1, State: model.StatusRunning}
	for i := range 200 {
		w.Children = append(w.Children, &model.Step{ID: int64(i + 1), PID: i + 2, PPID: 1, Name: fmt.Sprint("s", i), State: model.StatusSuccess})
	}
	p := &model.Pipeline{ID: 1, Status: model.StatusRunning, Workflows: []*model.Workflow{w}}
	repo := &model.Repo{ID: 1}
	d.Observe(repo, p, now)
	b.ReportAllocs()
	for b.Loop() {
		d.Observe(repo, p, now)
	}
}

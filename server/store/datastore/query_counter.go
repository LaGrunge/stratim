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

package datastore

import (
	"context"
	"sync"
	"testing"

	"xorm.io/xorm/contexts"

	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// QueryCounter counts the statements a test store runs, for the gates on
// how many queries a request makes.
type QueryCounter struct {
	mu  sync.Mutex
	sql []string
}

// CountQueries counts the statements of a store made by NewTestStore from
// now on.
func CountQueries(t testing.TB, s store.Store) *QueryCounter {
	t.Helper()
	c := new(QueryCounter)
	st, ok := s.(*storage)
	if !ok {
		t.Fatalf("CountQueries: %T is not a store of NewTestStore", s)
	}
	st.engine.AddHook(c)
	return c
}

// Take is the statements run since the last Take, and starts again.
func (c *QueryCounter) Take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	taken := c.sql
	c.sql = nil
	return taken
}

func (c *QueryCounter) BeforeProcess(h *contexts.ContextHook) (context.Context, error) {
	return h.Ctx, nil
}

func (c *QueryCounter) AfterProcess(h *contexts.ContextHook) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sql = append(c.sql, h.SQL)
	return nil
}

// SetCreated sets when a pipeline of a store made by NewTestStore was
// created, unix seconds, which the store else sets to now.
func SetCreated(t testing.TB, s store.Store, pipelineID, created int64) {
	t.Helper()
	st, ok := s.(*storage)
	if !ok {
		t.Fatalf("SetCreated: %T is not a store of NewTestStore", s)
	}
	if _, err := st.engine.Exec("UPDATE pipelines SET created = ? WHERE id = ?", created, pipelineID); err != nil {
		t.Fatal(err)
	}
}

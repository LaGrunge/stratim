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

//go:build test && perf

package perf

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
)

// SeededEnv set tells TestPerfMigrate that the database of
// setup.DatasourceEnv holds the store TestPerfSeed filled, run of another
// code (main's): it is migrated as a server of this code starts on it.
const SeededEnv = "PERF_SEEDED"

// startBudget is how long a server may take to open a filled store and
// migrate it.
const startBudget = 10 * time.Second

// TestPerfSeed fills the database of setup.DatasourceEnv and leaves it so,
// for TestPerfMigrate of the code that comes next.
func TestPerfSeed(t *testing.T) {
	if os.Getenv(setup.DatasourceEnv) == "" {
		t.Skip("the store is left filled in MariaDB only: set " + setup.DatasourceEnv)
	}
	newWorld(t, nil)
}

// TestPerfMigrate: a server opens a store of 10 000 pipelines and migrates
// it, within startBudget. The store is the one TestPerfSeed left if
// SeededEnv is set, else one filled now and migrated again.
func TestPerfMigrate(t *testing.T) {
	datasource := os.Getenv(setup.DatasourceEnv)
	if datasource == "" {
		t.Skip("a store in memory is not opened again: set " + setup.DatasourceEnv)
	}
	if os.Getenv(SeededEnv) == "" {
		newWorld(t, nil)
	}
	r := newResults(t, "start")

	began := time.Now()
	s, err := datastore.NewEngine(&store.Opts{
		Driver: "mysql",
		Config: datasource,
		XORM:   store.XORM{MaxOpenConns: 10, MaxIdleConns: 2},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.Ping())
	require.NoError(t, s.Migrate(t.Context(), true))
	r.ms("start and migrations", time.Since(began), startBudget)
}

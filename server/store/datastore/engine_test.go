// Copyright 2021 Woodpecker Authors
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
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func testDriverConfig() (driver, config string) {
	driver = "sqlite3"
	config = ":memory:"

	if os.Getenv("WOODPECKER_DATABASE_DRIVER") != "" {
		driver = os.Getenv("WOODPECKER_DATABASE_DRIVER")
		config = os.Getenv("WOODPECKER_DATABASE_DATASOURCE")
	}
	return driver, config
}

// isPipelines tells the table of the pipelines: one is stored, and deleted, with the
// request that made it, and has its number of another table.
func isPipelines(table any) bool {
	_, ok := table.(*model.Pipeline)
	return ok
}

// withTable is the tables, with the one of the bean once.
func withTable(tables []any, bean any) []any {
	if slices.ContainsFunc(tables, func(table any) bool { return reflect.TypeOf(table) == reflect.TypeOf(bean) }) {
		return tables
	}
	return append(slices.Clone(tables), bean)
}

// newTestStore creates a new database connection for testing purposes.
// The database driver and connection string are provided by
// environment variables, with fallback to in-memory sqlite.
func newTestStore(t testing.TB, tables ...any) (store *storage, closer func()) {
	engine, err := xorm.NewEngine(testDriverConfig())
	require.NoError(t, err)

	// MaxOpenConns=1 and MaxIdleConns=1 are required for in-memory sqlite:
	// without them the pool drops idle connections, destroying the in-memory
	// schema between calls and breaking migrations.
	engine.SetMaxOpenConns(1)
	engine.SetMaxIdleConns(1)

	if slices.ContainsFunc(tables, isPipelines) {
		tables = withTable(tables, new(model.PipelineNumber))
		tables = withTable(tables, new(model.RequestKey))
	}
	tables = withTable(tables, new(model.SettingsEntry)) // the journal of what is changed there
	// deleted with a repo
	tables = withTable(tables, new(model.SecretAsks))
	tables = withTable(tables, new(model.Cron))
	for _, table := range tables {
		if err := engine.Sync(table); err != nil {
			t.Error(err)
			t.FailNow()
		}
	}

	return &storage{
		engine: engine,
	}, func() {
		for _, bean := range tables {
			if err := engine.DropIndexes(bean); err != nil {
				t.Error(err)
				t.FailNow()
			}
		}
		if err := engine.DropTables(tables...); err != nil {
			t.Error(err)
			t.FailNow()
		}
		if err := engine.Close(); err != nil {
			t.Error(err)
			t.FailNow()
		}

		dbType := engine.Dialect().URI().DBType
		if dbType == schemas.MYSQL || dbType == schemas.POSTGRES {
			// wait for mysql/postgres to sync ...
			time.Sleep(10 * time.Millisecond)
		}
	}
}

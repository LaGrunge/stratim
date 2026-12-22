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

package transient

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func TestIsStoreFailure(t *testing.T) {
	state := func(s string) (code [5]byte) {
		copy(code[:], s)
		return code
	}
	for _, err := range []error{
		driver.ErrBadConn, mysql.ErrInvalidConn, types.ErrDatabaseLocked, errors.New("database is locked"),
		&net.OpError{Op: "dial", Err: errors.New("refused")},
		&mysql.MySQLError{Number: 1205, SQLState: state("HY000"), Message: "lock wait timeout"},
		&mysql.MySQLError{Number: 1213, SQLState: state("40001"), Message: "deadlock"},
		&mysql.MySQLError{Number: 1146, SQLState: state("42S02"), Message: "no such table"},
		&pq.Error{Code: "40P01"}, &pq.Error{Code: "57P01"},
	} {
		assert.True(t, IsStoreFailure(fmt.Errorf("of a pipeline: %w", err)), "%T %v", err, err)
	}
	for _, err := range []error{
		nil, types.ErrRecordNotExist, &json.SyntaxError{}, errors.New("no idea"),
		&mysql.MySQLError{Number: 1406, SQLState: state("22001"), Message: "data too long"},
		&mysql.MySQLError{Number: 1366, SQLState: state("HY000"), Message: "incorrect string value"},
		&pq.Error{Code: "22021"},
	} {
		assert.False(t, IsStoreFailure(err), "%T %v", err, err)
	}
}

// An error of a write is the store's unless it is known to be of the values.
func TestWriteError(t *testing.T) {
	assert.NoError(t, WriteError(nil))
	unknown := errors.New("no idea")
	assert.True(t, IsStoreFailure(WriteError(unknown)))
	assert.ErrorIs(t, WriteError(unknown), unknown)
	refused := &pq.Error{Code: "23505"}
	assert.False(t, IsStoreFailure(WriteError(refused)))
	assert.True(t, IsRefusedValue(WriteError(refused)))
}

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

package types

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
)

// IsStoreFailure tells an error of the store itself, which anything asked of
// it then may meet: the connection, a lock, a timeout, a table or the disk;
// not one of the row read or written, which another row does not meet.
func IsStoreFailure(err error) bool {
	var (
		netErr net.Error
		myErr  *mysql.MySQLError
		pqErr  *pq.Error
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &myErr):
		return !aboutData(string(myErr.SQLState[:])) && myErr.Number != mysqlErrIncorrectValue
	case errors.As(err, &pqErr):
		return !aboutData(string(pqErr.Code))
	case errors.As(err, &netErr), IsDatabaseLocked(err):
		return true
	}
	for _, failure := range []error{
		context.Canceled, context.DeadlineExceeded, ErrDatabaseLocked, driver.ErrBadConn, mysql.ErrInvalidConn,
		sql.ErrConnDone, sql.ErrTxDone, io.EOF, io.ErrUnexpectedEOF,
	} {
		if errors.Is(err, failure) {
			return true
		}
	}
	return false
}

// mysqlErrIncorrectValue is a value a column does not take; its SQL state is
// the general one.
const mysqlErrIncorrectValue = 1366

// aboutData tells the SQL states of a value or a constraint.
func aboutData(state string) bool {
	return strings.HasPrefix(state, "22") || strings.HasPrefix(state, "23")
}

// IsDatabaseLocked tells a transient lock error of SQLite (SQLITE_BUSY
// "database is locked" or SQLITE_LOCKED "database table is locked").
func IsDatabaseLocked(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "database is locked") ||
		strings.Contains(err.Error(), "database table is locked"))
}

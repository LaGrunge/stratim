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
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
)

// ErrWriteFailed marks an error of a write that is not known to be about its
// values.
var ErrWriteFailed = errors.New("write failed")

// WriteError is err, of a write: marked ErrWriteFailed unless the database
// refused the values themselves. A disk that is full still answers reads, so
// an error that is not known is taken for the store's.
func WriteError(err error) error {
	if err == nil || IsRefusedValue(err) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrWriteFailed, err)
}

// IsStoreFailure tells an error of the store itself, which anything asked of
// it then may meet, whether for a while (Is) or not: the connection, a lock, a timeout, a table or the disk,
// and each a WriteError marked; not one of the row read or written, which
// another row does not meet.
func IsStoreFailure(err error) bool {
	if err == nil {
		return false
	}
	if ofDatabase, refused := databaseError(err); ofDatabase {
		return !refused
	}
	if Is(err) {
		return true
	}
	for _, failure := range []error{
		ErrWriteFailed, context.Canceled, context.DeadlineExceeded, sql.ErrTxDone, io.EOF, io.ErrUnexpectedEOF,
	} {
		if errors.Is(err, failure) {
			return true
		}
	}
	return false
}

// IsRefusedValue tells an error by which the database refused a value, or a
// row by a constraint.
func IsRefusedValue(err error) bool {
	_, refused := databaseError(err)
	return refused
}

// databaseError tells an error the database itself answered, and whether it
// is about a value or a constraint.
func databaseError(err error) (ofDatabase, refused bool) {
	var (
		myErr *mysql.MySQLError
		pqErr *pq.Error
	)
	switch {
	case errors.As(err, &myErr):
		return true, aboutData(string(myErr.SQLState[:])) || myErr.Number == mysqlErrIncorrectValue
	case errors.As(err, &pqErr):
		return true, aboutData(string(pqErr.Code))
	}
	return sqliteError(err)
}

// mysqlErrIncorrectValue is a value a column does not take; its SQL state is
// the general one.
const mysqlErrIncorrectValue = 1366

// aboutData tells the SQL states of a value or a constraint.
func aboutData(state string) bool {
	return strings.HasPrefix(state, "22") || strings.HasPrefix(state, "23")
}

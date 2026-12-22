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

//go:build cgo

package transient

import (
	"errors"

	"github.com/mattn/go-sqlite3"
)

// sqliteError is databaseError of SQLite. All but a refused value is of the
// store: the disk full or failing, a file that is read only, gone or corrupt,
// a table that is missing.
func sqliteError(err error) (ofDatabase, refused bool) {
	var liteErr sqlite3.Error
	if !errors.As(err, &liteErr) {
		return false, false
	}
	switch liteErr.Code {
	case sqlite3.ErrConstraint, sqlite3.ErrTooBig, sqlite3.ErrMismatch:
		return true, true
	default:
		return true, false
	}
}

// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package migration

import (
	"src.techknowlogick.com/xormigrate"
	"xorm.io/xorm"
)

// The key of main_breaks was the repo alone; now a repo has a row for each cron
// too. A key is not changed by the sync of the models: the table is made anew, and
// filled as the server starts.
var dropMainBreaks = xormigrate.Migration{
	ID: "drop-main-breaks",
	MigrateSession: func(sess *xorm.Session) error {
		_, err := sess.Exec("DROP TABLE IF EXISTS main_breaks")
		return err
	},
}

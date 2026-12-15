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

package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckoutEnvName(t *testing.T) {
	assert.Equal(t, "SERVER", Checkout{Repo: "MariaDB/server"}.EnvName(), "the repository's name, upper-cased")
	assert.Equal(t, "MARIADB_COLUMNSTORE_ENGINE", Checkout{Repo: "m/mariadb-columnstore-engine"}.EnvName(), "- and . made _")
	assert.Equal(t, "MDB", Checkout{Repo: "MariaDB/server", Name: "mdb"}.EnvName(), "the name given, upper-cased")
}

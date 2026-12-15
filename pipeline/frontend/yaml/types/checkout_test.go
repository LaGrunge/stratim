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
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestCheckoutEnvName(t *testing.T) {
	assert.Equal(t, "SERVER", Checkout{Repo: "MariaDB/server"}.EnvName(), "the repository's name, upper-cased")
	assert.Equal(t, "MARIADB_COLUMNSTORE_ENGINE", Checkout{Repo: "m/mariadb-columnstore-engine"}.EnvName(), "- and . made _")
	assert.Equal(t, "MDB", Checkout{Repo: "MariaDB/server", Name: "mdb"}.EnvName(), "the name given, upper-cased")
}

func TestCheckoutClone(t *testing.T) {
	var w struct {
		Checkout []Checkout `yaml:"checkout"`
	}
	err := yaml.Unmarshal([]byte(`checkout:
  - repo: a/plain
  - repo: a/all
    path: all
    depth: 0
    submodules: true
  - repo: a/some
    path: some
    submodules: { skip: [x, y/z] }
  - repo: a/none
    path: none
    submodules: false
`), &w)
	require.NoError(t, err)
	plain, all, some, none := w.Checkout[0], w.Checkout[1], w.Checkout[2], w.Checkout[3]

	assert.Equal(t, 1, plain.CloneDepth())
	assert.True(t, plain.Submodules.IsZero())
	assert.Equal(t, 0, all.CloneDepth())
	assert.Equal(t, CheckoutSubmodules{Init: true}, all.Submodules)
	assert.Equal(t, CheckoutSubmodules{Init: true, Skip: []string{"x", "y/z"}}, some.Submodules)
	assert.Equal(t, CheckoutSubmodules{}, none.Submodules)

	out, err := yaml.Marshal(w)
	require.NoError(t, err)
	var again struct {
		Checkout []Checkout `yaml:"checkout"`
	}
	require.NoError(t, yaml.Unmarshal(out, &again))
	assert.Equal(t, w, again)

	assert.Error(t, yaml.Unmarshal([]byte("checkout: [ { repo: a/b, submodules: maybe } ]"), &w))
}

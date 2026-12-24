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

package secret

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

func TestShowHeld(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, showHeld(&out, &woodpecker.SecretsHeld{
		DefaultBranch: "main", External: true, Unsure: []woodpecker.SecretAsksUnsure{{Reason: "variables", Branch: "main", Pipeline: 812}, {Reason: "later"}},
		Items: []woodpecker.SecretHeld{
			{Name: "token", Source: "repo", Overrides: []string{"org", "server"}, Events: []string{"push", "tag"}, Asked: "yes", AskedBy: []woodpecker.SecretAskedBy{{Workflow: "mtr", Branch: "main"}, {Workflow: "packages", Branch: "fix"}}},
			{Name: "old", Source: "server", Images: []string{"plugin"}, Asked: "unknown"},
			{Name: "none", Source: "org", Asked: "no"},
		},
	}))
	assert.Equal(t, `SECRET  FROM    OVERRIDES   EVENTS    PLUGINS  ASKED FOR BY
token   repo    org,server  push,tag  -        mtr, packages (fix)
old     server  -           -         plugin   not known
none    org     -           -         -        nobody
A service outside the server gives more, which are not listed and come first.
More steps may ask: the jsonnet config reads the variables of a run (main #812).
More steps may ask: later.
`, out.String())
}

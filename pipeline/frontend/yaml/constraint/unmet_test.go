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

package constraint

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
)

func TestUnmet(t *testing.T) {
	t.Parallel()

	m := metadata.Metadata{Curr: metadata.Pipeline{Event: metadata.EventManual, Commit: metadata.Commit{Branch: "main", Ref: "refs/heads/main"}}}
	env := map[string]string{"TIER": "light"}
	for _, tt := range []struct {
		name, when string
		want       *Unmet
	}{
		{"it matches", "{event: manual}", nil},
		{"no conditions", "[]", nil},
		{"one of two matches", "[{event: cron}, {event: manual}]", nil},
		{"other events", "[{event: [push, cron]}, {event: [cron, tag]}]", &Unmet{Kind: UnmetEvent, Want: []string{"push", "cron", "tag"}}},
		{"other branches", "{event: manual, branch: [release/*, '10.6']}", &Unmet{Kind: UnmetBranch, Want: []string{"release/*", "10.6"}}},
		{"all branches but it", "{branch: {exclude: main}}", &Unmet{Kind: UnmetBranch, Except: []string{"main"}}},
		{"another ref", "{ref: refs/tags/*}", &Unmet{Kind: UnmetOther}},
		{"evaluate", `{evaluate: 'TIER == "full"'}`, &Unmet{Kind: UnmetEvaluate, Want: []string{`TIER == "full"`}}},
		{"the closest", `[{event: cron}, {evaluate: 'TIER == "full"'}, {branch: other}]`, &Unmet{Kind: UnmetEvaluate, Want: []string{`TIER == "full"`}}},
		{"the cron counts for crons only", `{event: [manual, cron], cron: nightly, evaluate: 'TIER == "full"'}`, &Unmet{Kind: UnmetEvaluate, Want: []string{`TIER == "full"`}}},
		{"an event before a branch", "{event: cron, branch: other}", &Unmet{Kind: UnmetEvent, Want: []string{"cron"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var when When
			require.NoError(t, yaml.Unmarshal([]byte(tt.when), &when))
			got, err := when.Unmet(m, true, map[string]string{"TIER": env["TIER"]})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	broken := When{Constraints: []Constraint{{Evaluate: "TIER =="}}}
	_, err := broken.Unmet(m, true, make(map[string]string))
	assert.Error(t, err)
}

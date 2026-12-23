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

// TestPathOfOpenPushes: the path filter of a push counts the files of those
// before it that nothing passed with, and never matches less for them.
func TestPathOfOpenPushes(t *testing.T) {
	goFiles := &metadata.OpenPushes{ChangedFiles: []string{"server/a.go"}, Messages: []string{"feat: a [ALL]"}}
	for _, tt := range []struct {
		name, when string
		files      []string
		open       *metadata.OpenPushes
		want       bool
	}{
		{"none open", `{path: "server/**"}`, []string{"web/a.ts"}, nil, false},
		{"include", `{path: "server/**"}`, []string{"web/a.ts"}, goFiles, true},
		{"include, of neither", `{path: "docs/**"}`, []string{"web/a.ts"}, goFiles, false},
		{"exclude all of its own", `{path: {exclude: ["web/**"]}}`, []string{"web/a.ts"}, goFiles, true},
		{"exclude all of both", `{path: {exclude: ["web/**", "server/**"]}}`, []string{"web/a.ts"}, goFiles, false},
		{"include and exclude", `{path: {include: ["server/**"], exclude: ["**/*.go", "web/**"]}}`, []string{"web/a.ts"}, goFiles, false},
		{"the message of an earlier one", `{path: {include: ["docs/**"], ignore_message: "[all]"}}`, []string{"web/a.ts"}, goFiles, true},
		{"no files of its own, on_empty", `{path: "docs/**"}`, nil, goFiles, true},
		{"no files of its own, not on_empty", `{path: {include: ["docs/**"], on_empty: false}}`, nil, goFiles, false},
		{"no files of its own, those of the earlier", `{path: {include: ["server/**"], on_empty: false}}`, nil, goFiles, true},
		{"no files of an earlier, on_empty", `{path: "docs/**"}`, []string{"web/a.ts"}, &metadata.OpenPushes{NoFiles: true}, true},
		{"no files of an earlier, not on_empty", `{path: {include: ["docs/**"], on_empty: false}}`, []string{"web/a.ts"}, &metadata.OpenPushes{NoFiles: true}, false},
		{"everything", `{path: {include: ["docs/**"], on_empty: false}}`, []string{"web/a.ts"}, &metadata.OpenPushes{Everything: true}, true},
		{"everything, of another branch", `{path: "docs/**", branch: next}`, []string{"web/a.ts"}, &metadata.OpenPushes{Everything: true}, false},
	} {
		var when When
		require.NoError(t, yaml.Unmarshal([]byte(tt.when), &when), tt.name)
		got, err := when.Match(metadata.Metadata{Curr: metadata.Pipeline{
			Event: metadata.EventPush, Commit: metadata.Commit{Branch: "main", ChangedFiles: tt.files, OpenPushes: tt.open},
		}}, false, nil)
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.want, got, tt.name)
	}
}

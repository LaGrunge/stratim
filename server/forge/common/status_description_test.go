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

package common

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestStatusDescription(t *testing.T) {
	long := strings.Repeat("ё", 200)
	tests := []struct {
		name  string
		state model.StatusValue
		note  string
		limit int
		want  string
	}{
		{name: "no note", state: model.StatusFailure, limit: 140, want: "Pipeline failed"},
		{name: "blank note", state: model.StatusFailure, note: " \n\t", limit: 140, want: "Pipeline failed"},
		{name: "forge shows no notes", state: model.StatusSuccess, note: "3 tests failed", want: "Pipeline was successful"},
		{name: "note", state: model.StatusFailure, note: "3 tests failed", limit: 140, want: "3 tests failed"},
		{name: "note on one line", state: model.StatusFailure, note: "3 tests failed\n  since abc123 ", limit: 140, want: "3 tests failed since abc123"},
		{name: "note as long as the limit", state: model.StatusFailure, note: strings.Repeat("ё", 140), limit: 140, want: strings.Repeat("ё", 140)},
		{name: "note cut", state: model.StatusFailure, note: long, limit: 140, want: strings.Repeat("ё", 139) + "…"},
		{name: "note cut to one", state: model.StatusFailure, note: "ab", limit: 1, want: "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StatusDescription(tt.state, tt.note, tt.limit)
			assert.Equal(t, tt.want, got)
			if tt.limit > 0 {
				assert.LessOrEqual(t, utf8.RuneCountInString(got), max(tt.limit, len("Pipeline was successful")))
			}
		})
	}
}

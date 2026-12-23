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

package model

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func push(number int64, status StatusValue) *Pipeline {
	return &Pipeline{Number: number, Status: status, PathScope: &PathScope{}}
}

func restartOf(number, of int64, status StatusValue) *Pipeline {
	return &Pipeline{Number: number, Status: status, PathScope: &PathScope{Push: of}}
}

func TestScopePaths(t *testing.T) {
	selected := push(4, StatusSuccess)
	selected.SelectedWorkflow = "web"
	unscoped := push(4, StatusSuccess)
	unscoped.PathScope = nil
	for _, tt := range []struct {
		name   string
		before []*Pipeline // the oldest first
		want   []int64
	}{
		{"the first push", nil, nil},
		{"after a green one", []*Pipeline{push(1, StatusFailure), push(2, StatusSuccess)}, nil},
		{"all that did not pass", []*Pipeline{
			push(1, StatusSuccess), push(2, StatusFailure), push(3, StatusKilled), push(4, StatusError), push(5, StatusDeclined), push(6, StatusBlocked),
			push(7, StatusRunning), push(8, StatusPending), push(9, StatusCreated), push(10, StatusCanceled), push(11, StatusTimeout), push(12, StatusSkipped),
		}, []int64{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}},
		{"one restarted, and passed", []*Pipeline{push(1, StatusFailure), restartOf(2, 1, StatusSuccess)}, nil},
		{"one restarted, and failed", []*Pipeline{push(1, StatusFailure), restartOf(2, 1, StatusFailure), push(3, StatusFailure)}, []int64{1, 3}},
		{"a restart passed, of a push before others", []*Pipeline{push(1, StatusFailure), push(2, StatusFailure), push(3, StatusFailure), restartOf(4, 2, StatusSuccess)}, []int64{3}},
		{"an older passed after a newer failed", []*Pipeline{push(1, StatusFailure), push(2, StatusSuccess), push(3, StatusFailure)}, []int64{3}},
		{"the push deleted, its restart failed", []*Pipeline{push(1, StatusSuccess), restartOf(3, 2, StatusFailure)}, []int64{3}},
		{"passed, but only one workflow was selected", []*Pipeline{push(3, StatusFailure), selected}, []int64{3, 4}},
		{"passed, but counted its own files only", []*Pipeline{push(3, StatusFailure), unscoped}, []int64{3}},
	} {
		slices.Reverse(tt.before)
		assert.Equal(t, &PathScope{Since: tt.want}, ScopePaths(false, tt.before), tt.name)
	}
	assert.Equal(t, &PathScope{FilesUnknown: true, Everything: PathsFilesUnknown}, ScopePaths(true, []*Pipeline{push(1, StatusSuccess)}), "a force push")
}

func TestScopePathsLimit(t *testing.T) {
	red := func(from, n int64) (before []*Pipeline) {
		for i := from + n - 1; i >= from; i-- {
			before = append(before, push(i, StatusFailure))
		}
		return before
	}
	assert.Len(t, ScopePaths(false, red(1, MaxOpenPushes)).Since, MaxOpenPushes)
	assert.Equal(t, &PathScope{Everything: PathsTooManyPipelines}, ScopePaths(false, red(1, MaxOpenPushes+1)))
	assert.Len(t, ScopePaths(false, append(red(2, MaxOpenPushes), push(1, StatusSuccess))).Since, MaxOpenPushes)
	// the restart of the oldest passed: those since are too many still
	assert.Equal(t, &PathScope{Everything: PathsTooManyPipelines},
		ScopePaths(false, append([]*Pipeline{restartOf(90, 1, StatusSuccess)}, red(39, MaxOpenPushes)...)))
}

func TestPathScopeOpen(t *testing.T) {
	changed := func(message string, files ...string) *Pipeline {
		return &Pipeline{Message: message, ChangedFiles: files, PathScope: &PathScope{}}
	}
	s := &PathScope{Since: []int64{1, 2}}
	assert.Equal(t, &OpenPushes{ChangedFiles: []string{"a", "b", "c"}, Messages: []string{"x", "y"}}, s.Open([]*Pipeline{changed("x", "a", "b"), changed("y", "b", "c")}))
	assert.Equal(t, []int64{1, 2}, s.Since)
	assert.Equal(t, &OpenPushes{ChangedFiles: []string{"a"}, NoFiles: true, Messages: []string{"", ""}}, s.Open([]*Pipeline{changed("", "a"), changed("")}))

	everything := func(name string, why PathsEverything, pushes ...*Pipeline) {
		s := &PathScope{Since: []int64{1, 2}}
		assert.Equal(t, &OpenPushes{Everything: true}, s.Open(pushes), name)
		assert.Equal(t, &PathScope{Everything: why}, s, name)
	}
	everything("one deleted", PathsFilesUnknown, changed("", "a"))
	cut := changed("", "a")
	cut.PathScope.FilesUnknown = true
	everything("a list cut off", PathsFilesUnknown, changed("", "a"), cut)
	everything("no list, and whether it was told is not known", PathsFilesUnknown, changed("", "a"), &Pipeline{})
	many := make([]string, MaxOpenFiles)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	assert.False(t, (&PathScope{Since: []int64{1, 2}}).Open([]*Pipeline{changed("", many...), changed("", "7")}).Everything, "each once")
	everything("too many files", PathsTooManyFiles, changed("", many...), changed("", "one more"))
}

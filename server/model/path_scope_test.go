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

// pushed is the pipeline of the push of the commit c<number> on the one before
// it, or on the one given.
func pushed(number int64, status StatusValue, before ...string) *Pipeline {
	at := fmt.Sprintf("c%d", number-1)
	if len(before) > 0 {
		at = before[0]
	}
	return &Pipeline{Number: number, Created: number, Commit: fmt.Sprintf("c%d", number), Status: status, PathScope: &PathScope{Before: at}}
}

func restartOf(number int64, of *Pipeline, status StatusValue) *Pipeline {
	return &Pipeline{Number: number, Parent: of.Number, Created: number, Commit: of.Commit, Status: status, PathScope: of.PathScope}
}

const newBranch = "0000000000000000000000000000000000000000"

func TestScopePaths(t *testing.T) {
	const red, green = StatusFailure, StatusSuccess
	with := func(p *Pipeline, change func(*Pipeline)) *Pipeline {
		change(p)
		return p
	}
	since := func(numbers ...int64) PathScope { return PathScope{Since: numbers} }
	why := func(why PathsEverything) PathScope { return PathScope{Everything: why} }
	unscoped := func(p *Pipeline) { p.PathScope = nil }
	untold := func(p *Pipeline) { p.PathScope = &PathScope{} }
	for _, tt := range []struct {
		name   string
		before []*Pipeline // the oldest first
		unrun  []*UnrunPush
		own    string
		want   PathScope
	}{
		{"the first push of a branch", nil, nil, newBranch, why(PathsNonePassed)},
		{"the first push known", nil, nil, "c1", why(PathsFilesUnknown)},
		{"after a green one", []*Pipeline{pushed(1, red), pushed(2, green)}, nil, "c2", since()},
		{"none passed since the branch was made", []*Pipeline{pushed(1, red, newBranch), pushed(2, red)}, nil, "c2", why(PathsNonePassed)},
		{"all that did not pass", []*Pipeline{
			pushed(1, green), pushed(2, red), pushed(3, StatusKilled), pushed(4, StatusError), pushed(5, StatusDeclined), pushed(6, StatusBlocked),
			pushed(7, StatusRunning), pushed(8, StatusPending), pushed(9, StatusCreated), pushed(10, StatusCanceled), pushed(11, StatusTimeout), pushed(12, StatusSkipped),
		}, nil, "c12", since(2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12)},
		{"one restarted, and passed", []*Pipeline{pushed(1, red), restartOf(2, pushed(1, red), green)}, nil, "c1", since()},
		{"one restarted, and failed", []*Pipeline{pushed(1, green), pushed(2, red), restartOf(3, pushed(2, red), red)}, nil, "c2", since(2)},
		{"a restart passed, of a push before others", []*Pipeline{pushed(1, red), pushed(2, red), pushed(3, red), restartOf(4, pushed(2, red), green)}, nil, "c3", since(3)},
		{"the push deleted, its restart failed", []*Pipeline{pushed(1, green), restartOf(3, pushed(2, red), red)}, nil, "c2", since(3)},
		{"the red one before was deleted", []*Pipeline{pushed(1, green)}, nil, "c2", why(PathsFilesUnknown)},
		{"one deleted from the middle", []*Pipeline{pushed(1, green), pushed(3, red)}, nil, "c3", why(PathsFilesUnknown)},
		{"passed, but only one workflow was selected", []*Pipeline{pushed(1, green), with(pushed(2, green), func(p *Pipeline) { p.SelectedWorkflow = "web" })}, nil, "c2", since(2)},
		{"passed, but counted its own files only", []*Pipeline{with(pushed(1, green), unscoped), pushed(2, red)}, nil, "c2", why(PathsNonePassed)},
		{"a list cut off", []*Pipeline{pushed(1, green), with(pushed(2, red), func(p *Pipeline) { p.PathScope.FilesUnknown = true })}, nil, "c2", why(PathsFilesUnknown)},
		{"a list cut off, before one that passed", []*Pipeline{with(pushed(1, red), func(p *Pipeline) { p.PathScope.FilesUnknown = true }), pushed(2, green)}, nil, "c2", since()},
		{"the webhooks came in another order", []*Pipeline{pushed(1, green), pushed(3, red), pushed(2, red)}, nil, "c3", since(2, 3)},
		{"set back to one that passed", []*Pipeline{pushed(1, green), pushed(2, red), pushed(3, red)}, nil, "c1", since()},
		{"back and forth", []*Pipeline{pushed(1, red, "c2"), pushed(2, red)}, nil, "c2", why(PathsFilesUnknown)},

		{"one skipped", []*Pipeline{pushed(1, green), pushed(2, red)}, []*UnrunPush{{ID: 7, Commit: "s", Before: "c2"}}, "s", PathScope{Since: []int64{2}, Unrun: []int64{7}}},
		{"one skipped, before one that passed", []*Pipeline{pushed(2, green, "s")}, []*UnrunPush{{ID: 7, Commit: "s", Before: "c1"}}, "c2", since()},
		{"none of the filters matched", nil, []*UnrunPush{{ID: 7, Commit: "s", Before: "c2", Passed: true}}, "s", since()},
		{"one skipped, its list cut off", []*Pipeline{pushed(1, green)}, []*UnrunPush{{ID: 7, Commit: "s", Before: "c1", FilesUnknown: true}}, "s", why(PathsFilesUnknown)},
		{"one being deleted", []*Pipeline{pushed(1, green), pushed(2, StatusCreated)}, []*UnrunPush{{ID: 7, Commit: "c2", Before: "c1"}}, "c2", since(2)},

		{"a forge that does not tell", []*Pipeline{with(pushed(1, green), untold), with(pushed(2, red), untold), with(pushed(4, red), untold)}, []*UnrunPush{{ID: 7, Commit: "s", Created: 3}}, "", PathScope{Since: []int64{2, 4}, Unrun: []int64{7}}},
		{"a forge that does not tell, a restart passed", []*Pipeline{with(pushed(1, red), untold), with(pushed(2, red), untold), restartOf(3, with(pushed(1, red), untold), green)}, nil, "", since(2)},
		{"a forge that does not tell, the push restarted deleted", []*Pipeline{with(pushed(2, red), untold), restartOf(3, with(pushed(1, red), untold), green)}, nil, "", why(PathsFilesUnknown)},
		{"a forge that does not tell, that one before others", []*Pipeline{with(pushed(2, red), untold), restartOf(3, with(pushed(1, red), untold), green), with(pushed(4, green), untold), with(pushed(5, red), untold)}, nil, "", since(5)},
		{"the push restarted deleted, the restart passed", []*Pipeline{pushed(2, red), restartOf(3, pushed(1, red), green)}, nil, "c2", since(2)},
		{"a forge that does not tell, none passed", []*Pipeline{with(pushed(1, red), untold)}, nil, "", why(PathsNonePassed)},
		{"a forge that does not tell, in one second", []*Pipeline{with(pushed(1, green), untold)}, []*UnrunPush{{ID: 7, Commit: "s", Created: 1}}, "", PathScope{Unrun: []int64{7}}},
	} {
		slices.Reverse(tt.before)
		tt.want.Before = tt.own
		assert.Equal(t, &tt.want, ScopePaths(PathScope{Before: tt.own}, tt.before, tt.unrun), tt.name)
	}
	assert.Equal(t, &PathScope{Before: "c1", FilesUnknown: true, Everything: PathsFilesUnknown},
		ScopePaths(PathScope{Before: "c1", FilesUnknown: true, Everything: PathsFilesUnknown}, []*Pipeline{pushed(1, green)}, nil), "a force push")
}

func TestScopePathsLimit(t *testing.T) {
	red := func(from, n int64) (before []*Pipeline) {
		for i := from + n - 1; i >= from; i-- {
			before = append(before, pushed(i, StatusFailure))
		}
		return before
	}
	scope := func(own string, before []*Pipeline, unrun ...*UnrunPush) *PathScope {
		return ScopePaths(PathScope{Before: own}, before, unrun)
	}
	tooMany := func(own string) *PathScope { return &PathScope{Before: own, Everything: PathsTooManyPipelines} }
	assert.Len(t, scope("c51", append(red(2, MaxOpenPushes), pushed(1, StatusSuccess))).Since, MaxOpenPushes)
	assert.Equal(t, tooMany("c52"), scope("c52", red(2, MaxOpenPushes+1)))
	assert.Equal(t, tooMany(""), scope("", red(2, MaxOpenPushes+1)[:MaxOpenPushes+1]))
	// the push a restart is of is not among them: where it was is not known
	untold := red(9, MaxOpenPushes)
	for _, p := range untold {
		p.PathScope = &PathScope{}
	}
	old := &Pipeline{Number: 1, Commit: "c1", PathScope: &PathScope{}}
	assert.Equal(t, tooMany(""), scope("", append([]*Pipeline{restartOf(60, old, StatusSuccess)}, untold...)))
	// one without a pipeline is one of them
	assert.Equal(t, tooMany("s"), scope("s", append(red(2, MaxOpenPushes), pushed(1, StatusSuccess)), &UnrunPush{ID: 7, Commit: "s", Before: "c51"}))
}

func TestPathScopeOpen(t *testing.T) {
	changed := func(message string, files ...string) *Pipeline {
		return &Pipeline{Message: message, ChangedFiles: files}
	}
	s := &PathScope{Since: []int64{1, 2}, Unrun: []int64{7}}
	skipped := []*UnrunPush{{Message: "z", ChangedFiles: []string{"d", "a"}}}
	assert.Equal(t, &OpenPushes{ChangedFiles: []string{"a", "b", "c", "d"}, Messages: []string{"x", "y", "z"}}, s.Open([]*Pipeline{changed("x", "a", "b"), changed("y", "b", "c")}, skipped))
	assert.Equal(t, []int64{1, 2}, s.Since)
	assert.Equal(t, &OpenPushes{ChangedFiles: []string{"a", "d"}, NoFiles: true, Messages: []string{"", "", "z"}}, s.Open([]*Pipeline{changed("", "a"), changed("")}, skipped))

	everything := func(name string, why PathsEverything, unrun []*UnrunPush, pushes ...*Pipeline) {
		s := &PathScope{Since: []int64{1, 2}, Unrun: []int64{7}}
		assert.Equal(t, &OpenPushes{Everything: true}, s.Open(pushes, unrun), name)
		assert.Equal(t, &PathScope{Everything: why}, s, name)
	}
	everything("one deleted", PathsFilesUnknown, skipped, changed("", "a"))
	everything("one without a pipeline deleted", PathsFilesUnknown, nil, changed("", "a"), changed(""))
	many := make([]string, MaxOpenFiles-1)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	two := &PathScope{Since: []int64{1, 2}}
	assert.False(t, two.Open([]*Pipeline{changed("", many...), changed("", "7", "one more")}, nil).Everything, "each once")
	everything("too many files", PathsTooManyFiles, skipped, changed("", many...), changed("", "one more"))
}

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
	"cmp"
	"slices"
)

const (
	// MaxOpenPushes is how many pipelines a path filter looks back for the
	// pushes to the default branch that did not pass; MaxOpenFiles how many
	// changed files of them it is compared with. Beyond either it matches.
	MaxOpenPushes = 50
	MaxOpenFiles  = 5000
)

// PathsEverything is why the path filters of a pipeline match whatever changed.
type PathsEverything string //	@name	PathsEverything

const (
	// PathsTooManyPipelines: no push passed among the last MaxOpenPushes
	// pipelines.
	PathsTooManyPipelines PathsEverything = "too_many_pipelines"
	// PathsTooManyFiles: more than MaxOpenFiles changed since one passed.
	PathsTooManyFiles PathsEverything = "too_many_files"
	// PathsFilesUnknown: the changed files of a push are not all known.
	PathsFilesUnknown PathsEverything = "files_unknown"
)

// PathScope is what the path filters of a push to the default branch are
// compared with beside its own files: those of the pushes before it since the
// last that passed. So one that passes tells that all before it is good too,
// also if it ran only some of the workflows: the others match no file changed
// since they passed.
type PathScope struct {
	// Push is the number of the pipeline of the push itself, of a restart: it
	// has the files and the scope of that one. 0 is the pipeline itself.
	Push int64 `json:"push,omitempty"`
	// Since are the numbers of the earlier pushes counted, the oldest first.
	Since []int64 `json:"since,omitempty"`
	// Everything is why the filters match whatever changed, if they do.
	Everything PathsEverything `json:"everything,omitempty"`
	// FilesUnknown: the forge did not tell all changed files of the push.
	FilesUnknown bool `json:"files_unknown,omitempty"`
} //	@name	PathScope

// OpenPushes are the changes of the pushes of a PathScope.
type OpenPushes struct {
	// Everything: count any file as changed.
	Everything bool `json:"everything,omitempty"`
	// ChangedFiles are those of all of them. NoFiles tells that one had none.
	ChangedFiles []string `json:"changed_files,omitempty"`
	NoFiles      bool     `json:"no_files,omitempty"`
	// Messages are those of their commits.
	Messages []string `json:"-"`
}

// PushOf is the number of the pipeline of the push the pipeline is of: its own,
// or that of the one it restarts.
func (p *Pipeline) PushOf() int64 {
	if p.PathScope == nil {
		return p.Number
	}
	return cmp.Or(p.PathScope.Push, p.Number)
}

// passedWhole tells whether the pipeline passed, and ran all that was selected.
func (p *Pipeline) passedWhole() bool {
	return p.Status == StatusSuccess && p.SelectedWorkflow == ""
}

// ScopePaths tells the scope of the path filters of a push, of the pipelines of
// the pushes to its branch made before it, restarts among them, the newest
// first: all, or the MaxOpenPushes+1 newest.
//
// A pipeline without a scope, made while its branch was not the default one,
// counted its own files only: that it passed tells nothing of those before it.
func ScopePaths(filesUnknown bool, before []*Pipeline) *PathScope {
	scope := &PathScope{FilesUnknown: filesUnknown}
	if filesUnknown {
		scope.Everything = PathsFilesUnknown
		return scope
	}
	// a restart that passed tells of the push it restarted, not of those since
	var passed int64
	for _, p := range before {
		if p.PathScope != nil && p.passedWhole() {
			passed = max(passed, p.PushOf())
		}
	}
	if len(before) > MaxOpenPushes && before[MaxOpenPushes].Number > passed {
		scope.Everything = PathsTooManyPipelines
		return scope
	}
	numbers := make(map[int64]bool, len(before))
	for _, p := range before {
		numbers[p.Number] = true
	}
	for _, p := range before {
		push := p.PushOf()
		if push <= passed || p.PathScope == nil && p.passedWhole() {
			continue
		}
		if !numbers[push] {
			push = p.Number // the push itself was deleted, its restart has its files
		}
		if !slices.Contains(scope.Since, push) {
			scope.Since = append(scope.Since, push)
		}
	}
	slices.Sort(scope.Since)
	return scope
}

// Open are the changes of the pushes the scope counts, given with their files.
// It sets why the filters match whatever changed, if that turns out now.
func (s *PathScope) Open(pushes []*Pipeline) *OpenPushes {
	everything := func(why PathsEverything) *OpenPushes {
		s.Since, s.Everything = nil, why
		return &OpenPushes{Everything: true}
	}
	if s.Everything != "" {
		return everything(s.Everything)
	}
	if len(pushes) < len(s.Since) {
		return everything(PathsFilesUnknown) // one was deleted
	}
	open := &OpenPushes{}
	files := make(map[string]struct{})
	for _, p := range pushes {
		if p.PathScope != nil && p.PathScope.FilesUnknown || p.PathScope == nil && len(p.ChangedFiles) == 0 {
			return everything(PathsFilesUnknown)
		}
		open.NoFiles = open.NoFiles || len(p.ChangedFiles) == 0
		open.Messages = append(open.Messages, p.Message)
		for _, f := range p.ChangedFiles {
			if _, ok := files[f]; ok {
				continue
			}
			files[f] = struct{}{}
			open.ChangedFiles = append(open.ChangedFiles, f)
			if len(files) > MaxOpenFiles {
				return everything(PathsTooManyFiles)
			}
		}
	}
	return open
}

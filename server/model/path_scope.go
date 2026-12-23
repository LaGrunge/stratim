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
	"strings"
)

const (
	// MaxOpenPushes is how many pushes to the default branch that did not pass a
	// path filter counts; MaxOpenFiles how many changed files of them it is
	// compared with. Beyond either it matches.
	MaxOpenPushes = 50
	MaxOpenFiles  = 5000
	// MaxUnrunPushes is how many pushes without a pipeline are kept of a repo.
	MaxUnrunPushes = 100
)

// PathsEverything is why the path filters of a pipeline match whatever changed.
type PathsEverything string //	@name	PathsEverything

const (
	// PathsNonePassed: no push passed yet whose filters counted all that changed
	// before it, as of a new branch.
	PathsNonePassed PathsEverything = "none_passed"
	// PathsTooManyPipelines: none among the last MaxOpenPushes.
	PathsTooManyPipelines PathsEverything = "too_many_pipelines"
	// PathsTooManyFiles: more than MaxOpenFiles changed since one passed.
	PathsTooManyFiles PathsEverything = "too_many_files"
	// PathsFilesUnknown: the changed files of a push are not all known, or it is
	// not known itself.
	PathsFilesUnknown PathsEverything = "files_unknown"
)

// PathScope is what the path filters of a push to the default branch are
// compared with beside its own files: those of the pushes before it since the
// last that passed. So one that passes tells that all before it is good too,
// also if it ran only some of the workflows: the others match no file changed
// since they passed. A restart has the scope of what it restarts.
type PathScope struct {
	// Before is the commit the branch was at before the push; blank if the
	// forge does not tell it, zeros of a new branch.
	Before string `json:"before,omitempty"`
	// Since are the numbers of the pipelines of the earlier pushes counted, the
	// oldest first; Unrun the ids of those without a pipeline.
	Since []int64 `json:"since,omitempty"`
	Unrun []int64 `json:"unrun,omitempty"`
	// Everything is why the filters match whatever changed, if they do.
	Everything PathsEverything `json:"everything,omitempty"`
	// FilesUnknown: the forge did not tell all changed files of the push.
	FilesUnknown bool `json:"files_unknown,omitempty"`
} //	@name	PathScope

// UnrunPush is a push to the default branch that no pipeline is kept of.
type UnrunPush struct {
	ID     int64  `xorm:"pk autoincr 'id'"`
	RepoID int64  `xorm:"NOT NULL INDEX 'repo_id'"`
	Branch string `xorm:"VARCHAR(500) NOT NULL DEFAULT '' 'branch'"`
	Commit string `xorm:"VARCHAR(250) NOT NULL DEFAULT '' 'commit'"`
	Before string `xorm:"VARCHAR(250) NOT NULL DEFAULT '' 'before_commit'"`
	// Passed: its filters counted all that changed before it, and none matched.
	// Else it was skipped, or had no config.
	Passed       bool     `xorm:"NOT NULL DEFAULT false 'passed'"`
	FilesUnknown bool     `xorm:"NOT NULL DEFAULT false 'files_unknown'"`
	ChangedFiles []string `xorm:"LONGTEXT 'changed_files'"`
	Message      string   `xorm:"LONGTEXT 'message'"`
	Created      int64    `xorm:"created NOT NULL DEFAULT 0 'created'"`
}

// TableName is the table of the pushes without a pipeline.
func (UnrunPush) TableName() string { return "unrun_pushes" }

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

// push is a push of one commit to the default branch, and all that ran of it.
type push struct {
	number, unrun int64 // of the pipeline, or the push without one, with its files
	before        string
	created       int64
	// passed: a pipeline of it did, or a restart, whose filters counted all that
	// changed before it; scoped: it is known what is before it.
	passed, scoped, filesUnknown bool
	// placed: it is known where it is among the others: not of one whose first
	// pipeline is a restart, as that came later.
	placed bool
}

// pushesOf are the pushes of the pipelines and of those without one, by commit,
// and in the order they came, the newest first.
func pushesOf(pipelines []*Pipeline, unrun []*UnrunPush) (byCommit map[string]*push, newest []*push) {
	byCommit = make(map[string]*push)
	of := func(commit string, created int64) *push {
		p := byCommit[commit]
		if p == nil {
			p = &push{created: created, placed: true}
			byCommit[commit] = p
			newest = append(newest, p)
		}
		p.created = min(p.created, created)
		return p
	}
	// the oldest pipeline of a commit is that of the push, the others restart it
	for _, pl := range slices.Backward(pipelines) {
		known := byCommit[pl.Commit] != nil
		p := of(pl.Commit, pl.Created)
		p.placed = known && p.placed || !known && pl.Parent == 0
		s := pl.PathScope
		if s == nil {
			continue // made while its filters counted its own files only
		}
		if !p.scoped {
			p.scoped, p.number, p.before, p.filesUnknown = true, pl.Number, s.Before, s.FilesUnknown
		}
		p.passed = p.passed || pl.Status == StatusSuccess && pl.SelectedWorkflow == ""
	}
	for _, u := range unrun {
		p := of(u.Commit, u.Created)
		if !p.scoped {
			p.scoped, p.unrun, p.before, p.filesUnknown = true, u.ID, u.Before, u.FilesUnknown
		}
		p.passed = p.passed || u.Passed
	}
	slices.SortStableFunc(newest, func(a, b *push) int {
		// of one second, those that did not pass are not to be missed
		return cmp.Or(cmp.Compare(b.created, a.created), cmp.Compare(asInt(a.passed), asInt(b.passed)))
	})
	return byCommit, newest
}

func asInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// noCommit tells whether the commit before a push is told to be none: the zeros
// of a new branch.
func noCommit(commit string) bool {
	return commit != "" && strings.Trim(commit, "0") == ""
}

// ScopePaths completes the scope of a push, given with Before and FilesUnknown,
// of the pipelines of the pushes to its branch made before it, restarts among
// them, the newest first: all, or the MaxOpenPushes+1 newest; and of the pushes
// without one.
//
// It follows the pushes from commit to commit, each to the one the branch was at
// before, to the last that passed. A push not known shows so: its webhook was
// lost, its pipeline deleted, or the repo was not active.
func ScopePaths(own PathScope, before []*Pipeline, unrun []*UnrunPush) *PathScope {
	scope := &PathScope{Before: own.Before, FilesUnknown: own.FilesUnknown}
	everything := func(why PathsEverything) *PathScope {
		scope.Since, scope.Unrun, scope.Everything = nil, nil, why
		return scope
	}
	if noCommit(own.Before) {
		return everything(PathsNonePassed)
	}
	if own.FilesUnknown {
		return everything(PathsFilesUnknown)
	}
	missing := PathsFilesUnknown
	if len(before) > MaxOpenPushes {
		missing = PathsTooManyPipelines // it may be an older one
	}
	byCommit, newest := pushesOf(before, unrun)
	seen := make(map[*push]bool)
	at := own.Before
	for next := 0; ; {
		var p *push
		switch {
		case at != "":
			if p = byCommit[at]; p == nil {
				return everything(missing)
			}
			next = slices.Index(newest, p) + 1
		case next < len(newest):
			// of a forge that does not tell it
			p = newest[next]
			next++
			if !p.placed {
				return everything(missing) // there may be others between
			}
		case missing == PathsTooManyPipelines:
			return everything(missing)
		default:
			return everything(PathsNonePassed)
		}
		switch {
		case p.passed:
			slices.Sort(scope.Since)
			slices.Sort(scope.Unrun)
			return scope
		case seen[p]: // the branch went back and forth
			return everything(PathsFilesUnknown)
		case !p.scoped || noCommit(p.before):
			return everything(PathsNonePassed)
		case p.filesUnknown:
			return everything(PathsFilesUnknown)
		case len(seen) == MaxOpenPushes:
			return everything(PathsTooManyPipelines)
		}
		seen[p] = true
		if p.number != 0 {
			scope.Since = append(scope.Since, p.number)
		} else {
			scope.Unrun = append(scope.Unrun, p.unrun)
		}
		at = p.before
	}
}

// Open are the changes of the pushes the scope counts, given with their files.
// It sets why the filters match whatever changed, if that turns out now.
func (s *PathScope) Open(pushes []*Pipeline, unrun []*UnrunPush) *OpenPushes {
	everything := func(why PathsEverything) *OpenPushes {
		s.Since, s.Unrun, s.Everything = nil, nil, why
		return &OpenPushes{Everything: true}
	}
	if s.Everything != "" {
		return everything(s.Everything)
	}
	if len(pushes) < len(s.Since) || len(unrun) < len(s.Unrun) {
		return everything(PathsFilesUnknown) // one was deleted
	}
	open := &OpenPushes{}
	files := make(map[string]struct{})
	add := func(message string, changed []string) {
		open.NoFiles = open.NoFiles || len(changed) == 0
		open.Messages = append(open.Messages, message)
		for _, f := range changed {
			if _, ok := files[f]; !ok {
				files[f] = struct{}{}
				open.ChangedFiles = append(open.ChangedFiles, f)
			}
		}
	}
	for _, p := range pushes {
		add(p.Message, p.ChangedFiles)
	}
	for _, p := range unrun {
		add(p.Message, p.ChangedFiles)
	}
	if len(files) > MaxOpenFiles {
		return everything(PathsTooManyFiles)
	}
	return open
}

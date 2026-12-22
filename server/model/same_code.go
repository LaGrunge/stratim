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

package model

import (
	"regexp"
	"slices"
)

// SameCodeAnswer tells whether two runs built the same code.
type SameCodeAnswer string

const (
	SameCodeYes     SameCodeAnswer = "yes"
	SameCodeNo      SameCodeAnswer = "no"
	SameCodeUnknown SameCodeAnswer = "unknown"
)

var fullCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// IsFullCommit tells a full commit id, SHA-1 or SHA-256.
func IsFullCommit(commit string) bool {
	return fullCommit.MatchString(commit)
}

// SameCode tells whether two runs of one workflow of a repository, each with
// the pipeline it ran in, built the same code: the same commit, and the same
// revisions of the other repositories the pipelines check out.
//
// No is another commit, even if its files are the same, as those of a merge
// made anew are. Unknown is not yes: a run of a pull request whose built
// commit is not stored may have built a merge with any state of the target
// branch, so its head tells nothing.
func SameCode(a *Pipeline, aRun *Workflow, b *Pipeline, bRun *Workflow) SameCodeAnswer {
	aCommit, bCommit := builtCommit(a, aRun), builtCommit(b, bRun)
	switch {
	case aCommit == "" || bCommit == "":
		return SameCodeUnknown
	case aCommit != bCommit:
		return SameCodeNo
	case !sameCheckouts(a.Checkout, b.Checkout):
		// not told which of the pipeline's workflows use the one that differs
		return SameCodeUnknown
	}
	return SameCodeYes
}

// builtCommit is the commit a run built, "" if it is not known: without a
// stored one, the pipeline's, which a clone takes but for a pull request.
func builtCommit(p *Pipeline, run *Workflow) string {
	commit := run.BuiltCommit
	if commit == "" && !p.IsPullRequest() {
		commit = p.Commit
	}
	if !IsFullCommit(commit) {
		return ""
	}
	return commit
}

// sameCheckouts tells whether two pipelines asked for the same repositories
// and got the same revisions, in any order.
func sameCheckouts(a, b []*CheckoutRepo) bool {
	within := func(a, b []*CheckoutRepo) bool {
		for _, x := range a {
			if !slices.ContainsFunc(b, func(y *CheckoutRepo) bool {
				return x.SameAsk(y.Repo, y.Ref, y.Fallback) && x.SHA == y.SHA
			}) {
				return false
			}
		}
		return true
	}
	return within(a, b) && within(b, a)
}

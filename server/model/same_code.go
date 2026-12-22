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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
)

// BuiltCommitUnknown is the BuiltCommit of a workflow known not to be known:
// it could not be read, does not tell all the code, or changed as the
// workflow ran again. Nothing told later replaces it. An agent reports one it
// could not read with the same word.
const BuiltCommitUnknown = "unknown"

// SameCodeAnswer tells whether two runs built the same code.
type SameCodeAnswer string

const (
	SameCodeYes     SameCodeAnswer = "yes"
	SameCodeNo      SameCodeAnswer = "no"
	SameCodeUnknown SameCodeAnswer = "unknown"
)

// builtCodeVersion is of every BuiltCode key: raise it when what a key is made
// of changes, so that keys stored before are never the same as later ones.
const builtCodeVersion = 1

var fullCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// IsFullCommit tells a full commit id, SHA-1 or SHA-256.
func IsFullCommit(commit string) bool {
	return fullCommit.MatchString(commit)
}

// BuiltCode is the key of the code a run of a workflow built, 64 hex digits:
// the runs of one repository with the same key built the same code. It is of
// the commit its clone left and the revisions of the other repositories its
// pipeline checks out. It is not known, and "", without a commit told: the
// pipeline's Commit does not stand in for it, as a clone may take another.
//
// The checkouts are the pipeline's, as it is not stored which workflow asked
// for which: one that moved changes the key of the workflows without it too.
// Their runs are then not told the same, which misses a flake but makes none
// up. Telling them apart takes the names of its checkouts stored with each
// workflow, a column written as the workflow is.
func BuiltCode(p *Pipeline, run *Workflow) (key string, known bool) {
	if !IsFullCommit(run.BuiltCommit) {
		return "", false
	}
	// what was asked is of the key: two asks for one repository, their
	// revisions swapped, are other code
	checkouts := make([][]string, 0, len(p.Checkout))
	for _, c := range p.Checkout {
		if c == nil || !IsFullCommit(c.SHA) {
			return "", false
		}
		checkouts = append(checkouts, []string{c.Repo, c.Ref, c.Fallback, c.SHA})
	}
	slices.SortFunc(checkouts, slices.Compare)
	// JSON keeps the values apart, whatever they hold
	code, err := json.Marshal(struct {
		Version   int
		Commit    string
		Checkouts [][]string
	}{builtCodeVersion, run.BuiltCommit, checkouts})
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(code)
	return hex.EncodeToString(sum[:]), true
}

// SameCode compares the BuiltCode of two runs of one workflow of a
// repository, each with the pipeline it ran in. No is another commit or
// checkout, even if the files are the same, as those of a merge made anew
// are. Unknown is not yes.
func SameCode(a *Pipeline, aRun *Workflow, b *Pipeline, bRun *Workflow) SameCodeAnswer {
	aKey, aKnown := BuiltCode(a, aRun)
	bKey, bKnown := BuiltCode(b, bRun)
	switch {
	case !aKnown || !bKnown:
		return SameCodeUnknown
	case aKey != bKey:
		return SameCodeNo
	}
	return SameCodeYes
}

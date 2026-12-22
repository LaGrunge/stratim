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

package common

import (
	"path"
	"regexp"
	"strings"
)

// MaxGitFile is the most a backend needs to read of a file for HeadCommit.
const MaxGitFile = 4096

var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// HeadCommit is the commit a git repository has checked out, "" if it can not
// be told. Read gives the content of a file of the repository's .git, by its
// slash path below it, and false if there is none.
func HeadCommit(read func(name string) (string, bool)) string {
	head, ok := read("HEAD")
	if !ok {
		return ""
	}
	head = strings.TrimSpace(head)
	if ref, onBranch := strings.CutPrefix(head, "ref: "); onBranch {
		if !strings.HasPrefix(ref, "refs/") || path.Clean(ref) != ref {
			return ""
		}
		if head, ok = read(ref); !ok {
			return ""
		}
		head = strings.TrimSpace(head)
	}
	if !commitID.MatchString(head) {
		return ""
	}
	return head
}

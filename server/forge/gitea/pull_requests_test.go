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

package gitea

import (
	"testing"
	"time"

	"code.gitea.io/sdk/gitea"
	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestToPullRequest(t *testing.T) {
	created, updated := time.Unix(1000, 0), time.Unix(2000, 0)
	full := &gitea.PullRequest{
		Index: 12, Title: "Fix the join", HTMLURL: "https://forge.example.test/o/r/pulls/12",
		Poster:  &gitea.User{UserName: "anna", AvatarURL: "https://forge.example.test/avatars/anna"},
		Head:    &gitea.PRBranchInfo{Sha: "abc123", Ref: "feat/x", RepoID: 5},
		Base:    &gitea.PRBranchInfo{Ref: "main", RepoID: 4},
		Created: &created, Updated: &updated,
	}
	assert.Equal(t, &model.PullRequest{
		Index: "12", Title: "Fix the join", URL: "https://forge.example.test/o/r/pulls/12", Author: "anna",
		AuthorAvatar: "https://forge.example.test/avatars/anna",
		HeadSHA:      "abc123", SourceBranch: "feat/x", FromFork: true, TargetBranch: "main", CreatedAt: 1000, UpdatedAt: 2000,
	}, toPullRequest(full))

	assert.Equal(t, &model.PullRequest{Index: "3", Title: "Bare"},
		toPullRequest(&gitea.PullRequest{Index: 3, Title: "Bare"}), "what the forge leaves out is empty")
}

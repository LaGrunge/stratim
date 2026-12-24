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

package view

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestApprovalOf(t *testing.T) {
	repo := &model.Repo{Owner: "acme", FullName: "acme/r"}
	for mode, reason := range map[model.ApprovalMode]string{
		model.RequireApprovalForks:        "It comes from a fork, and pipelines from forks wait.",
		model.RequireApprovalPullRequests: "It is of a pull request, and those wait.",
		model.RequireApprovalAllEvents:    "All pipelines wait here but those of crons and those started by hand.",
	} {
		for level, by := range map[model.SettingsLevel]string{model.SettingsOrg: "acme", model.SettingsRepo: "acme/r", model.SettingsDefault: ""} {
			p := &model.Pipeline{Approval: &model.PipelineApproval{RequiredFor: mode, Level: level}}
			assert.Equal(t, &ApprovalView{RequiredFor: string(mode), Level: string(level), SetBy: by, Reason: reason}, approvalOf(repoLinks{}, repo, p))
		}
	}
	assert.Nil(t, approvalOf(repoLinks{}, repo, &model.Pipeline{}))
}

// What is approved may have more commits than its last: every link shows all of them, or
// says that it does not.
func TestApprovalChanges(t *testing.T) {
	repo := &model.Repo{}
	commit := func(_ *model.Repo, sha string) string { return "commit " + sha }
	compare := func(_ *model.Repo, from, to string) string { return from + "..." + to }
	page := func(_ *model.Repo, number int64) string { return fmt.Sprintf("pull %d", number) }
	all := repoLinks{commitURL: commit, compareURL: compare, pullURL: page}
	noCompare := repoLinks{commitURL: commit, pullURL: page}
	pull := func(event model.WebhookEvent) *model.Pipeline {
		return &model.Pipeline{Event: event, Commit: "b", Ref: "refs/pull/7/head", Refspec: "fix:main"}
	}
	merged := pull(model.EventPullClosed)
	merged.Ref, merged.PullRequest = "refs/heads/main", "7"
	noNumber := pull(model.EventPull)
	noNumber.Ref = ""
	for _, tt := range []struct {
		name  string
		links repoLinks
		of    *model.Pipeline
		url   string
		last  bool
	}{
		{"pull request", all, pull(model.EventPull), "main...b", false},
		{"its metadata", all, pull(model.EventPullMetadata), "main...b", false},
		{"closed: its branch may be merged", all, pull(model.EventPullClosed), "pull 7", false},
		{"merged, the ref of the base", all, merged, "pull 7", false},
		{"a deployment out of one", all, pull(model.EventDeploy), "main...b", false},
		{"no number, compared", all, noNumber, "main...b", false},
		{"no compare page", noCompare, pull(model.EventPull), "pull 7", false},
		{"no compare page, its metadata", noCompare, pull(model.EventPullMetadata), "pull 7", false},
		{"no compare page, closed", noCompare, merged, "pull 7", false},
		{"no compare page, a deployment", noCompare, pull(model.EventDeploy), "pull 7", false},
		{"no compare page, no number", noCompare, noNumber, "commit b", true},
		{"commits only", repoLinks{commitURL: commit}, pull(model.EventPull), "commit b", true},
		{"a push", all, &model.Pipeline{Event: model.EventPush, Commit: "b", Ref: "refs/heads/main"}, "commit b", true},
		{"a deployment of a branch", all, &model.Pipeline{Event: model.EventDeploy, Commit: "b", Ref: "refs/heads/main"}, "commit b", true},
		{"no commit", all, &model.Pipeline{Event: model.EventPull, Ref: "refs/pull/7/head", Refspec: "fix:main"}, "", false},
		{"no links", repoLinks{}, pull(model.EventPull), "", false},
	} {
		tt.of.Approval = &model.PipelineApproval{RequiredFor: model.RequireApprovalAllEvents, Level: model.SettingsRepo}
		v := approvalOf(tt.links, repo, tt.of)
		assert.Equal(t, tt.url, v.ChangesURL, tt.name)
		assert.Equal(t, tt.last, v.LastCommitOnly, tt.name)
	}
}

// A restart is of the commit of the first of its chain: a commit read after that one
// was made is newer, also when it was read before the restart.
func TestNewerCommitOfARestart(t *testing.T) {
	repo := &model.Repo{ID: 1}
	for _, tt := range []struct {
		read int64
		want string
	}{{150, "ffffffff"}, {100, ""}, {250, "ffffffff"}} {
		st := store_mocks.NewMockStore(t)
		st.EXPECT().PullFind(int64(1), int64(7)).Return(&model.Pull{HeadSHA: "ffffffff", ForgeUpdatedAt: tt.read}, nil)
		st.EXPECT().GetPipelineNumber(repo, int64(3)).Return(&model.Pipeline{Created: 100}, nil)
		p := &model.Pipeline{RepoID: 1, Number: 6, FirstNumber: 3, Created: 200, Event: model.EventPull, Ref: "refs/pull/7/head", Commit: "0a1b2c3d"}
		assert.Equal(t, tt.want, newerCommit(st, repo, p), tt.read)
	}
}

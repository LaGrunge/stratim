// Copyright 2026 Woodpecker Authors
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

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnviron(t *testing.T) {
	m := Metadata{
		Sys: System{Name: "wp"},
		Repo: Repo{
			ID: 42,
		},
		Curr: Pipeline{
			Event: EventRelease,
			Release: Release{
				Title:        "v1.2.3",
				IsPrerelease: true,
			},
			Commit: Commit{
				Ref:       "refs/tags/v1.2.3",
				Timestamp: 1722617519,
			},
		},
		Prev: Pipeline{
			Event: EventPullMetadata,
			Commit: Commit{
				Refspec:   "branch-a:branch-b",
				Timestamp: 1722610173,
			},
		},
	}

	envs := m.Environ()
	assert.Equal(t, "wp", envs["CI"])
	assert.Equal(t, "42", envs["CI_REPO_ID"])
	assert.Equal(t, "release", envs["CI_PIPELINE_EVENT"])
	assert.Equal(t, "pull_request_metadata", envs["CI_PREV_PIPELINE_EVENT"])
	assert.Equal(t, "v1.2.3", envs["CI_PIPELINE_RELEASE_TITLE"])
	assert.Equal(t, "true", envs["CI_PIPELINE_RELEASE_PRE"])
	assert.Equal(t, "true", envs["CI_COMMIT_PRERELEASE"]) // deprecated alias
	assert.Equal(t, "branch-a", envs["CI_PREV_COMMIT_SOURCE_BRANCH"])
	assert.Equal(t, "branch-b", envs["CI_PREV_COMMIT_TARGET_BRANCH"])
	assert.Equal(t, "[]", envs["CI_PIPELINE_FILES"])
	assert.Equal(t, "v1.2.3", envs["CI_COMMIT_TAG"])
	assert.Equal(t, "1722617519", envs["CI_COMMIT_TIMESTAMP"])
	assert.Equal(t, "1722610173", envs["CI_PREV_COMMIT_TIMESTAMP"])

	m = Metadata{
		Sys: System{Name: "wp"},
		Curr: Pipeline{
			Event: EventPull,
			Commit: Commit{
				ChangedFiles:     []string{"readme", "license"},
				Refspec:          "branch-a:branch-b",
				PullRequestDraft: true,
			},
		},
		Prev: Pipeline{
			Event: EventPull,
			Commit: Commit{
				Refspec: "branch-a:branch-b",
			},
		},
	}

	envs = m.Environ()

	_, ok := envs["CI_COMMIT_TAG"]
	assert.False(t, ok)

	assert.Equal(t, `["readme","license"]`, envs["CI_PIPELINE_FILES"])
	assert.Equal(t, "true", envs["CI_COMMIT_PULL_REQUEST_DRAFT"])

	m = Metadata{
		Sys: System{Name: "wp"},
		Curr: Pipeline{
			Event: EventPull,
			Commit: Commit{
				Refspec: "branch-a:branch-b",
			},
		},
	}

	envs = m.Environ()
	assert.Equal(t, "false", envs["CI_COMMIT_PULL_REQUEST_DRAFT"])
}

func TestEnvironPrevPipelineTimeout(t *testing.T) {
	m := Metadata{Prev: Pipeline{Status: "timeout"}}
	envs := m.Environ()
	assert.Equal(t, "failure", envs["CI_PREV_PIPELINE_STATUS"], "a timeout reads as failure")

	m = Metadata{Prev: Pipeline{Status: "killed"}}
	envs = m.Environ()
	assert.Equal(t, "killed", envs["CI_PREV_PIPELINE_STATUS"])
}

func TestEnvironReusedWorkflows(t *testing.T) {
	m := &Metadata{}
	_, ok := m.Environ()["CI_PIPELINE_REUSED_WORKFLOWS"]
	assert.False(t, ok, "only set for a partial restart")

	m = &Metadata{Curr: Pipeline{ReusedWorkflows: map[string]int64{"lint": 5, "build": 3}}}
	assert.Equal(t, "build=3,lint=5", m.Environ()["CI_PIPELINE_REUSED_WORKFLOWS"])

	m = &Metadata{Curr: Pipeline{ReusedWorkflows: map[string]int64{"a,b=c%d/1": 7, "x": 2}}}
	assert.Equal(t, "a%2Cb%3Dc%25d/1=7,x=2", m.Environ()["CI_PIPELINE_REUSED_WORKFLOWS"],
		"'%', ',' and '=' in a name are percent-encoded")
}

// All runs of a chain of restarts have the number of the first one in common.
func TestEnvironFirstNumber(t *testing.T) {
	m := &Metadata{Curr: Pipeline{Number: 12}}
	assert.Equal(t, "12", m.Environ()["CI_PIPELINE_FIRST_NUMBER"], "it is the first itself")

	m = &Metadata{Curr: Pipeline{Number: 14, Parent: 13, First: 12}}
	assert.Equal(t, "12", m.Environ()["CI_PIPELINE_FIRST_NUMBER"])
	assert.Equal(t, "14", m.Environ()["CI_PIPELINE_NUMBER"])
}

func TestEnvironLinks(t *testing.T) {
	m := Metadata{
		Sys: System{URL: "https://ci.example.com/ci"}, Repo: Repo{ID: 7, Owner: "group/sub", Name: "repo"},
		Curr: Pipeline{Number: 8}, Prev: Pipeline{Number: 7}, Workflow: Workflow{Number: 2}, Step: Step{Number: 5},
	}
	env := m.Environ()
	assert.Equal(t, "https://ci.example.com/ci/r/group%2Fsub/repo/p/8", env["CI_PIPELINE_URL"])
	assert.Equal(t, "https://ci.example.com/ci/r/group%2Fsub/repo/p/7", env["CI_PREV_PIPELINE_URL"])
	assert.Equal(t, "https://ci.example.com/ci/r/group%2Fsub/repo/p/8?workflow=2", env["CI_STEP_URL"], "on its workflow")
}

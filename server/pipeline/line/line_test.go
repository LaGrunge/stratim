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

package line

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Pull requests are told by their number: two forks may name their branches alike.
func TestSameOfPullRequests(t *testing.T) {
	pull := func(event model.WebhookEvent, ref, refspec string) *model.Pipeline {
		return &model.Pipeline{Event: event, Ref: ref, Refspec: refspec}
	}
	first := pull(model.EventPull, "refs/pull/7/head", "fix:main")
	assert.False(t, Same(first, pull(model.EventPull, "refs/pull/8/head", "fix:main")), "another fork, the same names")
	assert.True(t, Same(first, pull(model.EventPull, "refs/pull/7/merge", "fix:main")))
	assert.True(t, Same(first, pull(model.EventPull, "refs/pull/7/head", "fix:next")), "into another branch now")
	assert.False(t, Same(first, pull(model.EventPullMetadata, "refs/pull/7/head", "fix:main")), "another event")
	merged := pull(model.EventPullClosed, "refs/heads/release-10", "fix:main")
	merged.ForgeURL = "https://bitbucket.org/o/r/pull-requests/7"
	other := pull(model.EventPullClosed, "refs/heads/release-10", "fix:main")
	other.ForgeURL = "https://bitbucket.org/o/r/pull-requests/8"
	assert.False(t, Same(merged, other), "the number of a branch is none: told by their pages")
	assert.True(t, Same(merged, merged))
	assert.True(t, Same(pull(model.EventPull, "", "fix:main"), pull(model.EventPull, "", "fix:main")), "no numbers, no pages: by their branches")
	assert.False(t, Same(pull(model.EventPull, "", "fix:main"), pull(model.EventPull, "", "next:main")))
	mr := pull(model.EventPull, "refs/merge-requests/3/head", "a:main")
	assert.True(t, Same(mr, pull(model.EventPull, "refs/merge-requests/3/merge", "a:main")))
}

type active []*model.Pipeline

func (a active) GetActivePipelineList(*model.Repo) ([]*model.Pipeline, error) { return a, nil }

func TestNewer(t *testing.T) {
	repo := &model.Repo{Branch: "main", CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush}}
	push := func(number int64, branch string, canceled bool) *model.Pipeline {
		p := &model.Pipeline{Number: number, Event: model.EventPush, Branch: branch}
		if canceled {
			p.CancelInfo = &model.CancelInfo{}
		}
		return p
	}
	newer := func(blocked *model.Pipeline, all ...*model.Pipeline) int64 {
		p, err := Newer(active(all), repo, blocked)
		require.NoError(t, err)
		if p == nil {
			return 0
		}
		return p.Number
	}
	held := push(5, "fix", false)
	assert.EqualValues(t, 7, newer(held, push(7, "fix", false), push(6, "fix", false), held))
	assert.EqualValues(t, 6, newer(held, push(7, "fix", true), push(6, "fix", false), held), "one being canceled")
	assert.Zero(t, newer(held, push(7, "next", false), held, push(4, "fix", false)), "of another branch, or older")
	assert.Zero(t, newer(push(5, "main", false), push(6, "main", false)), "each push to the default branch is to end")
	held.Event = model.EventTag
	assert.Zero(t, newer(held, push(7, "fix", false)))
}

// Of a pull request the restart of an older pipeline is of an older commit.
func TestNewerOfPullRequests(t *testing.T) {
	repo := &model.Repo{CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPull}}
	pull := func(number, first int64) *model.Pipeline {
		return &model.Pipeline{Number: number, FirstNumber: first, Event: model.EventPull, Ref: "refs/pull/7/head", Refspec: "fix:main"}
	}
	for _, tt := range []struct {
		blocked, other *model.Pipeline
		takes          bool
		name           string
	}{
		{pull(5, 0), pull(6, 0), true, "a newer commit"},
		{pull(5, 0), pull(6, 3), false, "a restart of an older one"},
		{pull(5, 0), pull(6, 5), true, "its own restart"},
		{pull(6, 3), pull(7, 5), true, "a restart of a newer one"},
		{pull(6, 5), pull(7, 3), false, "both restarts, of an older one"},
		{pull(6, 3), pull(5, 0), false, "made before"},
	} {
		p, err := Newer(active{tt.other, tt.blocked}, repo, tt.blocked)
		require.NoError(t, err)
		assert.Equal(t, tt.takes, p != nil, tt.name)
	}
	// behind the restart of an older one there may be a newer
	p, err := Newer(active{pull(8, 3), pull(7, 0), pull(5, 0)}, repo, pull(5, 0))
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.EqualValues(t, 7, p.Number)
}

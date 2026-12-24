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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPullRequestOf(t *testing.T) {
	for ref, want := range map[string]string{
		"refs/pull/7/head": "7", "refs/pull/12/merge": "12", "refs/merge-requests/3/head": "3", "refs/pull-requests/4/from": "4",
		"refs/heads/release-10": "", "refs/heads/refs/pull/7/head": "", "refs/pull/x7/head": "", "": "",
	} {
		assert.Equal(t, want, PullRequestOf(EventPull, ref), ref)
	}
	assert.Empty(t, PullRequestOf(EventPush, "refs/pull/7/head"))
}

func TestAnyPullNumber(t *testing.T) {
	for _, event := range []WebhookEvent{EventPull, EventPullClosed, EventPullMetadata, EventDeploy} {
		assert.EqualValues(t, 7, (&Pipeline{Event: event, Ref: "refs/pull/7/head"}).AnyPullNumber(), event)
		assert.EqualValues(t, 7, (&Pipeline{Event: event, Ref: "refs/heads/main", PullRequest: "7"}).AnyPullNumber(), event)
		assert.Zero(t, (&Pipeline{Event: event, Ref: "refs/heads/main"}).AnyPullNumber(), event)
	}
	assert.False(t, (&Pipeline{Event: EventPush, Ref: "refs/heads/main"}).OfPull())
	assert.False(t, (&Pipeline{Event: EventDeploy, Ref: "refs/heads/main"}).OfPull())
	assert.True(t, (&Pipeline{Event: EventDeploy, Ref: "refs/heads/main", Refspec: "fix:main"}).OfPull(), "out of a pull request, its number not known")
	assert.True(t, (&Pipeline{Event: EventDeploy, Ref: "refs/pull/7/head"}).OfPull())
	assert.True(t, (&Pipeline{Event: EventPullMetadata}).OfPull())
}

func TestIsCommit(t *testing.T) {
	p := &Pipeline{Commit: "0a1b2c3d4e5f"}
	assert.True(t, p.IsCommit("0a1b2c3d4e5f"))
	assert.True(t, p.IsCommit("0A1B2C3D"), "a shorter one of the same")
	assert.False(t, p.IsCommit("0a1b2c3e"))
	assert.False(t, p.IsCommit("0a1b"), "too short to tell")
	assert.True(t, p.IsCommit(""), "not told")
}

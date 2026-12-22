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

//go:build test

package scenarios

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestPullsKept: the pull requests of the forge are kept in the store: told
// at once after a restart with no call of the forge, and one that ended
// keeps its page, told after its webhook how it did.
func TestPullsKept(t *testing.T) {
	env := setup.StartServer(t.Context(), t, nil)
	env.AllowOwner(t, true)
	repo := env.Fixtures.Repo
	env.OpenPulls.Set(repo.ID, []*model.PullRequest{
		{Index: "7", Title: "Fix the join", Author: "anna", HeadSHA: "a7", UpdatedAt: 100},
		{Index: "8", Title: "Bump a pin", Author: "anna", HeadSHA: "a8", UpdatedAt: 100},
	})
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID, Number: 0})
	get := func(path string, out any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.APIURL(t)+"/api/v2/pulls"+path, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
	}
	numbers := func() []int64 {
		var list view.PullList
		get("", &list)
		assert.Empty(t, list.Errors)
		found := []int64{}
		for _, p := range list.Items {
			found = append(found, p.Number)
		}
		return found
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var list view.PullList
		get("", &list)
		assert.Len(c, list.Items, 2)
	}, 10*time.Second, 50*time.Millisecond, "read from the forge")

	calls := env.OpenPulls.Calls()
	env.RestartServer(t)
	assert.ElementsMatch(t, []int64{7, 8}, numbers(), "told by the first request after the restart")
	assert.Equal(t, calls, env.OpenPulls.Calls(), "no forge asked")

	env.OpenPulls.End(repo.ID, 7, model.PullMerged)
	env.Pulls.Changed(model.PullAsk{RepoID: repo.ID, Number: 7})
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var d view.PullDetail
		get("/"+repo.FullName+"/7", &d)
		assert.Equal(c, "merged", d.Pull.State)
	}, 10*time.Second, 50*time.Millisecond, "its page tells how it ended")
	require.Eventually(t, func() bool { return len(numbers()) == 1 }, 10*time.Second, 50*time.Millisecond, "the list only those open")
}

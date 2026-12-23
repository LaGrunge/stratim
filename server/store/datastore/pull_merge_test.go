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

package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// mergeForge tells of pull request 1 as it was when it was asked, after meanwhile.
type mergeForge struct {
	forge.Forge
	snapshot, merge       forge_types.PullMerge
	inSnapshot, inMerging func()
	merges                int
}

func (f *mergeForge) PullSnapshots(context.Context, *model.User, *model.Repo, []int64) (*forge_types.PullSnapshots, forge_types.CallBudget, error) {
	f.inSnapshot()
	return &forge_types.PullSnapshots{Told: []*forge_types.PullSnapshot{{
		PullRequest: forge_types.PullRequest{
			PullRequest: model.PullRequest{Index: "1", Title: "one", HeadSHA: "h", TargetBranch: "main", UpdatedAt: 1000},
			State:       model.PullOpen, BaseRepoID: "a", Partial: true,
		},
		PullMerge: f.snapshot,
	}}}, forge_types.CallBudget{}, nil
}

func (f *mergeForge) PullMerges(context.Context, *model.User, *model.Repo) ([]forge_types.PullMergeOf, forge_types.CallBudget, error) {
	f.merges++
	f.inMerging()
	return []forge_types.PullMergeOf{{Number: 1, HeadSHA: "h", PullMerge: f.merge}}, forge_types.CallBudget{}, nil
}

// TestPullMergeOfBeforeBasePush: whether a pull request merges, asked before a
// push to its base and told after it, is not taken over what the push made
// unknown: neither of its snapshot nor of the read of all that merge.
func TestPullMergeOfBeforeBasePush(t *testing.T) {
	ready := forge_types.PullMerge{Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady}
	conflicts := forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}
	for _, during := range []string{"nothing", "the snapshot", "the read of what merges"} {
		t.Run(during, func(t *testing.T) {
			store, repo := newPullStore(t)
			require.NoError(t, store.engine.Sync(new(model.User)))
			_, err := store.engine.Where("1 = 1").Delete(new(model.User))
			require.NoError(t, err)
			user := &model.User{Login: "owner", ForgeRemoteID: "u1", Hash: "h1"}
			require.NoError(t, store.CreateUser(user))
			t.Cleanup(func() { _ = store.engine.DropTables(new(model.User)) })
			repo.UserID = user.ID
			require.NoError(t, store.UpdateRepo(repo))
			_, err = savePull(store, repo, &model.Pull{
				Number: 1, State: model.PullOpen, Title: "one", HeadSHA: "h", BaseRef: "main", ForgeUpdatedAt: 1000,
			}, 0)
			require.NoError(t, err)

			f := &mergeForge{snapshot: ready, merge: conflicts, inSnapshot: func() {}, inMerging: func() {}}
			forgeOf := func(*model.Repo) (forge.Forge, error) { return f, nil }
			reader := pulls.New(store, forgeOf, pulls.NewWriter(store, forgeOf, nil, func(int64) {}))
			push := func() { reader.BasePushed(repo, "main") }
			switch during {
			case "the snapshot":
				f.inSnapshot = push
			case "the read of what merges":
				f.inMerging = push
			}
			require.NoError(t, store.PullReviewAsk(repo.ID, 1))
			require.NoError(t, reader.SyncReviews(t.Context(), repo.ID))

			row, err := store.PullFind(repo.ID, 1)
			require.NoError(t, err)
			assert.NotZero(t, row.ReviewReadAt, "its review is read all the same")
			assert.Equal(t, 1, f.merges)
			if during == "nothing" {
				assert.Equal(t, conflicts, forge_types.PullMerge{Mergeable: row.Mergeable, MergeState: row.MergeState})
				return
			}
			assert.Equal(t, model.PullMergeableUnknown, row.Mergeable)
			assert.Equal(t, model.PullMergeStateUnknown, row.MergeState)
			assert.NotZero(t, row.MergeResetAt)
			assert.Zero(t, row.ConflictSince)
			sync, err := store.PullReviewSync(repo.ID)
			require.NoError(t, err)
			assert.LessOrEqual(t, sync.DueAt, row.MergeResetAt+60, "asked again soon")
		})
	}
}

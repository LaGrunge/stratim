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

package pulls

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// applyTries is how often a write that lost to another is made again on the
// row the other left.
const applyTries = 5

// errContended is a row written by others each time.
var errContended = errors.New("the pull request is written by others at once")

// Apply writes what a forge told of a pull request of the repo, at now, over
// row, as it was read, nil for one not known: read then. It is the one way
// the rows are written. What is older than the row, by the forge's clock, or
// tells nothing new writes nothing: false then, as for a repo that is gone.
func Apply(st store.PullStore, repoID int64, row *model.Pull, told *forge_types.PullRequest, now time.Time) (bool, error) {
	number, err := numberOf(&told.PullRequest)
	if err != nil {
		return false, err
	}
	switch told.State {
	case model.PullOpen, model.PullClosed, model.PullMerged:
	default:
		return false, fmt.Errorf("the forge tells no state of pull request %d: %q", number, told.State)
	}
	for range applyTries {
		if row == nil {
			row, err = st.PullFind(repoID, number)
			switch {
			case errors.Is(err, types.ErrRecordNotExist):
				row = &model.Pull{RepoID: repoID, Number: number}
			case err != nil:
				return false, err
			}
		}
		next, changed := merge(*row, told)
		if !changed {
			return false, nil
		}
		next.SyncedAt = now.Unix()
		saved, err := st.PullSave(&next)
		if err != nil || saved {
			return saved, err
		}
		if row.Rev == 0 {
			// stored by another meanwhile, or of a repo that is gone
			if _, err := st.PullFind(repoID, number); errors.Is(err, types.ErrRecordNotExist) {
				return false, nil
			}
		}
		row = nil
	}
	return false, fmt.Errorf("pull request %d of repo %d: %w", number, repoID, errContended)
}

// merge is row with what the forge told, and whether that changes it.
func merge(row model.Pull, told *forge_types.PullRequest) (model.Pull, bool) {
	if row.Rev != 0 && told.UpdatedAt != 0 && told.UpdatedAt < row.ForgeUpdatedAt {
		return row, false
	}
	next := row
	next.State = told.State
	next.Title, next.Author, next.AuthorAvatar, next.Draft, next.URL = told.Title, told.Author, told.AuthorAvatar, told.Draft, told.URL
	next.HeadSHA, next.HeadRef, next.BaseRef = told.HeadSHA, told.SourceBranch, told.TargetBranch
	next.CreatedAt, next.ForgeUpdatedAt = told.CreatedAt, told.UpdatedAt
	next.ClosedAt, next.MergedAt = told.ClosedAt, told.MergedAt
	return next, next != row
}

// numberOf is the number of a pull request the forge told of.
func numberOf(pr *model.PullRequest) (int64, error) {
	number, err := strconv.ParseInt(string(pr.Index), 10, 64)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("the forge tells a pull request of no number: %q", pr.Index)
	}
	return number, nil
}

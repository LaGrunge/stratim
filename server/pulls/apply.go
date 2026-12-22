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

// Writer writes the pull requests kept: the one way their rows are, so that
// every write is told.
type Writer struct {
	store store.PullStore
	// changed is told the repo of each row written
	changed func(repoID int64)
	// read is the read whose writes they are, as store.PullSyncBegin numbered
	// it, 0 for none
	read int64
}

// during is the Writer of a read: types.ErrPullReadOver once a later one of
// the repo began.
func (w *Writer) during(read int64) *Writer {
	of := *w
	of.read = read
	return &of
}

// NewWriter makes a Writer that tells changed the repo of each row written;
// nobody if nil.
func NewWriter(st store.PullStore, changed func(repoID int64)) *Writer {
	return &Writer{store: st, changed: changed}
}

// Apply has change change the pull request of the repo with the number and
// writes the row if change tells it did. The row is as it was read, nil for one
// not read: change is given a new one (Rev 0) if none is stored. It is called
// again, on the row as it is then, when another wrote it meanwhile. False
// when nothing was written, as for a repo that is gone.
func (w *Writer) Apply(repo *model.Repo, number int64, row *model.Pull, change func(*model.Pull) bool) (bool, error) {
	for range applyTries {
		if row == nil {
			var err error
			if row, err = w.find(repo.ID, number); err != nil {
				return false, err
			}
			if row == nil {
				row = &model.Pull{RepoID: repo.ID, Number: number}
			}
		}
		next := *row
		if !change(&next) {
			return false, nil
		}
		saved, err := w.store.PullSave(repo, &next, w.read)
		if err != nil {
			return false, err
		}
		if saved {
			w.tell(repo.ID)
			return true, nil
		}
		if row.Rev == 0 {
			// stored by another meanwhile, or of a repo that is gone
			if found, err := w.find(repo.ID, number); err != nil || found == nil {
				return false, err
			}
		}
		row = nil
	}
	return false, fmt.Errorf("pull request %d of repo %d: %w", number, repo.ID, errContended)
}

// Delete forgets the row of the repo as it was read, unless it was written meanwhile.
func (w *Writer) Delete(repo *model.Repo, row *model.Pull) error {
	deleted, err := w.store.PullDelete(repo, row, w.read)
	if deleted {
		w.tell(row.RepoID)
	}
	return err
}

// find is the pull request of the repo with the number, nil if none is kept.
func (w *Writer) find(repoID, number int64) (*model.Pull, error) {
	row, err := w.store.PullFind(repoID, number)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil
	}
	return row, err
}

func (w *Writer) tell(repoID int64) {
	if w.changed != nil {
		w.changed(repoID)
	}
}

// unproven tells whether what a list of the open ones told is no proof that a
// row that ended is open again: not newer than how it ended.
func unproven(row *model.Pull, told *forge_types.PullRequest) bool {
	return row.Rev != 0 && row.State != model.PullOpen && told.State == model.PullOpen && told.UpdatedAt <= row.ForgeUpdatedAt
}

// proves tells whether what the forge told is of after the webhook that asked
// for it. An open one after one that closed it is, only if updated since: the
// forge may tell of it as it was.
func proves(ask *model.PullAsk, told *forge_types.PullRequest) bool {
	switch {
	case told.State != model.PullOpen:
		return true
	case ask.UpdatedAt == 0 || told.UpdatedAt == 0:
		return !ask.Closed
	case ask.Closed:
		return told.UpdatedAt > ask.UpdatedAt
	}
	return told.UpdatedAt >= ask.UpdatedAt
}

// merge is the change of a row to what a forge told of it at now. What is
// older than the row, by the forge's clock, changes nothing.
func merge(told *forge_types.PullRequest, now time.Time) func(*model.Pull) bool {
	return func(row *model.Pull) bool {
		if row.Rev != 0 && told.UpdatedAt != 0 && told.UpdatedAt < row.ForgeUpdatedAt {
			return false
		}
		changed := row.Rev == 0
		text := func(at *string, told string, partial bool) {
			if partial && told == "" || *at == told {
				return
			}
			*at, changed = told, true
		}
		number := func(at *int64, told int64, partial bool) {
			if partial && told == 0 || *at == told {
				return
			}
			*at, changed = told, true
		}
		if row.State != told.State {
			row.State, changed = told.State, true
		}
		text(&row.Title, told.Title, told.Partial)
		text(&row.Author, told.Author, told.Partial)
		text(&row.AuthorAvatar, told.AuthorAvatar, told.Partial)
		text(&row.URL, told.URL, told.Partial)
		text(&row.HeadSHA, told.HeadSHA, told.Partial)
		text(&row.HeadRef, told.SourceBranch, told.Partial)
		text(&row.BaseRef, told.TargetBranch, told.Partial)
		number(&row.CreatedAt, told.CreatedAt, told.Partial)
		number(&row.ForgeUpdatedAt, told.UpdatedAt, told.Partial)
		number(&row.ClosedAt, told.ClosedAt, false)
		number(&row.MergedAt, told.MergedAt, false)
		number(&row.UnlistedAt, 0, false)
		// a list with neither head nor author tells no draft either
		if row.Draft != told.Draft && (!told.Partial || told.HeadSHA != "" || told.Author != "") {
			row.Draft, changed = told.Draft, true
		}
		if changed {
			row.SyncedAt = now.Unix()
		}
		return changed
	}
}

// unlisted is the change of an open row the last list left out: listed or
// told of at then at last, by itself just now if told.
func unlisted(then int64, told bool) func(*model.Pull) bool {
	return func(row *model.Pull) bool {
		if row.State != model.PullOpen || row.UnlistedAt == then || row.UnlistedAt != 0 && !told {
			return false
		}
		row.UnlistedAt = then
		return true
	}
}

// SyncedOf is when the forge last told of a pull request as it is kept, those
// of its repo read as sync tells: nil when they were not.
func SyncedOf(row *model.Pull, sync *model.PullSync) int64 {
	switch {
	case row.UnlistedAt != 0:
		return max(row.SyncedAt, row.UnlistedAt)
	case row.State == model.PullOpen && sync != nil:
		// each list of the open ones tells of it
		return max(row.SyncedAt, sync.ListSyncedAt)
	}
	return row.SyncedAt
}

// numberOf is the number of a pull request the forge told of.
func numberOf(pr *model.PullRequest) (int64, error) {
	number, err := strconv.ParseInt(string(pr.Index), 10, 64)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("the forge tells a pull request of no number: %q", pr.Index)
	}
	return number, nil
}

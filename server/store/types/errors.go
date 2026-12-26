// Copyright 2022 Woodpecker Authors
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

package types

import (
	"database/sql"
	"errors"
)

var (
	// RecordNotExist a Get or Update could not find the requested record.
	ErrRecordNotExist = sql.ErrNoRows

	// ErrPullReadOver is returned to a read of the pull requests of a repo that
	// writes once a later one began.
	ErrPullReadOver = errors.New("a later read of the pull requests of the repo began")

	// ErrInsertDuplicateDetected is returned when an insert fails because of unique constrains.
	ErrInsertDuplicateDetected = errors.New("on insert duplicate based on constraints was detected")

	// ErrLastAdmin is a change that would leave the server without an admin who
	// has signed in.
	ErrLastAdmin = errors.New("no other admin of the server has signed in")

	// ErrOrgReposChanged is a deletion of an organization that has a repo the caller
	// does not hold.
	ErrOrgReposChanged = errors.New("the organization has other repos than are held")

	// ErrOrgNameTaken is an organization that would have the name of another one, or a
	// user whose name an organization has that is not told to be theirs.
	ErrOrgNameTaken = errors.New("another organization has the name")

	// ErrRequestMade is a pipeline of a request that made one already.
	ErrRequestMade = errors.New("the request made a pipeline already")

	// ErrDatabaseLocked is returned when an operation failed because the database is locked (usually a transitory state).
	ErrDatabaseLocked = errors.New("database is locked")

	// ErrBotTokenLimit is a user with as many active bot tokens as they may
	// have.
	ErrBotTokenLimit = errors.New("too many active bot tokens")

	// ErrBotTokenRenewed is a bot token to renew that was renewed or revoked
	// already.
	ErrBotTokenRenewed = errors.New("the bot token was renewed or revoked already")

	// ErrUserSecretChanged is a write made for a secret of a user that is
	// not theirs anymore.
	ErrUserSecretChanged = errors.New("the secret of the user changed")

	// ErrForgeTokensOver is a write of tokens of a forge that are not of it, or not of
	// the user, any more: the forge has moved or the user has signed in again meanwhile.
	ErrForgeTokensOver = errors.New("the tokens of the forge were cleared or replaced meanwhile")

	// ErrStepAttemptOver is a write about a run of a step that is not the
	// current one any more.
	ErrStepAttemptOver = errors.New("the step runs again, this attempt of it is over")

	// ErrLogDeleted is a step whose log was deleted: nothing of it is kept.
	ErrLogDeleted = errors.New("the log of the step was deleted")

	// ErrStepRuns is a step that did not end yet, or runs again: its log is not deleted.
	ErrStepRuns = errors.New("the step has not ended: its log can be deleted once it has")

	// ErrBlobLimit is a step that wants to write more than it may.
	ErrBlobLimit = errors.New("the step has more to write than it may")

	// ErrRestarted is a workflow another pipeline restarted meanwhile.
	ErrRestarted = errors.New("another pipeline restarted the workflow")

	// ErrOutputGone is an output whose files are not kept any more.
	ErrOutputGone = errors.New("the files of the output are not kept any more")

	// ErrOutputSettled is an output of a step told of again, and otherwise.
	ErrOutputSettled = errors.New("the output of the step is told of already")
)

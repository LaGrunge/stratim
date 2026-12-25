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

package pipeline

import (
	"errors"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type ErrNotFound struct {
	Msg string
	// Err is what was not read, if that is why: the store away for a while is
	// told from what is not there.
	Err error
}

func (e ErrNotFound) Error() string {
	return e.Msg
}

func (e ErrNotFound) Unwrap() error {
	return e.Err
}

func (e ErrNotFound) Is(target error) bool {
	_, ok := target.(ErrNotFound)
	if !ok {
		_, ok = target.(*ErrNotFound)
	}
	return ok
}

type ErrBadRequest struct {
	Msg string
}

func (e ErrBadRequest) Error() string {
	return e.Msg
}

func (e ErrBadRequest) Is(target error) bool {
	_, ok := target.(ErrBadRequest)
	if !ok {
		_, ok = target.(*ErrBadRequest)
	}
	return ok
}

// ErrConflict is a request the state of the pipeline does not allow now.
type ErrConflict struct {
	Msg string
	// RetryAfter is set when it may allow it that much later.
	RetryAfter time.Duration
	// PipelineID is the pipeline to wait for instead, if there is one.
	PipelineID int64
}

func (e ErrConflict) Error() string {
	return e.Msg
}

func (e ErrConflict) Is(target error) bool {
	_, ok := target.(ErrConflict)
	if !ok {
		_, ok = target.(*ErrConflict)
	}
	return ok
}

// Unsettled refuses to make or approve a pipeline of a repo that has a name or an owner on its forge
// that could not be taken over: a person is to settle it first. The forge is not asked.
func Unsettled(repo *model.Repo) error {
	if repo.ForgeCheck.State != model.ForgeUnsettled {
		return nil
	}
	return &ErrConflict{Msg: repo.ForgeCheck.Reason}
}

// ErrPlanChanged is a restart by a plan that is not what a restart does any more:
// nothing was made.
type ErrPlanChanged struct {
	// Plan is what it does now.
	Plan *RestartPlan
}

func (e *ErrPlanChanged) Error() string {
	return "a restart does not do any more what the plan with this key tells, or was asked for with another `run` or `from_start`: nothing was restarted"
}

// ErrUnavailable is what a request needs and did not get, as the forge or a service
// did not answer: nothing was made, and the same may succeed another time.
type ErrUnavailable struct {
	Msg string
	// RetryAfter is when to ask again.
	RetryAfter time.Duration
	Err        error
}

func (e *ErrUnavailable) Error() string { return e.Msg }

func (e *ErrUnavailable) Unwrap() error { return e.Err }

var ErrFiltered = errors.New("ignoring hook: 'when' filters filtered out all steps")

// These two are ErrFiltered, by errors.Is, and tell more: there is no config, or
// nothing in it can run on the cron, whatever its evaluate say another time.
var (
	ErrNoConfig  error = &filteredError{"there is no config"}
	ErrNeverRuns error = &filteredError{"no workflow can run on the cron"}
)

type filteredError struct{ why string }

func (e *filteredError) Error() string { return ErrFiltered.Error() + ": " + e.why }

func (*filteredError) Unwrap() error { return ErrFiltered }

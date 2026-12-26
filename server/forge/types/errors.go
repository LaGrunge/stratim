// Copyright 2022 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrNotImplemented = errors.New("not implemented")
	ErrRepoNotFound   = errors.New("repo not found")
	// ErrRepoDenied is a repository the user has no access to.
	ErrRepoDenied = errors.New("no access to the repo")
	// ErrBranchNotFound is a repository without the branch asked for.
	ErrBranchNotFound = errors.New("branch not found")
	// ErrPullRequestNotFound is a repository without the pull request asked
	// for, or one that does not tell of it.
	ErrPullRequestNotFound = errors.New("pull request not found")

	// ErrPullHeadUntold is a forge that cannot be asked for the newest commit of a
	// pull request, now or later.
	ErrPullHeadUntold = errors.New("the forge does not tell the newest commit of a pull request")
	// ErrHookNotFound is a repository without a webhook to the server.
	ErrHookNotFound = errors.New("webhook not found")
	// ErrHookForbidden: the user may not change the webhooks of the repo.
	ErrHookForbidden = errors.New("no right to change the webhook")
	// ErrRateLimited is a forge refusing calls for a while: the ones made
	// with the same token wait.
	ErrRateLimited = errors.New("rate limited by the forge")
	// ErrTokenRefused is a forge that does not take the token of the user, or
	// for that call.
	ErrTokenRefused = errors.New("the forge refused the access token")
)

// RateLimitError is ErrRateLimited (errors.Is tells it) of a forge that
// said when it takes the calls again.
type RateLimitError struct {
	// Reset is when the forge takes the calls again; zero if it did not say.
	Reset time.Time
	Err   error
}

func (e *RateLimitError) Error() string {
	if e.Err == nil {
		return ErrRateLimited.Error()
	}
	return fmt.Sprintf("%s: %s", ErrRateLimited, e.Err)
}

func (e *RateLimitError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrRateLimited}
	}
	return []error{ErrRateLimited, e.Err}
}

type ErrIgnoreEvent struct {
	Event  string
	Reason string
}

func (err *ErrIgnoreEvent) Error() string {
	if err.Reason != "" {
		return fmt.Sprintf("explicit ignored event '%s', reason: %s", err.Event, err.Reason)
	}
	return fmt.Sprintf("explicit ignored event '%s'", err.Event)
}

func (*ErrIgnoreEvent) Is(target error) bool {
	_, ok := target.(*ErrIgnoreEvent)
	return ok
}

// ErrConfigTimeout is a forge that did not give the config in the time it has for it.
type ErrConfigTimeout struct {
	Timeout  time.Duration
	Attempts int
	Configs  []string
}

func (e *ErrConfigTimeout) Error() string {
	times := "once"
	if e.Attempts > 1 {
		times = fmt.Sprintf("%d times", e.Attempts)
	}
	return fmt.Sprintf("the forge did not answer within %s, tried %s, when asked for '%s'; "+
		"it may be overloaded: try again later. An admin can give it more time with WOODPECKER_FORGE_TIMEOUT",
		e.Timeout, times, strings.Join(e.Configs, "', '"))
}

func (*ErrConfigTimeout) Is(target error) bool {
	_, ok := target.(*ErrConfigTimeout)
	return ok
}

func (*ErrConfigTimeout) Unwrap() error { return context.DeadlineExceeded }

type ErrConfigNotFound struct {
	Configs []string
}

func (m *ErrConfigNotFound) Error() string {
	return fmt.Sprintf("configs not found: %s", strings.Join(m.Configs, ", "))
}

func (*ErrConfigNotFound) Is(target error) bool {
	_, ok := target.(*ErrConfigNotFound)
	return ok
}

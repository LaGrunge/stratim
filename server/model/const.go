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

package model

import (
	"errors"
	"fmt"
)

type WebhookEvent string //	@name	WebhookEvent

const (
	EventPush         WebhookEvent = "push"
	EventPull         WebhookEvent = "pull_request"
	EventPullClosed   WebhookEvent = "pull_request_closed"
	EventPullMetadata WebhookEvent = "pull_request_metadata"
	EventTag          WebhookEvent = "tag"
	EventRelease      WebhookEvent = "release"
	EventDeploy       WebhookEvent = "deployment"
	EventCron         WebhookEvent = "cron"
	EventManual       WebhookEvent = "manual"
)

// WebhookEvents are the events of pipelines, in the order they are
// documented.
var WebhookEvents = []WebhookEvent{
	EventPush, EventPull, EventPullClosed, EventPullMetadata, EventTag, EventRelease, EventDeploy, EventCron, EventManual,
}

type WebhookEventList []WebhookEvent

func (wel WebhookEventList) Len() int           { return len(wel) }
func (wel WebhookEventList) Swap(i, j int)      { wel[i], wel[j] = wel[j], wel[i] }
func (wel WebhookEventList) Less(i, j int) bool { return wel[i] < wel[j] }

var ErrInvalidWebhookEvent = errors.New("invalid webhook event")

func (s WebhookEvent) Validate() error {
	switch s {
	case EventPush, EventPull, EventPullClosed, EventPullMetadata, EventTag, EventRelease, EventDeploy, EventCron, EventManual:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrInvalidWebhookEvent, s)
	}
}

// StatusValue represent pipeline states woodpecker know.
type StatusValue string //	@name	StatusValue

const (
	StatusSkipped  StatusValue = "skipped"  // skipped as per condition of current workflow failed/success state
	StatusPending  StatusValue = "pending"  // pending to be executed
	StatusRunning  StatusValue = "running"  // currently running
	StatusSuccess  StatusValue = "success"  // successfully finished
	StatusFailure  StatusValue = "failure"  // failed to finish (exit code != 0)
	StatusTimeout  StatusValue = "timeout"  // ended by its own or its workflow's timeout
	StatusKilled   StatusValue = "killed"   // killed by user
	StatusCanceled StatusValue = "canceled" // canceled but hasn't been started
	StatusError    StatusValue = "error"    // error with the config / while parsing / some other system problem
	StatusBlocked  StatusValue = "blocked"  // waiting for approval
	StatusDeclined StatusValue = "declined" // blocked and declined
	StatusCreated  StatusValue = "created"  // created / internal use only
)

var ErrInvalidStatusValue = errors.New("invalid status value")

func (s StatusValue) Validate() error {
	switch s {
	case StatusSkipped, StatusPending, StatusRunning, StatusSuccess, StatusFailure, StatusTimeout, StatusKilled, StatusCanceled, StatusError, StatusBlocked, StatusDeclined, StatusCreated:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrInvalidStatusValue, s)
	}
}

// IsDone reports whether s is a final state: no further work will happen.
// Statuses are all statuses, in the order a pipeline goes through them.
var Statuses = []StatusValue{
	StatusCreated, StatusBlocked, StatusPending, StatusRunning,
	StatusSuccess, StatusFailure, StatusTimeout, StatusError,
	StatusKilled, StatusCanceled, StatusDeclined, StatusSkipped,
}

func (s StatusValue) IsDone() bool {
	switch s {
	case StatusSuccess, StatusFailure, StatusTimeout, StatusKilled, StatusCanceled, StatusSkipped, StatusError, StatusDeclined:
		return true
	default:
		return false
	}
}

// Failed reports whether s is the failure of what ran: a failure, a timeout
// or an error. Killed, canceled and declined are stopped by a human, not
// failed.
func (s StatusValue) Failed() bool {
	return s == StatusFailure || s == StatusTimeout || s == StatusError
}

// IsFailure reports whether s is a final state that did not succeed: a
// failure, a timeout, a kill or an error. Skipped, canceled (never started)
// and declined are not failures.
func (s StatusValue) IsFailure() bool {
	switch s {
	case StatusFailure, StatusTimeout, StatusKilled, StatusError:
		return true
	default:
		return false
	}
}

// RepoVisibility represent to what state a repo in woodpecker is visible to others.
type RepoVisibility string //	@name	RepoVisibility

const (
	VisibilityPublic   RepoVisibility = "public"
	VisibilityPrivate  RepoVisibility = "private"
	VisibilityInternal RepoVisibility = "internal"
)

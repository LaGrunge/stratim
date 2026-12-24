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

// Package view is what the server tells of its pipelines, one way for every
// client: the operations of API v2 and the model they answer with,
// PipelineView and StepView, whose field names the events share. The
// handlers of API v2, the CLI and the MCP tools are adapters over it; it
// knows nothing of HTTP.
package view

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ErrorKind is what went wrong with a request, as a client is told: the
// code of the error. The kinds are open: a client takes one it does not know
// as the class of its HTTP status.
type ErrorKind string

const (
	// Invalid is a request that cannot be answered as it is.
	Invalid ErrorKind = "invalid_request"
	// Unauthorized is a user that is gone, whose tokens were reset, or
	// whose bot token is not active any more.
	Unauthorized ErrorKind = "unauthorized"
	// Forbidden is what the user may not do.
	Forbidden ErrorKind = "forbidden"
	// MissingScope is what a bot token may not do: it lacks the scope.
	MissingScope ErrorKind = "missing_scope"
	// NotFound is what is not there, or what the user may not read.
	NotFound ErrorKind = "not_found"
	// Conflict is a request that the state of what it is about refuses.
	Conflict ErrorKind = "conflict"
	// Overloaded is a server too busy for the request now.
	Overloaded ErrorKind = "overloaded"
	// Timeout is a request that could not be answered in time.
	Timeout ErrorKind = "timeout"
	// Unavailable is what the server does not offer, as it is configured.
	Unavailable ErrorKind = "unavailable"
	// Stopping is a server that stops: another one, or this one once it is
	// back, answers.
	Stopping ErrorKind = "server_stopping"
	// Internal is a failure of the server.
	Internal ErrorKind = "internal"
)

// ErrorKinds are all kinds, in the order they are documented.
var ErrorKinds = []ErrorKind{
	Invalid, Unauthorized, Forbidden, MissingScope, NotFound, Conflict,
	Overloaded, Timeout, Unavailable, Stopping, Internal,
}

// Retryable tells whether the same request may succeed when it is sent
// again, later.
func (k ErrorKind) Retryable() bool {
	switch k {
	case Overloaded, Timeout, Stopping, Internal:
		return true
	default:
		return false
	}
}

// Error is an error a client is told of.
type Error struct {
	Kind ErrorKind
	Msg  string
	// Param is the parameter of the request that is wrong, if one is.
	Param string
	// Scope is the scope a bot token lacks, of MissingScope.
	Scope string
	// RetryAfter is how long to wait before asking again, if known: the same
	// request may succeed then, whatever the kind.
	RetryAfter time.Duration
	// PipelineID is the pipeline to wait for instead, whose number the message names.
	PipelineID int64
	// Settings are those there are now, of a change made for others.
	Settings *SettingsView
	// Plan is what a restart does now, of a Conflict with the plan it was given.
	Plan *RestartPlan
}

func (e *Error) Error() string { return e.Msg }

// InvalidError is an Invalid error with the message. A message that starts
// with the name of a parameter and a colon is about that parameter.
func InvalidError(format string, args ...any) error {
	return Invalidf(format, args...)
}

// Invalidf is InvalidError as an *Error.
func Invalidf(format string, args ...any) *Error {
	msg := fmt.Sprintf(format, args...)
	return &Error{Kind: Invalid, Msg: msg, Param: paramOf(msg)}
}

// Errorf is an error of the kind with the message.
func Errorf(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// paramOf is the parameter a message starts with, as in "limit: want 1 to
// 100", or "".
func paramOf(msg string) string {
	name, _, ok := strings.Cut(msg, ": ")
	if !ok || name == "" {
		return ""
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return ""
		}
	}
	return name
}

var (
	// ErrNotFound is what is not there, or what the user may not read.
	ErrNotFound = &Error{Kind: NotFound, Msg: "not found"}
	// ErrUserGone ends a request or stream whose user does not exist any
	// more, or whose tokens were reset, or whose bot token was revoked or
	// expired.
	ErrUserGone = &Error{Kind: Unauthorized, Msg: "user not authorized"}
)

// notFoundOr is ErrNotFound for a record that is not there, else err.
func notFoundOr(err error) error {
	if errors.Is(err, types.ErrRecordNotExist) {
		return ErrNotFound
	}
	return err
}

// IsNotFound tells whether the error is of something there is not, or that the
// user may not see.
func IsNotFound(err error) bool {
	of, ok := errors.AsType[*Error](err)
	return ok && of.Kind == NotFound
}

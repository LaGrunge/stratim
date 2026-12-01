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

	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ErrorKind is what went wrong with a request, as a client is told.
type ErrorKind int

const (
	// Invalid is a request that cannot be answered as it is.
	Invalid ErrorKind = iota + 1
	// NotFound is what is not there, or what the user may not read.
	NotFound
	// Unauthorized is a user that is gone, whose tokens were reset, or
	// whose bot token is not active any more.
	Unauthorized
)

// Error is an error a client is told of.
type Error struct {
	Kind ErrorKind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// InvalidError is an Invalid error with the message.
func InvalidError(format string, args ...any) error {
	return &Error{Kind: Invalid, Msg: fmt.Sprintf(format, args...)}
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

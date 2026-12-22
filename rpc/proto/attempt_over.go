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

package proto

// cspell:words errdetails

import (
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// attemptOver is the reason of the detail that tells an agent the attempt of
// the workflow it reports of is over. The code alone does not: a call may
// answer it for something else that is not there.
const (
	attemptOverReason = "ATTEMPT_OVER"
	attemptOverDomain = "woodpecker"
)

// AttemptOverStatus is the answer to a call about an attempt of a workflow
// that is over, with the message. An agent does not try such a call again.
func AttemptOverStatus(msg string) error {
	st := status.New(codes.NotFound, msg)
	if detailed, err := st.WithDetails(&errdetails.ErrorInfo{Reason: attemptOverReason, Domain: attemptOverDomain}); err == nil {
		st = detailed
	}
	return st.Err()
}

// IsAttemptOver tells an AttemptOverStatus.
func IsAttemptOver(err error) bool {
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.NotFound {
		return false
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetReason() == attemptOverReason {
			return true
		}
	}
	return false
}

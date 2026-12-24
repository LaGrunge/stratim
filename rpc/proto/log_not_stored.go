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

const (
	logNotStoredReason = "LOG_NOT_STORED"
	logNotStoredFull   = "full"
)

// LogNotStoredStatus is what an agent is told whose lines the server could not
// store, though it answers: code is codes.Unavailable if it may later, and full
// tells that it is because there is no room for them.
func LogNotStoredStatus(code codes.Code, msg string, full bool) error {
	st := status.New(code, msg)
	info := &errdetails.ErrorInfo{Reason: logNotStoredReason, Domain: attemptOverDomain}
	if full {
		info.Metadata = map[string]string{logNotStoredFull: "true"}
	}
	if detailed, err := st.WithDetails(info); err == nil {
		st = detailed
	}
	return st.Err()
}

// IsLogNotStored tells a LogNotStoredStatus, and whether it was for no room.
func IsLogNotStored(err error) (is, full bool) {
	st, ok := status.FromError(err)
	if !ok {
		return false, false
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetReason() == logNotStoredReason {
			return true, info.GetMetadata()[logNotStoredFull] != ""
		}
	}
	return false, false
}

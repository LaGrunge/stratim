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
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The states of an output an agent tells of in a Publish.
const (
	// OutputKept has files.
	OutputKept = "kept"
	// OutputEmpty had none.
	OutputEmpty = "empty"
	// OutputSkipped is of a step that ended so that it is not kept, or did not
	// run.
	OutputSkipped = "skipped"
	// OutputFailed could not be kept.
	OutputFailed = "failed"
)

// InputWait is how long after the end of a step its files are waited for by one that
// has them as input.
const InputWait = 10 * time.Minute

// The states of an input of a step.
const (
	// InputPending is to be delivered.
	InputPending = "pending"
	// InputLocal is in the workspace already: nothing is to be done.
	InputLocal = "local"
	// InputDelivered is there: an agent tells so in an InputsDone.
	InputDelivered = "delivered"
	// InputFailed cannot be had: the step is not to start.
	InputFailed = "failed"
	// InputAbsent has no files, and the step is to start without.
	InputAbsent = "absent"
)

// OutputsReason tells an agent what to do after a call of StratimOutputs that
// failed; the message is for people. It is the reason of the ErrorInfo in the
// details of the status.
type OutputsReason string

const (
	// OutputsBlobGone, NOT_FOUND: the blob is not to be written any more,
	// Upload is to be asked for another.
	OutputsBlobGone OutputsReason = "OUTPUTS_BLOB_GONE"
	// OutputsOver, FAILED_PRECONDITION: nothing more is taken of the step, as it
	// is too late, it was deleted or has no output left to tell of.
	OutputsOver OutputsReason = "OUTPUTS_OVER"
	// OutputsSettled, ALREADY_EXISTS: another thing was told of an output, which
	// stays.
	OutputsSettled OutputsReason = "OUTPUTS_SETTLED"

	outputsDomain = "stratim"
)

var outputsCodes = map[OutputsReason]codes.Code{
	OutputsBlobGone: codes.NotFound,
	OutputsOver:     codes.FailedPrecondition,
	OutputsSettled:  codes.AlreadyExists,
}

// OutputsStatus is the answer to a call that failed for the reason.
func OutputsStatus(reason OutputsReason, msg string) error {
	st := status.New(outputsCodes[reason], msg)
	if detailed, err := st.WithDetails(&errdetails.ErrorInfo{Reason: string(reason), Domain: outputsDomain}); err == nil {
		st = detailed
	}
	return st.Err()
}

// OutputsReasonOf is the reason a call failed for, "" if it tells none.
func OutputsReasonOf(err error) OutputsReason {
	st, ok := status.FromError(err)
	if !ok {
		return ""
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetDomain() == outputsDomain {
			return OutputsReason(info.GetReason())
		}
	}
	return ""
}

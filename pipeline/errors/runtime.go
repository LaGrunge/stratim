// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package errors

import (
	"cmp"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrSkip is used as a return value when container execution should be
	// skipped at runtime. It is not returned as an error by any function.
	ErrSkip = errors.New("Skipped")

	// ErrCancel is used as a return value when the container execution receives
	// a cancellation signal from the context.
	ErrCancel = errors.New("Canceled")
)

// An ExitError reports an unsuccessful exit.
type ExitError struct {
	UUID string
	Code int
}

// Error returns the error message in string format.
func (e *ExitError) Error() string {
	return fmt.Sprintf("uuid=%s: exit code %d", e.UUID, e.Code)
}

// An OomError reports the process received an OOMKill from the kernel.
type OomError struct {
	UUID string
	Code int
}

// Error returns the error message in string format.
func (e *OomError) Error() string {
	return fmt.Sprintf("uuid=%s: received oom kill", e.UUID)
}

// A CommitError reports that a clone left another commit than the steps passed on that
// a restart does not run again.
type CommitError struct {
	UUID      string
	Want, Got string
}

// Error returns the error message in string format.
func (e *CommitError) Error() string {
	return fmt.Sprintf("the code is another: the steps that passed ran on %s, the clone has %s now. Restart the failed workflows again: this one then runs from the start", e.Want, cmp.Or(e.Got, "a commit it does not tell"))
}

// TimeoutExitCode is the exit code of a step ended by its timeout, as
// timeout(1) gives it.
const TimeoutExitCode = 124

// A TimeoutError reports the step ran longer than its timeout and was ended.
type TimeoutError struct {
	UUID    string
	Timeout time.Duration
}

// Error returns the error message in string format.
func (e *TimeoutError) Error() string {
	return fmt.Sprintf("uuid=%s: step timed out after %s", e.UUID, e.Timeout)
}

// An AfterError reports that the `after` of a step failed whose commands passed. It says
// nothing of the commands, so it is none of the errors above.
type AfterError struct {
	UUID string
	Text string
}

// Error returns the error message in string format.
func (e *AfterError) Error() string { return e.Text }

// IsStepFailure reports whether err was caused by a step itself terminating
// unsuccessfully (non-zero exit code, oom kill, its timeout or a clone of other code), as opposed to
// the runtime or backend failing to execute the workflow.
func IsStepFailure(err error) bool {
	var exitErr *ExitError
	var oomErr *OomError
	var timeoutErr *TimeoutError
	var commitErr *CommitError
	var afterErr *AfterError
	return errors.As(err, &afterErr) || errors.As(err, &commitErr) || errors.As(err, &exitErr) || errors.As(err, &oomErr) || errors.As(err, &timeoutErr)
}

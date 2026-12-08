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

package errors

import (
	"encoding/json"
	"fmt"
)

const (
	// MaxKept errors and warnings of a pipeline are kept at most, of
	// MaxKeptBytes of JSON: a config of a thousand steps without `when` has
	// a warning for each, more than the column of a MariaDB TEXT holds.
	MaxKept      = 100
	MaxKeptBytes = 48 << 10
)

// Bounded are the errors as a pipeline keeps them: the blocking ones first,
// then the warnings, in their order, MaxKept of them and MaxKeptBytes of
// JSON at most; when some are left out, a last warning tells how many.
func Bounded(errs []*PipelineError) []*PipelineError {
	if len(errs) <= MaxKept && size(errs) <= MaxKeptBytes {
		return errs
	}
	ordered := make([]*PipelineError, 0, len(errs))
	for _, e := range errs {
		if !e.IsWarning {
			ordered = append(ordered, e)
		}
	}
	for _, e := range errs {
		if e.IsWarning {
			ordered = append(ordered, e)
		}
	}
	// room for the warning that tells the rest
	kept := make([]*PipelineError, 0, MaxKept)
	bytes := 0
	for _, e := range ordered {
		n := size([]*PipelineError{e})
		if len(kept) == MaxKept-1 || bytes+n > MaxKeptBytes-512 {
			break
		}
		kept = append(kept, e)
		bytes += n
	}
	return append(kept, &PipelineError{
		Type:      PipelineErrorTypeGeneric,
		Message:   fmt.Sprintf("%d more errors and warnings are not kept", len(errs)-len(kept)),
		IsWarning: true,
	})
}

// size is the bytes of the errors in JSON, as the store keeps them.
func size(errs []*PipelineError) int {
	data, err := json.Marshal(errs)
	if err != nil {
		return 0
	}
	return len(data)
}

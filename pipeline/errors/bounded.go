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
	"strings"
)

const (
	// MaxKept errors and warnings of a pipeline are kept at most, of
	// MaxKeptBytes of JSON: a config of a thousand steps without `when` has
	// a warning for each, more than the column of a MariaDB TEXT holds.
	MaxKept      = 100
	MaxKeptBytes = 48 << 10
	// An error of more than maxOneBytes keeps maxMessageBytes of its
	// message and none of its data: a blocking error is never left out for
	// its size.
	maxOneBytes     = 8 << 10
	maxMessageBytes = 4 << 10
	// The room the last warning, telling the rest, takes at most.
	restBytes = 512
)

// Bounded are the errors as a pipeline keeps them: the blocking ones first,
// then the warnings, in their order, MaxKept of them and MaxKeptBytes of
// JSON at most; when some are left out, a last one tells how many, an error
// if one of them was.
func Bounded(errs []*PipelineError) []*PipelineError {
	if len(errs) <= MaxKept && size(errs) <= MaxKeptBytes {
		return errs
	}
	ordered := make([]*PipelineError, 0, len(errs))
	for _, e := range errs {
		if !e.IsWarning {
			ordered = append(ordered, trimmed(e))
		}
	}
	for _, e := range errs {
		if e.IsWarning {
			ordered = append(ordered, trimmed(e))
		}
	}
	// room for the warning that tells the rest
	kept := make([]*PipelineError, 0, MaxKept)
	bytes := 0
	for _, e := range ordered {
		n := size([]*PipelineError{e})
		if len(kept) == MaxKept-1 || bytes+n > MaxKeptBytes-restBytes {
			break
		}
		kept = append(kept, e)
		bytes += n
	}
	if len(kept) == len(ordered) {
		return kept // only trimmed
	}
	return append(kept, &PipelineError{
		Type:      PipelineErrorTypeGeneric,
		Message:   fmt.Sprintf("%d more errors and warnings are not kept", len(ordered)-len(kept)),
		IsWarning: ordered[len(kept)].IsWarning, // the blocking ones come first
	})
}

// trimmed is the error, or a copy of it kept small: its message cut, its
// data left out.
func trimmed(e *PipelineError) *PipelineError {
	if size([]*PipelineError{e}) <= maxOneBytes {
		return e
	}
	c := *e
	c.Data = nil
	if len(c.Message) > maxMessageBytes {
		c.Message = strings.ToValidUTF8(c.Message[:maxMessageBytes], "") + "…"
	}
	return &c
}

// size is the bytes of the errors in JSON, as the store keeps them.
func size(errs []*PipelineError) int {
	data, err := json.Marshal(errs)
	if err != nil {
		return 0
	}
	return len(data)
}

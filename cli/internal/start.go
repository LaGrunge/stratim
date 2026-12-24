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

package internal

import (
	"errors"
	"fmt"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// StartError is the error of a start in the repo: of one whose answer was lost it tells
// how to find out whether there is a pipeline.
func StartError(err error, repo string) error {
	if _, ok := errors.AsType[*woodpecker.StartUnknownError](err); ok {
		return fmt.Errorf("%w\nBefore you start it again, look for it in the newest pipelines: woodpecker-cli pipeline ls --limit 5 %s", err, repo)
	}
	return err
}

// NotStarted is the error of a pipeline that was made in the repo but could not start, nil
// of any other.
func NotStarted(pipeline *woodpecker.Pipeline, repo string) error {
	if pipeline.Status != woodpecker.StatusError {
		return nil
	}
	why := "see its page"
	for _, e := range pipeline.Errors {
		if !e.IsWarning {
			why = e.Message
			break
		}
	}
	return fmt.Errorf("pipeline %s#%d could not start: %s", repo, pipeline.Number, why)
}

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
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

func TestStartError(t *testing.T) {
	refused := errors.New("refused")
	assert.Equal(t, refused, StartError(refused, "me/app"))

	err := StartError(&woodpecker.StartUnknownError{Err: errors.New("EOF")}, "me/app")
	assert.ErrorContains(t, err, "it is not known whether the pipeline started: EOF")
	assert.ErrorContains(t, err, "woodpecker-cli pipeline ls --limit 5 me/app")
}

func TestNotStarted(t *testing.T) {
	assert.NoError(t, NotStarted(&woodpecker.Pipeline{Status: woodpecker.StatusPending}, "me/app"))
	err := NotStarted(&woodpecker.Pipeline{Number: 7, Status: woodpecker.StatusError, Errors: []*woodpecker.PipelineError{
		{Message: "old syntax", IsWarning: true}, {Message: "no such step"},
	}}, "me/app")
	assert.EqualError(t, err, "pipeline me/app#7 could not start: no such step")
}

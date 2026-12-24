//go:build test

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

package dummy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
)

// placedKey is that of the files put in the workspace of a step.
type placedKey struct{ taskUUID, stepUUID string }

// Folders implements delivery.Backend.
func (e *dummy) Folders(context.Context) error { return nil }

// StartStepWith implements delivery.Backend. The log of the step starts with a
// line "input <path> <size> <mode> <sha256>" of each file.
func (e *dummy) StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []delivery.File, placed func()) error {
	if fail, _ := strconv.ParseBool(step.Environment[EnvKeyStepPlaceFail]); fail {
		return &delivery.PlaceError{Err: errors.New("expected fail")}
	}
	var lines strings.Builder
	for _, f := range files {
		h := sha256.New()
		n, err := io.Copy(h, f.Open())
		if err != nil {
			return &delivery.PlaceError{Err: err}
		}
		fmt.Fprintf(&lines, "input %s %d %o %x\n", f.Path, n, f.Mode, h.Sum(nil))
	}
	e.kv.Store(placedKey{taskUUID, step.UUID}, lines.String())
	placed()
	return e.StartStep(ctx, step, taskUUID)
}

// placed are the lines of the files of the step.
func (e *dummy) placed(step *backend_types.Step, taskUUID string) string {
	lines, _ := e.kv.Load(placedKey{taskUUID, step.UUID})
	text, _ := lines.(string)
	return text
}

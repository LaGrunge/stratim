// Copyright 2026 LaGrunge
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

package explain

import (
	"context"
	"errors"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

// partLogs are the logs with only the lines of a part of the step, numbered as in the
// whole: those from the line from on, before the line to.
type partLogs struct {
	Logs
	from, to int
}

// partOf gives the logs with only the part of the step, all of them of "".
func partOf(logs Logs, step *model.Step, part model.StepPart) Logs {
	if part == "" {
		return logs
	}
	from, to := step.LogPart(part)
	return partLogs{Logs: logs, from: from, to: to}
}

// ReadsWhole is that of the store.
func (p partLogs) ReadsWhole() bool { return service_log.ReadsWhole(p.Logs) }

func (p partLogs) LogLastLine(ctx context.Context, step *model.Step) (int, error) {
	last, err := p.Logs.LogLastLine(ctx, step)
	if last = min(last, p.to-1); err != nil || last < p.from {
		return -1, err
	}
	return last, nil
}

var errPartRead = errors.New("the part of the log is read")

func (p partLogs) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	from = max(from, p.from)
	if from >= p.to {
		return nil
	}
	err := p.Logs.LogStreamFrom(ctx, step, from, func(entry *model.LogEntry) error {
		if entry.Line >= p.to {
			return errPartRead
		}
		return fn(entry)
	})
	if errors.Is(err, errPartRead) {
		return nil
	}
	return err
}

// inputOf is how the step ended, or the part of it that did not pass.
func inputOf(step *model.Step, part model.StepPart) *Input {
	in := &Input{ExitCode: step.ExitCode, State: step.State, Error: step.Error, After: part == model.PartAfter}
	if in.After && step.After.State.IsFailure() {
		in.ExitCode, in.State, in.Error = step.After.ExitCode, step.After.State, step.After.Error
	}
	return in
}

// ofAfter has the titles of the causes tell that it was the after of the step.
func ofAfter(causes []Cause) []Cause {
	for i, c := range causes {
		title, step := strings.CutPrefix(c.Title, "the step ")
		switch {
		case step:
			title = "after " + title
		case !strings.HasPrefix(title, "after"):
			title = "after: " + title
		}
		causes[i].Title = truncateRunes(title, MaxTitleRunes)
	}
	return causes
}

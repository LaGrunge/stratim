// Copyright 2022 Woodpecker Authors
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

package agent

import (
	"io"
	"sync"

	"github.com/rs/zerolog"

	"go.woodpecker-ci.org/woodpecker/v3/agent/log"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/logging"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/shared"
	pipeline_utils "go.woodpecker-ci.org/woodpecker/v3/pipeline/utils"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
)

// stepLogs are the writers of the steps' logs, for lines after those of the
// steps.
type stepLogs struct {
	mu      sync.Mutex
	writers map[*backend_types.Step]*stepLog
	// open makes the writer of a step.
	open func(step *backend_types.Step) *stepLog
}

// stepLog writes the log of a step.
type stepLog struct {
	io.Writer
	// lines tells how many lines were written.
	lines func() int
	// after is the number of the first line of the `after` of the step, nil before that.
	after *int
}

// of is the writer of a step, one for all lines of its log.
func (l *stepLogs) of(step *backend_types.Step) *stepLog {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, there := l.writers[step]
	if !there {
		if l.writers == nil {
			l.writers = make(map[*backend_types.Step]*stepLog)
		}
		w = l.open(step)
		l.writers[step] = w
	}
	return w
}

// afterFrom is the number of the first line of the `after` of a step, first asked for as
// that begins: once all lines of the commands were written, and before one of its own.
func (l *stepLogs) afterFrom(step *backend_types.Step) int {
	w := l.of(step)
	l.mu.Lock()
	defer l.mu.Unlock()
	if w.after == nil {
		w.after = new(w.lines())
	}
	return *w.after
}

// line adds a line to the log of a step, before the step writes to it or after:
// while it does its own may be cut.
func (l *stepLogs) line(step *backend_types.Step, line string) {
	_, _ = io.WriteString(l.of(step), line+"\n")
}

func (r *Runner) newStepLogs(workflow *rpc.Workflow, run attemptRun) *stepLogs {
	var secrets []string
	for _, secret := range workflow.Config.Secrets {
		secrets = append(secrets, secret.Value)
	}
	return &stepLogs{open: func(step *backend_types.Step) *stepLog {
		lines := log.NewLineWriter(r.client, run.stepUUID(step), workflow.Attempt)
		return &stepLog{Writer: shared.NewSecretsReplaceWriter(lines, secrets), lines: lines.Lines}
	}}
}

func (r *Runner) createLogger(_logger zerolog.Logger, logs *stepLogs) logging.Logger {
	return func(step *backend_types.Step, rc io.ReadCloser) error {
		defer rc.Close()

		logger := _logger.With().
			Str("image", step.Image).
			Logger()

		logger.Debug().Msg("log stream opened")

		if err := pipeline_utils.CopyLineByLine(logs.of(step), rc, pipeline.MaxLogLineLength); err != nil {
			logger.Error().Err(err).Msg("copy limited logStream part")
		}

		logger.Debug().Msg("log stream copied, close ...")
		return nil
	}
}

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
type stepLogs struct{ sync.Map }

// line adds a line to the log of a step, if it has one: no other is written to
// it any more.
func (l *stepLogs) line(step *backend_types.Step, line string) {
	if w, ok := l.Load(step); ok {
		_, _ = io.WriteString(w.(io.Writer), line+"\n") //nolint:forcetypeassert // see createLogger
	}
}

func (r *Runner) createLogger(_logger zerolog.Logger, workflow *rpc.Workflow, run attemptRun, logs *stepLogs) logging.Logger {
	return func(step *backend_types.Step, rc io.ReadCloser) error {
		defer rc.Close()

		logger := _logger.With().
			Str("image", step.Image).
			Logger()

		var secrets []string
		for _, secret := range workflow.Config.Secrets {
			secrets = append(secrets, secret.Value)
		}

		logger.Debug().Msg("log stream opened")

		logStream := shared.NewSecretsReplaceWriter(log.NewLineWriter(r.client, run.stepUUID(step), workflow.Attempt), secrets)
		logs.Store(step, logStream)
		if err := pipeline_utils.CopyLineByLine(logStream, rc, pipeline.MaxLogLineLength); err != nil {
			logger.Error().Err(err).Msg("copy limited logStream part")
		}

		logger.Debug().Msg("log stream copied, close ...")
		return nil
	}
}

// Copyright 2022 Woodpecker Authors
// Copyright 2011 Drone.IO Inc.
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

package log

import (
	"bytes"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
)

// LineWriter sends logs to the client.
type LineWriter struct {
	sync.Mutex

	peer      rpc.Peer
	stepUUID  string
	attempt   int
	num       int
	startTime time.Time
}

// NewLineWriter returns a new line reader of the step, of the attempt of its
// workflow.
//
// Secret masking is not handled here; wrap the writer with
// shared.NewSecretsReplaceWriter.
func NewLineWriter(peer rpc.Peer, stepUUID string, attempt int) *LineWriter {
	lw := &LineWriter{
		peer:      peer,
		stepUUID:  stepUUID,
		attempt:   attempt,
		startTime: time.Now().UTC(),
	}
	return lw
}

// Lines tells how many lines were written.
func (w *LineWriter) Lines() int {
	w.Lock()
	defer w.Unlock()
	return w.num
}

func (w *LineWriter) Write(p []byte) (n int, err error) {
	log.Trace().Str("step-uuid", w.stepUUID).Msgf("grpc write line: %s", p)

	w.Lock()
	defer w.Unlock()
	line := &rpc.LogEntry{
		// remove trailing newline; clone as p must not be retained
		Data:     bytes.Clone(bytes.TrimSuffix(p, []byte("\n"))),
		StepUUID: w.stepUUID,
		Attempt:  w.attempt,
		Time:     int64(time.Since(w.startTime).Seconds()),
		Type:     rpc.LogEntryStdout,
		Line:     w.num,
		Taken:    time.Now().UnixMilli(),
	}

	w.num++

	w.peer.EnqueueLog(line)
	return len(p), nil
}

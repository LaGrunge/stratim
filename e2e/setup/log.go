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

//go:build test

package setup

import (
	"bytes"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

// Log is what the server logged since CaptureLog.
type Log struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *Log) write(p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.Write(p)
}

// String returns the lines logged.
func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// logTee writes the log where it goes and to the logs captured.
type logTee struct {
	out  io.Writer
	mu   sync.Mutex
	logs []*Log
}

var tee = &logTee{out: io.Discard}

func (t *logTee) Write(p []byte) (int, error) {
	t.mu.Lock()
	logs := slices.Clone(t.logs)
	t.mu.Unlock()
	for _, l := range logs {
		l.write(p)
	}
	return t.out.Write(p)
}

// LogWriter is the writer of the server's log in the scenarios: it writes
// to out, and to the logs CaptureLog captures. TestMain sets it once,
// before any server runs, so the logger never changes under one.
func LogWriter(out io.Writer) io.Writer {
	tee.out = out
	return tee
}

// CaptureLog keeps what the server logs, through LogWriter, from now until
// the test ends: warnings at least, whatever WOODPECKER_LOG_LEVEL says.
func CaptureLog(t *testing.T) *Log {
	t.Helper()
	if level := zerolog.GlobalLevel(); level > zerolog.WarnLevel {
		zerolog.SetGlobalLevel(zerolog.WarnLevel)
		t.Cleanup(func() { zerolog.SetGlobalLevel(level) })
	}
	l := &Log{}
	tee.mu.Lock()
	tee.logs = append(tee.logs, l)
	tee.mu.Unlock()
	t.Cleanup(func() {
		tee.mu.Lock()
		defer tee.mu.Unlock()
		tee.logs = slices.DeleteFunc(tee.logs, func(o *Log) bool { return o == l })
	})
	return l
}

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

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildCLI is the command line, built.
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "woodpecker-cli")
	out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

// cliCommand is a command of the command line, against the server.
func cliCommand(t *testing.T, bin, server string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, bin, args...)
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(),
		"WOODPECKER_SERVER="+server,
		"WOODPECKER_TOKEN=token",
		"WOODPECKER_DISABLE_UPDATE_CHECK=true",
		"XDG_CONFIG_HOME="+t.TempDir(),
	)
	return command
}

// Ctrl-C ends a start whose answer does not come: nothing is sent after it, and the
// command tells how to find out.
func TestStartInterrupted(t *testing.T) {
	bin := buildCLI(t)
	for name, args := range map[string][]string{
		"create":       {"create", "--branch", "main", "1"},
		"start":        {"start", "1", "2"},
		"start failed": {"start", "--failed", "1", "2"},
		"deploy":       {"deploy", "1", "2", "production"},
	} {
		t.Run(name, func(t *testing.T) {
			var sent atomic.Int32
			came := make(chan struct{}, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte("{}"))
					return
				}
				sent.Add(1)
				_, _ = io.Copy(io.Discard, r.Body) // else the end of the client is not seen
				came <- struct{}{}
				<-r.Context().Done()
			}))
			defer server.Close()
			command := cliCommand(t, bin, server.URL, append([]string{"pipeline"}, args...)...)
			var out bytes.Buffer
			command.Stdout, command.Stderr = &out, &out
			require.NoError(t, command.Start())
			<-came
			require.NoError(t, command.Process.Signal(syscall.SIGINT))
			require.Error(t, command.Wait())
			assert.Equal(t, 1, command.ProcessState.ExitCode(), out.String())
			assert.EqualValues(t, 1, sent.Load())
			assert.Contains(t, out.String(), "not known whether the pipeline started")
			assert.Contains(t, out.String(), "pipeline ls --limit 5 1")
		})
	}
}

// A pipeline that was made but could not start fails the command. What is read before is
// asked for again when its answer is lost.
func TestStartOfAnError(t *testing.T) {
	bin := buildCLI(t)
	for name, args := range map[string][]string{
		"create": {"create", "--branch", "main", "me/app"},
		"start":  {"start", "me/app", "2"},
		"deploy": {"deploy", "me/app", "2", "production"},
	} {
		t.Run(name, func(t *testing.T) {
			var read atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && read.Add(1) == 1 {
					if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
						conn.Close()
					}
					return
				}
				_, _ = w.Write([]byte(`{"id":7,"number":7,"status":"error","errors":[{"message":"no such step"}]}`))
			}))
			defer server.Close()
			command := cliCommand(t, bin, server.URL, append([]string{"pipeline"}, args...)...)
			out, err := command.CombinedOutput()
			require.Error(t, err)
			assert.Equal(t, 1, command.ProcessState.ExitCode(), string(out))
			assert.Contains(t, string(out), "pipeline me/app#7 could not start: no such step")
			assert.GreaterOrEqual(t, read.Load(), int32(2))
		})
	}
}

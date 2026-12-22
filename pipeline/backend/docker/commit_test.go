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

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/client"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// exitedDaemon is a docker daemon whose containers exited with a code, and
// hold files.
type exitedDaemon struct {
	exitCode string
	files    map[string]string
	read     []string
}

func (d *exitedDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/wait"):
		_, _ = w.Write([]byte(`{"StatusCode":` + d.exitCode + `}`))
	case strings.HasSuffix(r.URL.Path, "/json"):
		_, _ = w.Write([]byte(`{"State":{"ExitCode":` + d.exitCode + `}}`))
	case strings.HasSuffix(r.URL.Path, "/archive"):
		name := r.URL.Query().Get("path")
		d.read = append(d.read, name)
		content, ok := d.files[name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString([]byte("{}")))
		archive := tar.NewWriter(w)
		_ = archive.WriteHeader(&tar.Header{Name: "file", Mode: 0o644, Size: int64(len(content))})
		_, _ = archive.Write([]byte(content))
		_ = archive.Close()
	}
}

func TestWaitStepBuiltCommit(t *testing.T) {
	sha := strings.Repeat("a1", 20)
	head := map[string]string{"/w/src/.git/HEAD": sha + "\n"}
	for name, c := range map[string]struct {
		stepType backend_types.StepType
		exitCode string
		files    map[string]string
		want     string
		reads    int
	}{
		"a ref checked out": {backend_types.StepTypeClone, "0", head, sha, 1},
		"a commit the branch was reset to": {backend_types.StepTypeClone, "0", map[string]string{
			"/w/src/.git/HEAD": "ref: refs/heads/main\n", "/w/src/.git/refs/heads/main": sha + "\n",
		}, sha, 2},
		"no repository":      {backend_types.StepTypeClone, "0", nil, backend_types.BuiltCommitUnknown, 1},
		"a clone failed":     {backend_types.StepTypeClone, "1", head, "", 0},
		"a step not a clone": {backend_types.StepTypeCommands, "0", head, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			daemon := &exitedDaemon{exitCode: c.exitCode, files: c.files}
			srv := httptest.NewServer(daemon)
			defer srv.Close()
			cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
			require.NoError(t, err)

			state, err := (&docker{client: cl}).WaitStep(t.Context(), &backend_types.Step{
				Name: "clone", UUID: "clone-uuid", Type: c.stepType, Environment: map[string]string{"CI_WORKSPACE": "/w/src"},
			}, "task")
			require.NoError(t, err)
			assert.True(t, state.Exited)
			assert.Equal(t, c.want, state.BuiltCommit)
			assert.Len(t, daemon.read, c.reads)
		})
	}
}

// Only what a clone or a cancel explains is told quietly: the daemon failing,
// or not answering in time, is warned of with the step.
func TestBuiltCommitWarns(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		cancel bool
		level  string
	}{
		"no file":          {http.StatusNotFound, false, "debug"},
		"canceled":         {http.StatusInternalServerError, true, "debug"},
		"the daemon fails": {http.StatusInternalServerError, false, "warn"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			logger, level := log.Logger, zerolog.GlobalLevel()
			log.Logger = zerolog.New(&out)
			zerolog.SetGlobalLevel(zerolog.DebugLevel)
			t.Cleanup(func() { log.Logger = logger; zerolog.SetGlobalLevel(level) })

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.status) }))
			defer srv.Close()
			cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
			require.NoError(t, err)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			if c.cancel {
				cancel(nil)
			}
			step := &backend_types.Step{UUID: "clone-uuid", Environment: map[string]string{"CI_WORKSPACE": "/w"}}
			assert.Equal(t, backend_types.BuiltCommitUnknown, (&docker{client: cl}).builtCommit(ctx, step))
			assert.Contains(t, out.String(), `"level":"`+c.level+`"`)
			assert.Contains(t, out.String(), `"stepUUID":"clone-uuid"`)
		})
	}
}

func TestBuiltCommitTimeoutWarns(t *testing.T) {
	var out bytes.Buffer
	logger := log.Logger
	log.Logger = zerolog.New(&out)
	t.Cleanup(func() { log.Logger = logger })
	synctest.Test(t, func(t *testing.T) {
		cl, err := client.New(client.WithAPIVersion("1.51"), client.WithHTTPClient(&http.Client{Transport: hangingDaemon{}}))
		require.NoError(t, err)
		start := time.Now()
		step := &backend_types.Step{UUID: "clone-uuid", Environment: map[string]string{"CI_WORKSPACE": "/w"}}
		assert.Equal(t, backend_types.BuiltCommitUnknown, (&docker{client: cl}).builtCommit(t.Context(), step))
		assert.Equal(t, builtCommitTimeout, time.Since(start))
	})
	assert.Contains(t, out.String(), `"level":"warn"`)
}

// hangingDaemon answers no request.
type hangingDaemon struct{}

func (hangingDaemon) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

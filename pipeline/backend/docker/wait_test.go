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

package docker

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// cutDaemon is a daemon, maybe behind a proxy, that is lost now and then as a container
// is waited for, which ends with 3.
type cutDaemon struct {
	// Of each request: "" is answered, "refused" loses the connection before the answer,
	// "taken" in it, and else it is a status with its text. The ones after are answered.
	answers []string

	mu    sync.Mutex
	asked []string
}

func (d *cutDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, path, _ := strings.Cut(r.URL.Path, "/containers/")
	d.mu.Lock()
	n := len(d.asked)
	d.asked = append(d.asked, path)
	d.mu.Unlock()
	answer := ""
	if n < len(d.answers) {
		answer = d.answers[n]
	}
	status, text, _ := strings.Cut(answer, " ")
	switch code, _ := strconv.Atoi(status); {
	case answer == "refused" || answer == "taken":
		if answer == "taken" {
			w.WriteHeader(http.StatusOK)
			_ = http.NewResponseController(w).Flush()
		}
		panic(http.ErrAbortHandler) //nolint:forbidigo // closes the connection
	case code != 0:
		http.Error(w, text, code)
	case strings.HasSuffix(path, "/json"):
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"State":{"ExitCode":3}}`)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"StatusCode":3}`)
	}
}

func TestWaitLosesTheConnection(t *testing.T) {
	const wait, inspect, gone = "c1/wait", "c1/json", "404 No such container: c1"
	step := &backend_types.Step{Name: "build", UUID: "u1"}
	for name, tt := range map[string]struct {
		answers []string
		asked   []string
		err     func(error) bool
	}{
		"never":                       {asked: []string{wait, inspect}},
		"once it was taken":           {answers: []string{"taken"}, asked: []string{wait, wait, inspect}},
		"before it is taken":          {answers: []string{"refused"}, asked: []string{wait, wait, inspect}},
		"twice":                       {answers: []string{"taken", "refused"}, asked: []string{wait, wait, wait, inspect}},
		"as the end is read":          {answers: []string{"", "taken"}, asked: []string{wait, inspect, wait, inspect}},
		"behind a proxy":              {answers: []string{"taken", "503 <html>no server", "502 <html>", "504 <html>"}, asked: []string{wait, wait, wait, wait, wait, inspect}},
		"behind one, as it is read":   {answers: []string{"", "503 <html>no server"}, asked: []string{wait, inspect, wait, inspect}},
		"and the daemon fails":        {answers: []string{"taken", "500 broken"}, asked: []string{wait, wait}, err: errdefs.IsInternal},
		"and the container is gone":   {answers: []string{"taken", gone}, asked: []string{wait, wait}, err: errdefs.IsNotFound}, // whatever has its name by then is not asked for
		"never, the container is not": {answers: []string{gone}, asked: []string{wait}, err: errdefs.IsNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &cutDaemon{answers: tt.answers}
			srv := httptest.NewServer(d)
			defer srv.Close()
			cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
			require.NoError(t, err)
			e := &docker{client: cl, waitPause: time.Millisecond}
			e.containers.Store(step.UUID, "c1")

			state, err := e.WaitStep(t.Context(), step, "task")
			assert.Equal(t, tt.asked, d.asked)
			if tt.err != nil {
				assert.True(t, tt.err(err), err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, &backend_types.State{Exited: true, ExitCode: 3}, state)
		})
	}
}

// A step whose output and end are lost with the connection ends with its own code, and
// its log tells that it may lack something.
func TestStepLosesTheConnection(t *testing.T) {
	step, _ := newStepDaemon(t, stdout("begins\n"))
	waits := &cutDaemon{answers: []string{"refused", "refused", "503 <html>no server"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/wait") || strings.HasSuffix(r.URL.Path, "/json") {
			waits.ServeHTTP(w, r)
			return
		}
		step.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cl, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.51"))
	require.NoError(t, err)
	e := &docker{client: cl, waitPause: time.Millisecond}
	e.info.OSType = "linux"

	require.NoError(t, e.StartStep(t.Context(), testStep, "task"))
	log, err := e.TailStep(t.Context(), testStep, "task")
	require.NoError(t, err)
	out, _ := io.ReadAll(log)
	assert.Equal(t, "begins\n"+stepEndedEarly, string(out))

	state, err := e.WaitStep(t.Context(), testStep, "task")
	require.NoError(t, err)
	assert.Equal(t, 3, state.ExitCode)
	assert.Equal(t, []string{toContainerName(testStep) + "/wait", "c1/wait", "c1/wait", "c1/wait", "c1/json"}, waits.asked)
}

// The container is waited for by the ID it was created with.
func TestStartStepKeepsTheID(t *testing.T) {
	_, e := newStepDaemon(t)
	require.NoError(t, e.StartStep(t.Context(), testStep, "task"))
	id, _ := e.containers.Load(testStep.UUID)
	assert.Equal(t, "c1", id)
	require.NoError(t, e.DestroyStep(t.Context(), testStep, "task"))
	_, kept := e.containers.Load(testStep.UUID)
	assert.False(t, kept)
}

// heldClient is a client whose nth wait goes as wait says: how long until it is taken,
// how long it is held then, and what ends it.
type heldClient struct {
	client.APIClient
	wait  func(n int) (taken, held time.Duration, err error)
	waits int
}

func (c *heldClient) ContainerWait(ctx context.Context, _ string, _ client.ContainerWaitOptions) client.ContainerWaitResult {
	taken, held, err := c.wait(c.waits)
	c.waits++
	result, errs := make(chan container.WaitResponse, 1), make(chan error, 1)
	select {
	case <-time.After(taken):
	case <-ctx.Done():
		errs <- ctx.Err()
		return client.ContainerWaitResult{Result: result, Error: errs}
	}
	time.AfterFunc(held, func() {
		if err != nil {
			errs <- err
			return
		}
		result <- container.WaitResponse{}
	})
	return client.ContainerWaitResult{Result: result, Error: errs}
}

func (c *heldClient) ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	return client.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{}}}, nil
}

func TestWaitForTheDaemon(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: io.EOF}
	for name, tt := range map[string]struct {
		wait   func(n int) (taken, held time.Duration, err error)
		cancel time.Duration
		took   time.Duration // how long the step waits at most, and 10 s less at least
		fails  string
	}{
		"away for good": {
			wait: func(int) (time.Duration, time.Duration, error) { return 0, 0, refused },
			took: waitAway, fails: "lost the connection to the Docker daemon while the step ran",
		},
		"it hangs": {
			wait: func(n int) (time.Duration, time.Duration, error) {
				if n == 0 {
					return 0, time.Minute, io.ErrUnexpectedEOF
				}
				return time.Hour, 0, nil
			},
			took: time.Minute + waitAway, fails: "does not answer",
		},
		// as a proxy does that ends every connection after a while
		"cut again and again": {
			wait: func(n int) (time.Duration, time.Duration, error) {
				if n < 10 {
					return 0, time.Minute, io.ErrUnexpectedEOF
				}
				return 0, time.Minute, nil
			},
			took: 11*time.Minute + 5*time.Second,
		},
		"canceled in a pause": {
			wait:   func(int) (time.Duration, time.Duration, error) { return 0, 0, refused },
			cancel: 20 * time.Second, took: 20 * time.Second, fails: "context canceled",
		},
		"canceled while it hangs": {
			wait: func(n int) (time.Duration, time.Duration, error) {
				if n == 0 {
					return 0, 0, refused
				}
				return time.Hour, 0, nil
			},
			cancel: 20 * time.Second, took: 20 * time.Second, fails: "context canceled",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context()) //nolint:forbidigo
				defer cancel()
				if tt.cancel > 0 {
					time.AfterFunc(tt.cancel, cancel)
				}
				start := time.Now()
				_, err := (&docker{client: &heldClient{wait: tt.wait}}).WaitStep(ctx, &backend_types.Step{UUID: "u1"}, "task")
				took := time.Since(start)
				if tt.fails == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, tt.fails)
				}
				assert.LessOrEqual(t, took, tt.took)
				if tt.cancel > 0 {
					assert.Equal(t, tt.took, took, "a cancel is not held up")
				} else {
					assert.Greater(t, took, tt.took-10*time.Second)
				}
			})
		})
	}
}

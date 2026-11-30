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

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// stream serves one stream of the frames given, then holds it open until
// release is closed.
func stream(t *testing.T, release <-chan struct{}, frames ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/events", r.URL.Path)
		assert.Equal(t, "pipeline.created", r.URL.Query().Get("types"))
		assert.Equal(t, "info", r.URL.Query().Get("min_severity"), "pipeline.created is told at info, below the default")
		w.Header().Set("Content-Type", "text/event-stream")
		for _, f := range frames {
			fmt.Fprint(w, f)
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-release
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueueWatcherKicks(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	srv := stream(t, release,
		"id: 1\nevent: hello\ndata: {\"v\":1}\n\n",
		"id: 2\nevent: pipeline.created\ndata: {\"v\":1,\"id\":2,\"type\":\"pipeline.created\",\"severity\":\"info\"}\n\n",
		": ping\n\n",
	)
	var kicks atomic.Int32
	w := NewQueueWatcher(woodpecker.NewClient(srv.URL, srv.Client()), func() { kicks.Add(1) })
	w.kickAgain = 50 * time.Millisecond
	go w.Run(t.Context())

	// once for the stream, once for the pipeline, and again a little later:
	// its workflows are queued after the server told of it
	require.Eventually(t, func() bool { return kicks.Load() == 3 }, 5*time.Second, time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, int32(3), kicks.Load(), "not for a ping")
}

func TestQueueWatcherRefused(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	var kicks atomic.Int32
	w := NewQueueWatcher(woodpecker.NewClient(srv.URL, srv.Client()), func() { kicks.Add(1) })
	err := w.follow(t.Context())
	assert.Error(t, err, "a refusal a retry does not help ends the follower")
	assert.Zero(t, kicks.Load(), "nothing kicked: the timer goes on alone")
}

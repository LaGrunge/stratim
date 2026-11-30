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
)

func TestQueueWatcherFollow(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/events", r.URL.Path)
		assert.Equal(t, "pipeline.created", r.URL.Query().Get("types"))
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "id: 1\nevent: hello\ndata: {}\n\n")
		fmt.Fprint(w, "id: 2\nevent: pipeline.created\ndata: {\"type\":\"pipeline.created\"}\n\n")
		fmt.Fprint(w, ": ping\n\n")
		fmt.Fprint(w, "id: 3\nevent: pipeline.created\ndata: {}\n\n")
		flusher.Flush()
		<-release
	}))
	defer srv.Close()

	var kicks atomic.Int32
	w := NewQueueWatcher(&http.Client{Transport: bearer("tok")}, srv.URL+"/", func() { kicks.Add(1) })
	done := make(chan error)
	go func() { done <- w.follow(t.Context()) }()

	// once open, and once for each pipeline made; not for hello or a ping
	require.Eventually(t, func() bool { return kicks.Load() == 3 }, 5*time.Second, time.Millisecond)
	close(release)
	assert.ErrorIs(t, <-done, errStreamEnded)
}

func TestQueueWatcherRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	var kicks atomic.Int32
	err := NewQueueWatcher(srv.Client(), srv.URL, func() { kicks.Add(1) }).follow(t.Context())
	assert.ErrorContains(t, err, "401")
	assert.Zero(t, kicks.Load(), "nothing kicked: the timer goes on alone")
}

func TestQueueWatcherSubscribesAgain(t *testing.T) {
	var subscriptions atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		subscriptions.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		// the stream ends at once, as when the server restarts
	}))
	defer srv.Close()

	var kicks atomic.Int32
	go NewQueueWatcher(srv.Client(), srv.URL, func() { kicks.Add(1) }).Run(t.Context())
	require.Eventually(t, func() bool { return subscriptions.Load() >= 2 }, 10*time.Second, 10*time.Millisecond, "subscribed again")
	assert.GreaterOrEqual(t, kicks.Load(), int32(2), "kicked each time, for what it missed")
}

// bearer adds a token to each request.
type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

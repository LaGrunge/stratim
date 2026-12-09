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

// Package agents drives AI agents that wait for CI as they do in a
// checkout: woodpecker-cli pipeline watch, and ci_wait through the stdio
// bridge of woodpecker-cli mcp; and the proxy in front of the server that
// they wait through.
package agents

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Proxy is the proxy in front of the server: it passes the requests on, or
// answers a status of its own for a while, as the proxy of the production
// setup does while the server behind it is recreated (a bare 404) or stops
// (its forward-auth a bare 500).
type Proxy struct {
	// URL is the address of the proxy.
	URL string

	proxy *httputil.ReverseProxy
	mu    sync.Mutex
	// answer is the status answered instead of passing on, 0 to pass on.
	answer int
	// cancels end the requests in flight.
	cancels map[*http.Request]context.CancelFunc
}

// errCut ends the requests a Proxy cuts.
var errCut = errors.New("the proxy cut the request")

// NewProxy serves a proxy to the target until the test ends.
func NewProxy(t testing.TB, target string) *Proxy {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatalf("the address of the server: %v", err)
	}
	p := &Proxy{proxy: httputil.NewSingleHostReverseProxy(u), cancels: make(map[*http.Request]context.CancelFunc)}
	p.proxy.FlushInterval = -1
	p.proxy.ErrorLog = log.New(io.Discard, "", 0) // the requests it cuts
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	return p
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	if status := p.answer; status != 0 {
		p.mu.Unlock()
		http.Error(w, http.StatusText(status), status)
		return
	}
	ctx, cancelCause := context.WithCancelCause(r.Context())
	cancel := func() { cancelCause(errCut) }
	r = r.WithContext(ctx)
	p.cancels[r] = cancel
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.cancels, r)
		p.mu.Unlock()
		cancel()
	}()
	p.proxy.ServeHTTP(w, r)
}

// Down cuts the requests in flight, a streamed answer amid its stream,
// and answers the status for the time given.
func (p *Proxy) Down(status int, d time.Duration) {
	p.mu.Lock()
	p.answer = status
	p.cut()
	p.mu.Unlock()
	time.Sleep(d)
	p.mu.Lock()
	p.answer = 0
	p.mu.Unlock()
}

// Cut cuts the requests in flight, a streamed answer amid its stream.
func (p *Proxy) Cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut()
}

func (p *Proxy) cut() {
	for _, cancel := range p.cancels {
		cancel()
	}
}

// InFlight is how many requests the proxy passes on now.
func (p *Proxy) InFlight() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.cancels)
}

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

package woodpecker

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// quickStarts has a lost start sent again at once.
func quickStarts(t *testing.T) {
	t.Helper()
	waits := againAfter
	againAfter = []time.Duration{0, 0, 0}
	t.Cleanup(func() { againAfter = waits })
}

func lose(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		conn.Close()
	}
}

// sentKeys are the keys of the requests that came.
type sentKeys struct {
	mu   sync.Mutex
	keys []string
}

func (s *sentKeys) add(r *http.Request) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, r.Header.Get("Idempotency-Key"))
	return len(s.keys)
}

func (s *sentKeys) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.keys)
}

func TestStartOnce(t *testing.T) {
	quickStarts(t)
	const ok = `{"id":7,"number":7}`
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	lost := func(w http.ResponseWriter, _ *http.Request) { lose(w) }
	starts := map[string]func(Client) (int64, error){
		"create": func(c Client) (int64, error) {
			p, err := c.PipelineCreate(1, &PipelineOptions{Branch: "main"})
			return p.ID, err
		},
		"start": func(c Client) (int64, error) {
			p, err := c.PipelineStart(1, 2, PipelineStartOptions{})
			return p.ID, err
		},
		"restart failed": func(c Client) (int64, error) {
			p, err := c.PipelineRestartFailed(1, 2, PipelineStartOptions{})
			return p.ID, err
		},
		"deploy": func(c Client) (int64, error) {
			p, err := c.Deploy(1, 2, DeployOptions{DeployTo: "prod"})
			return p.ID, err
		},
		"restart by id": func(c Client) (int64, error) {
			p, err := c.PipelineRestart(2, PipelineRestartOptions{})
			return p.ID, err
		},
	}
	for name, tt := range map[string]struct {
		answers []http.HandlerFunc // the last one from then on
		sent    int
		unknown bool
		err     string
	}{
		"answered":                     {[]http.HandlerFunc{answer(200, ok)}, 1, false, ""},
		"lost once":                    {[]http.HandlerFunc{lost, answer(200, ok)}, 2, false, ""},
		"cut":                          {[]http.HandlerFunc{answer(200, `{"id":`), answer(200, ok)}, 2, false, ""},
		"of a proxy":                   {[]http.HandlerFunc{answer(502, "bad gateway"), answer(503, ""), answer(504, ""), answer(200, ok)}, 4, false, ""},
		"timed out in a proxy":         {[]http.HandlerFunc{answer(408, ""), answer(200, ok)}, 2, false, ""},
		"lost each time":               {[]http.HandlerFunc{lost}, 4, true, "not known whether the pipeline started"},
		"refused":                      {[]http.HandlerFunc{answer(403, "no")}, 1, false, "no"},
		"failed":                       {[]http.HandlerFunc{answer(500, "broken")}, 1, false, "broken"},
		"refused after one was lost":   {[]http.HandlerFunc{lost, answer(401, "no")}, 2, true, "not known whether the pipeline started"},
		"nothing to run":               {[]http.HandlerFunc{answer(204, "")}, 1, false, "nothing was started"},
		"the forge away, nothing made": {[]http.HandlerFunc{answer(503, "away")}, 4, false, "away"},
		"to be asked later": {[]http.HandlerFunc{func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("the forge is away"))
		}}, 1, false, "the forge is away"},
		"sent to another path": {[]http.HandlerFunc{func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/moved")
			w.WriteHeader(http.StatusPermanentRedirect)
		}, func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil || r.URL.Path != "/moved" || r.Method != http.MethodPost || int64(len(body)) != r.ContentLength {
				w.WriteHeader(http.StatusTeapot)
			}
			_, _ = w.Write([]byte(ok))
		}}, 2, false, ""},
	} {
		for start, do := range starts {
			t.Run(name+"/"+start, func(t *testing.T) {
				keys := new(sentKeys)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					sent := keys.add(r)
					tt.answers[min(sent, len(tt.answers))-1](w, r)
				}))
				defer server.Close()
				id, err := do(NewClient(server.URL, server.Client()))
				got := keys.all()
				require.Len(t, got, tt.sent)
				assert.NotEmpty(t, got[0])
				for _, key := range got {
					assert.Equal(t, got[0], key, "one key")
				}
				if tt.err == "" {
					require.NoError(t, err)
					assert.EqualValues(t, 7, id)
					return
				}
				require.ErrorContains(t, err, tt.err)
				unknown := new(StartUnknownError)
				assert.Equal(t, tt.unknown, errors.As(err, &unknown))
				if tt.unknown {
					assert.Equal(t, got[0], unknown.IdempotencyKey)
				}
			})
		}
	}
}

// A server that cannot be reached started nothing.
func TestStartOfNoServer(t *testing.T) {
	quickStarts(t)
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err := NewClient(server.URL, http.DefaultClient).PipelineCreate(1, &PipelineOptions{})
	require.ErrorContains(t, err, "connection refused")
	unknown := new(StartUnknownError)
	assert.False(t, errors.As(err, &unknown))
}

// Requests that are never sent are not of a pipeline that may be there.
func TestStartNotSent(t *testing.T) {
	quickStarts(t)
	unknown := new(StartUnknownError)

	_, err := NewClient("ftp://ci.example.com", &http.Client{}).PipelineCreate(1, &PipelineOptions{})
	require.ErrorContains(t, err, "unsupported protocol scheme")
	assert.False(t, errors.As(err, &unknown))

	proxy := httptest.NewServer(http.NotFoundHandler())
	proxy.Close()
	at, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	through := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(at)}}
	_, err = NewClient("https://ci.example.com", through).PipelineCreate(1, &PipelineOptions{})
	require.ErrorContains(t, err, "proxyconnect")
	assert.False(t, errors.As(err, &unknown))
}

// answered is called once an answer came.
type answered func()

func (f answered) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	f()
	return resp, err
}

// Once the context is done nothing is sent again.
func TestStartCanceled(t *testing.T) {
	stopped := errors.New("stopped")
	for name, tt := range map[string]struct {
		status  int
		unknown bool
	}{
		"may have started": {http.StatusBadGateway, true},
		"nothing started":  {http.StatusServiceUnavailable, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			waits := againAfter
			againAfter = []time.Duration{time.Hour}
			defer func() { againAfter = waits }()
			var sent atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sent.Add(1)
				w.WriteHeader(tt.status)
			}))
			defer server.Close()
			_, err := NewClientWithContext(ctx, server.URL, &http.Client{Transport: answered(func() { cancel(stopped) })}).PipelineCreate(1, &PipelineOptions{})
			require.ErrorIs(t, err, stopped)
			_, unknown := errors.AsType[*StartUnknownError](err)
			assert.EqualValues(t, 1, sent.Load())
			assert.Equal(t, tt.unknown, unknown)
		})
	}
}

// The key of the caller is the one of every try.
func TestStartWithKey(t *testing.T) {
	quickStarts(t)
	var keys *sentKeys
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys.add(r)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	c := NewClient(server.URL, server.Client())
	for _, start := range []func() error{
		func() error { _, err := c.PipelineCreate(1, &PipelineOptions{IdempotencyKey: "k"}); return err },
		func() error { _, err := c.PipelineStart(1, 2, PipelineStartOptions{IdempotencyKey: "k"}); return err },
		func() error {
			_, err := c.PipelineRestartFailed(1, 2, PipelineStartOptions{IdempotencyKey: "k"})
			return err
		},
		func() error { _, err := c.Deploy(1, 2, DeployOptions{IdempotencyKey: "k"}); return err },
		func() error { _, err := c.PipelineRestart(2, PipelineRestartOptions{IdempotencyKey: "k"}); return err },
	} {
		keys = new(sentKeys)
		unknown := new(StartUnknownError)
		require.ErrorAs(t, start(), &unknown)
		assert.Equal(t, "k", unknown.IdempotencyKey)
		assert.Equal(t, []string{"k", "k", "k", "k"}, keys.all())
	}
}

// A server that is not trusted is not asked again, and got nothing.
func TestStartUntrusted(t *testing.T) {
	quickStarts(t)
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	dials := 0
	cli := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		return new(net.Dialer).DialContext(ctx, network, addr)
	}}}
	_, err := NewClient(server.URL, cli).PipelineCreate(1, &PipelineOptions{})
	require.ErrorContains(t, err, "certificate")
	_, unknown := errors.AsType[*StartUnknownError](err)
	assert.False(t, unknown)
	assert.Equal(t, 1, dials)
}

// silent takes requests and never answers.
type silent struct{ sent int }

func (s *silent) RoundTrip(r *http.Request) (*http.Response, error) {
	s.sent++
	if trace := httptrace.ContextClientTrace(r.Context()); trace != nil {
		trace.WroteHeaders()
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// An answer that never comes is lost after a while.
func TestStartNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := new(silent)
		from := time.Now()
		c := NewClientWithContext(t.Context(), "http://ci.example.com", &http.Client{Transport: server}, ReadsAgain())
		_, err := c.PipelineCreate(1, &PipelineOptions{})
		require.ErrorContains(t, err, "not known whether the pipeline started: no answer within 3m0s")
		assert.Equal(t, 4, server.sent)
		assert.Equal(t, 4*3*time.Minute+7*time.Second, time.Since(from))

		from, server.sent = time.Now(), 0
		_, err = c.RepoLookup("me/app")
		require.EqualError(t, err, "no answer within 30s")
		assert.Equal(t, 4, server.sent)
		assert.Equal(t, 4*30*time.Second+7*time.Second, time.Since(from))
	})
}

// A handler that never answers, over a connection.
func TestStartNoAnswerOnce(t *testing.T) {
	quickStarts(t)
	limit := startLimit
	startLimit = 100 * time.Millisecond
	defer func() { startLimit = limit }()
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		_, _ = io.Copy(io.Discard, r.Body) // else the end of the client is not seen
		<-r.Context().Done()
	}))
	defer server.Close()
	_, err := NewClient(server.URL, server.Client()).PipelineCreate(1, &PipelineOptions{})
	require.ErrorContains(t, err, "not known whether the pipeline started: no answer within 100ms")
	assert.EqualValues(t, 4, sent.Load())
}

// The reads of a client are sent again only if it is told to.
func TestReadsAgain(t *testing.T) {
	quickStarts(t)
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if sent.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"id":3}`))
	}))
	defer server.Close()
	repo, err := NewClientWithContext(t.Context(), server.URL, server.Client(), ReadsAgain()).RepoLookup("me/app")
	require.NoError(t, err)
	assert.EqualValues(t, 3, repo.ID)
	sent.Store(0)
	_, err = NewClient(server.URL, server.Client()).RepoLookup("me/app")
	require.Error(t, err)
	assert.EqualValues(t, 1, sent.Load())
}

// Canceled between two tries, a start tells why it ended, not what failed before.
func TestStartCanceledInWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stopped := errors.New("stopped")
		ctx, cancel := context.WithCancelCause(t.Context())
		sent := 0
		broken := roundTrip(func(*http.Request) (*http.Response, error) {
			sent++
			return nil, errors.New("connection reset")
		})
		time.AfterFunc(500*time.Millisecond, func() { cancel(stopped) })
		from := time.Now()
		_, err := NewClientWithContext(ctx, "http://ci.example.com", &http.Client{Transport: broken}).PipelineCreate(1, &PipelineOptions{})
		require.EqualError(t, err, "stopped")
		assert.Equal(t, 500*time.Millisecond, time.Since(from))
		assert.Equal(t, 1, sent)
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A redirect the client does not follow is an answer: nothing was made, nor will be.
func TestStartRedirectRefused(t *testing.T) {
	quickStarts(t)
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.Header().Set("Location", "https://other.example.com/")
		w.WriteHeader(http.StatusPermanentRedirect)
	}))
	defer server.Close()
	refused := errors.New("refused")
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return refused }}
	_, err := NewClient(server.URL, cli).PipelineCreate(1, &PipelineOptions{})
	require.ErrorIs(t, err, refused)
	_, unknown := errors.AsType[*StartUnknownError](err)
	assert.False(t, unknown)
	assert.EqualValues(t, 1, sent.Load())
}

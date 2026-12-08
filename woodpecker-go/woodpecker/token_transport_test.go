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
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redirectPair is a server that redirects to another host, and what the
// other one was sent in the headers of the token.
func redirectPair(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization")+r.Header.Get(BotTokenHeader))
	}))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/ok", http.StatusFound)
			return
		}
		if r.URL.Path == "/ok" {
			seen = append(seen, "server:"+r.Header.Get("Authorization")+r.Header.Get(BotTokenHeader))
			return
		}
		// another port is another origin
		http.Redirect(w, r, other.URL+"/away", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestTokenTransportOnlyToServer(t *testing.T) {
	for _, token := range []string{"personal", "stb_bot"} {
		srv, seen := redirectPair(t)
		trans, err := NewTokenTransport(srv.URL, token, nil)
		require.NoError(t, err)
		// a client that follows every redirect still sends the token only to the server
		resp, err := (&http.Client{Transport: trans}).Get(srv.URL + "/elsewhere")
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, []string{""}, *seen, "the other host gets no token: %s", token)
	}
}

func TestBotTokenTransportPinsTheFirstHost(t *testing.T) {
	srv, seen := redirectPair(t)
	resp, err := (&http.Client{Transport: NewBotTokenTransport("stb_bot", nil)}).Get(srv.URL + "/elsewhere")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, []string{""}, *seen)
}

func TestSameOriginRedirects(t *testing.T) {
	srv, seen := redirectPair(t)
	trans, err := NewTokenTransport(srv.URL, "personal", nil)
	require.NoError(t, err)
	client := &http.Client{Transport: trans, CheckRedirect: SameOriginRedirects(srv.URL)}

	resp, err := client.Get(srv.URL + "/same")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, []string{"server:Bearer personal"}, *seen, "a redirect on the server is followed with the token")

	resp, err = client.Get(srv.URL + "/elsewhere")
	if err == nil {
		resp.Body.Close()
	}
	var redirect *RedirectError
	require.True(t, errors.As(err, &redirect), "%v", err)
	assert.Contains(t, err.Error(), "the server redirects to http://127.0.0.1:")
	assert.Contains(t, err.Error(), "/away; set the server to that address")
	assert.Len(t, *seen, 1, "the other host is never asked")
}

func TestNewTokenTransportWantsAURL(t *testing.T) {
	_, err := NewTokenTransport("ci.example.com", "personal", nil)
	assert.Error(t, err)
}

func TestOriginNormalized(t *testing.T) {
	same := [][2]string{
		{"https://ci.example.com", "https://ci.example.com:443/api"},
		{"HTTPS://CI.Example.COM", "https://ci.example.com"},
		{"http://ci.example.com:80", "http://ci.example.com"},
		{"https://bücher.example", "https://xn--bcher-kva.example"},
		{"http://[::1]:80", "http://[::1]"},
	}
	for _, p := range same {
		a, err := originOf(p[0])
		require.NoError(t, err)
		b, err := originOf(p[1])
		require.NoError(t, err)
		assert.Equal(t, a, b, "%s and %s", p[0], p[1])
	}
	other := [][2]string{
		{"https://ci.example.com", "http://ci.example.com"},
		{"https://ci.example.com", "https://ci.example.com:8443"},
		{"http://ci.example.com", "http://ci.example.com:443"},
		{"https://ci.example.com", "https://ci.example.com.evil"},
	}
	for _, p := range other {
		a, err := originOf(p[0])
		require.NoError(t, err)
		b, err := originOf(p[1])
		require.NoError(t, err)
		assert.NotEqual(t, a, b, "%s and %s", p[0], p[1])
	}
}

// A redirect from https to http on the same host is refused, and the token
// not sent there.
func TestSameOriginRedirectsRefusesDowngrade(t *testing.T) {
	check := SameOriginRedirects("https://ci.example.com")
	req, err := http.NewRequest(http.MethodGet, "http://ci.example.com/api", nil)
	require.NoError(t, err)
	var redirect *RedirectError
	assert.True(t, errors.As(check(req, nil), &redirect))

	req, err = http.NewRequest(http.MethodGet, "https://CI.example.com:443/api", nil)
	require.NoError(t, err)
	assert.NoError(t, check(req, nil), "the default port and case are the same origin")

	trans, err := NewTokenTransport("https://ci.example.com", "personal", nil)
	require.NoError(t, err)
	tt, ok := trans.(*tokenTransport)
	require.True(t, ok)
	assert.False(t, tt.allowed(&url.URL{Scheme: "http", Host: "ci.example.com"}), "no token over http")
	assert.True(t, tt.allowed(req.URL))
}

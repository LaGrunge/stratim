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

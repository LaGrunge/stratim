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
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/net/idna"
)

// NewTokenTransport sends the token with each request to the scheme and host
// of server, over base (http.DefaultTransport if nil): a bot token in
// BotTokenHeader, any other as a Bearer token in Authorization. A request to
// another scheme or host goes without it.
func NewTokenTransport(server, token string, base http.RoundTripper) (http.RoundTripper, error) {
	origin, err := originOf(server)
	if err != nil {
		return nil, err
	}
	if IsBotToken(token) {
		return newTokenTransport(origin, BotTokenHeader, token, base), nil
	}
	return newTokenTransport(origin, "Authorization", "Bearer "+token, base), nil
}

// RedirectError is a redirect of the server to another scheme or host,
// which a client of a token does not follow.
type RedirectError struct {
	// Location is where the server redirects to.
	Location string
}

func (e *RedirectError) Error() string {
	return fmt.Sprintf("the server redirects to %s; set the server to that address", e.Location)
}

// SameOriginRedirects is the CheckRedirect of an http.Client that follows a
// redirect only to the scheme and host of server, at most 10 in a row.
func SameOriginRedirects(server string) func(*http.Request, []*http.Request) error {
	want, err := originOf(server)
	return func(req *http.Request, via []*http.Request) error {
		if err != nil || origin(req.URL) != want {
			return &RedirectError{Location: req.URL.String()}
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
}

// maxRedirects is as many redirects in a row as http.Client follows.
const maxRedirects = 10

// tokenTransport sets a header to a value on each request to origin. An
// empty origin becomes that of the first request.
type tokenTransport struct {
	header string
	value  string
	base   http.RoundTripper

	mu     sync.Mutex
	origin string
}

func newTokenTransport(origin, header, value string, base http.RoundTripper) *tokenTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &tokenTransport{header: header, value: value, base: base, origin: origin}
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.allowed(req.URL) {
		req = req.Clone(req.Context())
		req.Header.Set(t.header, t.value)
	}
	return t.base.RoundTrip(req)
}

// allowed tells whether the token may go to u.
func (t *tokenTransport) allowed(u *url.URL) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.origin == "" {
		t.origin = origin(u)
	}
	return origin(u) == t.origin
}

// originOf is the scheme and host of a server address.
func originOf(server string) (string, error) {
	u, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("the server address %q is not a URL: %w", server, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("the server address %q has no scheme or host", server)
	}
	return origin(u), nil
}

// origin is the scheme and host of u, in lower case, the host in its ASCII
// form and without the default port of the scheme: https://H and
// https://h:443 are one origin, http://h another.
func origin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		host = ascii
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" || strings.Contains(host, ":") {
		// an IPv6 address keeps its brackets
		host = net.JoinHostPort(host, port)
		host = strings.TrimSuffix(host, ":")
	}
	return scheme + "://" + host
}

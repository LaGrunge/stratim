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

package internal

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// newClient runs NewClient with the args as global flags, and gives what it
// wrote to stderr.
func newClient(t *testing.T, args ...string) (woodpecker.Client, string, error) {
	t.Helper()
	var client woodpecker.Client
	var newErr error
	var errOut bytes.Buffer
	app := &cli.Command{
		Name: "woodpecker-cli",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "server"}, &cli.StringFlag{Name: "token"}, &cli.BoolFlag{Name: "skip-verify"},
			&cli.StringFlag{Name: "socks-proxy"}, &cli.BoolFlag{Name: "socks-proxy-off"},
		},
		ErrWriter: &errOut,
		Action: func(ctx context.Context, c *cli.Command) error {
			client, newErr = NewClient(ctx, c)
			return nil
		},
	}
	require.NoError(t, app.Run(t.Context(), append([]string{"woodpecker-cli"}, args...)))
	return client, errOut.String(), newErr
}

func TestNewClientHTTPS(t *testing.T) {
	for _, server := range []string{"https://ci.example.com", "http://localhost:8000", "http://127.0.0.2", "http://[::1]:8000"} {
		_, _, err := newClient(t, "--server", server, "--token", "secret")
		assert.NoError(t, err, server)
	}
	for _, server := range []string{"http://ci.example.com", "http://10.0.0.1", "ftp://ci.example.com", "ci.example.com"} {
		_, _, err := newClient(t, "--server", server, "--token", "secret")
		assert.Error(t, err, server)
	}
	_, _, err := newClient(t, "--server", "http://ci.example.com", "--token", "secret")
	assert.ErrorContains(t, err, "is not https")

	t.Setenv("STRATIM_INSECURE_HTTP", "1")
	_, _, err = newClient(t, "--server", "http://ci.example.com", "--token", "secret")
	assert.NoError(t, err, "an explicit opt-out")
}

func TestNewClientSkipVerifyWarns(t *testing.T) {
	_, errOut, err := newClient(t, "--server", "https://ci.example.com", "--token", "secret", "--skip-verify")
	require.NoError(t, err)
	assert.Equal(t, "warning: --skip-verify is on: the certificate of the server is not checked\n", errOut)
	_, errOut, _ = newClient(t, "--server", "https://ci.example.com", "--token", "secret", "--skip-verify")
	assert.Empty(t, errOut, "once in a process")
}

func TestNewClientRedirects(t *testing.T) {
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.Header.Get("Authorization")+r.Header.Get(woodpecker.BotTokenHeader))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()

	for _, token := range []string{"secret", "stb_bot"} {
		client, _, err := newClient(t, "--server", srv.URL, "--token", token)
		require.NoError(t, err)
		_, err = client.Self()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the server redirects to "+other.URL+"/api/user; set the server to that address")
	}
	assert.Empty(t, leaked, "the other host is never asked")
}

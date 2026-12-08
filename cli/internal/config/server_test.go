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

package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// tokenFile writes a token file with the mode.
func tokenFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	require.NoError(t, os.Chmod(path, mode))
	return path
}

func TestResolvePairs(t *testing.T) {
	file := tokenFile(t, "  from-file\n", 0o600)
	setup := func() (*Config, error) {
		return &Config{ServerURL: "https://setup", Token: "setup-token", LogLevel: "debug"}, nil
	}
	flags := func(server, token, file string) pairSource {
		return pairSource{serverName: "--server", tokenName: "--token", tokenFileName: "--token-file", server: server, token: token, tokenFile: file}
	}
	for _, tc := range []struct {
		name   string
		flags  pairSource
		env    map[string]string
		want   Endpoint
		failed string
	}{
		{name: "flags", flags: flags("https://flag", "flag-token", ""), want: Endpoint{Server: "https://flag", Token: "flag-token"}},
		{name: "flags with a token file", flags: flags("https://flag", "", file), want: Endpoint{Server: "https://flag", Token: "from-file"}},
		{name: "stratim", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN": "s-token"}, want: Endpoint{Server: "https://s", Token: "s-token"}},
		{name: "stratim with a token file", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN_FILE": file}, want: Endpoint{Server: "https://s", Token: "from-file"}},
		{name: "woodpecker", env: map[string]string{"WOODPECKER_SERVER": "https://w", "WOODPECKER_TOKEN": "w-token"}, want: Endpoint{Server: "https://w", Token: "w-token"}},
		{name: "setup", want: Endpoint{Server: "https://setup", Token: "setup-token", LogLevel: "debug"}},
		{
			name: "flags before the environment", flags: flags("https://flag", "flag-token", ""),
			env:  map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN": "s-token"},
			want: Endpoint{Server: "https://flag", Token: "flag-token"},
		},
		{
			name: "stratim before woodpecker",
			env:  map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN": "s-token", "WOODPECKER_SERVER": "https://w", "WOODPECKER_TOKEN": "w-token"},
			want: Endpoint{Server: "https://s", Token: "s-token"},
		},
		{
			name: "flag server, stratim token", flags: flags("https://flag", "", ""), env: map[string]string{"STRATIM_TOKEN": "s-token"},
			failed: "the server and the token come from different places: the server from --server, the token from STRATIM_TOKEN",
		},
		{
			name: "stratim server, woodpecker token", env: map[string]string{"STRATIM_SERVER": "https://s", "WOODPECKER_TOKEN": "w-token"},
			failed: "the server from STRATIM_SERVER, the token from WOODPECKER_TOKEN",
		},
		{
			name: "woodpecker server, stratim token file", env: map[string]string{"WOODPECKER_SERVER": "https://w", "STRATIM_TOKEN_FILE": file},
			failed: "the server from WOODPECKER_SERVER, the token from STRATIM_TOKEN_FILE",
		},
		{
			name: "stratim server alone", env: map[string]string{"STRATIM_SERVER": "https://s"},
			failed: "the server from STRATIM_SERVER, the token from the setup context",
		},
		{
			name: "flag token alone", flags: flags("", "flag-token", ""),
			failed: "the server from the setup context, the token from --token",
		},
		{
			name: "stratim server, half of woodpecker", env: map[string]string{"STRATIM_SERVER": "https://s", "WOODPECKER_SERVER": "https://w", "WOODPECKER_TOKEN": "w-token"},
			failed: "the server from STRATIM_SERVER, the token from WOODPECKER_TOKEN",
		},
		{
			name: "a token and a token file", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN": "s-token", "STRATIM_TOKEN_FILE": file},
			failed: "set STRATIM_TOKEN or STRATIM_TOKEN_FILE, not both",
		},
		{
			name: "a missing token file", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN_FILE": file + ".missing"},
			failed: "STRATIM_TOKEN_FILE: ",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolve(tc.flags, func(name string) string { return tc.env[name] }, setup)
			if tc.failed != "" {
				assert.ErrorContains(t, err, tc.failed)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, *got)
		})
	}

	got, err := resolve(pairSource{}, func(string) string { return "" }, func() (*Config, error) { return nil, errors.New("no setup") })
	require.NoError(t, err)
	assert.Equal(t, Endpoint{}, *got, "nothing anywhere is no endpoint")
}

func TestResolveFromTheCommand(t *testing.T) {
	file := tokenFile(t, "from-file", 0o600)
	t.Setenv("STRATIM_SERVER", "")
	t.Setenv("STRATIM_TOKEN", "")
	t.Setenv("STRATIM_TOKEN_FILE", "")
	t.Setenv("WOODPECKER_SERVER", "https://w")
	t.Setenv("WOODPECKER_TOKEN", "")
	run := func(args ...string) (*Endpoint, error) {
		var got *Endpoint
		var resolveErr error
		// the global flags of a command, as of "woodpecker-cli mcp"
		app := &cli.Command{
			Name:  "woodpecker-cli",
			Flags: []cli.Flag{&cli.StringFlag{Name: "server"}, &cli.StringFlag{Name: "token"}, &cli.StringFlag{Name: "token-file"}},
			Commands: []*cli.Command{{Name: "sub", Action: func(ctx context.Context, c *cli.Command) error {
				got, resolveErr = Resolve(ctx, c)
				return nil
			}}},
		}
		require.NoError(t, app.Run(t.Context(), append(append([]string{"woodpecker-cli"}, args...), "sub")))
		return got, resolveErr
	}
	got, err := run("--server", "https://flag", "--token-file", file)
	require.NoError(t, err)
	assert.Equal(t, Endpoint{Server: "https://flag", Token: "from-file"}, *got)

	_, err = run("--token", "flag-token")
	assert.ErrorContains(t, err, "the server from WOODPECKER_SERVER, the token from --token")
}

func TestResolveSetup(t *testing.T) {
	file := tokenFile(t, "from-file\n", 0o600)
	flags := func(server, token, file string) pairSource {
		return pairSource{serverName: "--server or the argument", tokenName: "--token", tokenFileName: "--token-file", server: server, token: token, tokenFile: file}
	}
	for _, tc := range []struct {
		name   string
		flags  pairSource
		env    map[string]string
		want   Endpoint
		failed string
	}{
		{name: "nothing: setup asks", want: Endpoint{}},
		{name: "a server: the token from its web UI", flags: flags("https://flag", "", ""), want: Endpoint{Server: "https://flag"}},
		{name: "stratim server alone", env: map[string]string{"STRATIM_SERVER": "https://s"}, want: Endpoint{Server: "https://s"}},
		{name: "flags with a token file", flags: flags("https://flag", "", file), want: Endpoint{Server: "https://flag", Token: "from-file"}},
		{name: "stratim with a token file", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN_FILE": file}, want: Endpoint{Server: "https://s", Token: "from-file"}},
		{name: "woodpecker", env: map[string]string{"WOODPECKER_SERVER": "https://w", "WOODPECKER_TOKEN": "w-token"}, want: Endpoint{Server: "https://w", Token: "w-token"}},
		{
			name: "argument server, stratim token", flags: flags("https://arg", "", ""), env: map[string]string{"STRATIM_TOKEN": "s-token"},
			failed: "the server from --server or the argument, the token from STRATIM_TOKEN",
		},
		{
			name: "a token without a server", env: map[string]string{"STRATIM_TOKEN_FILE": file},
			failed: "the server from the prompt of setup, the token from STRATIM_TOKEN_FILE",
		},
		{
			name: "a token file of mode 644", env: map[string]string{"STRATIM_SERVER": "https://s", "STRATIM_TOKEN_FILE": tokenFile(t, "x", 0o644)},
			failed: "STRATIM_TOKEN_FILE: the token file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.name == "a token file of mode 644" {
				t.Skip("the mode is not checked on Windows")
			}
			got, err := resolveSetup(tc.flags, func(name string) string { return tc.env[name] })
			if tc.failed != "" {
				assert.ErrorContains(t, err, tc.failed)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, *got)
		})
	}
}

// setup takes the server from its argument as from --server.
func TestResolveSetupFromTheCommand(t *testing.T) {
	for _, name := range []string{"STRATIM_SERVER", "STRATIM_TOKEN", "STRATIM_TOKEN_FILE", "WOODPECKER_SERVER", "WOODPECKER_TOKEN"} {
		t.Setenv(name, "")
	}
	file := tokenFile(t, "from-file", 0o600)
	run := func(args ...string) (*Endpoint, error) {
		var got *Endpoint
		var resolveErr error
		app := &cli.Command{
			Name:  "woodpecker-cli",
			Flags: []cli.Flag{&cli.StringFlag{Name: "server"}, &cli.StringFlag{Name: "token"}, &cli.StringFlag{Name: "token-file"}},
			Commands: []*cli.Command{{Name: "setup", Action: func(_ context.Context, c *cli.Command) error {
				got, resolveErr = ResolveSetup(c)
				return nil
			}}},
		}
		require.NoError(t, app.Run(t.Context(), append([]string{"woodpecker-cli"}, args...)))
		return got, resolveErr
	}
	got, err := run("--token-file", file, "setup", "https://arg")
	require.NoError(t, err)
	assert.Equal(t, Endpoint{Server: "https://arg", Token: "from-file"}, *got)

	got, err = run("setup", "--server", "https://flag")
	require.NoError(t, err)
	assert.Equal(t, Endpoint{Server: "https://flag"}, *got)

	t.Setenv("WOODPECKER_TOKEN", "w-token")
	_, err = run("setup", "https://arg")
	assert.ErrorContains(t, err, "the server from --server or the argument, the token from WOODPECKER_TOKEN")
}

func TestReadTokenFile(t *testing.T) {
	token, err := ReadTokenFile(tokenFile(t, "\n stb_secret \n", 0o600))
	require.NoError(t, err)
	assert.Equal(t, "stb_secret", token)

	_, err = ReadTokenFile(tokenFile(t, "stb_secret", 0o400))
	assert.NoError(t, err)

	for _, mode := range []os.FileMode{0o640, 0o604, 0o644} {
		if runtime.GOOS == "windows" {
			break // the mode is not checked on Windows
		}
		_, err = ReadTokenFile(tokenFile(t, "stb_secret", mode))
		assert.ErrorContains(t, err, "may be read by others", mode.String())
		assert.NotContains(t, err.Error(), "stb_secret", "an error never tells the token")
	}

	_, err = ReadTokenFile(tokenFile(t, " \n", 0o600))
	assert.ErrorContains(t, err, "is empty")

	_, err = ReadTokenFile(tokenFile(t, "stb_secret\nstb_other\n", 0o600))
	assert.ErrorContains(t, err, "has more than one line")
	assert.NotContains(t, err.Error(), "stb_secret", "an error never tells the token")

	_, err = ReadTokenFile(t.TempDir())
	assert.ErrorContains(t, err, "not a regular file")
}

// A symlink is followed, and the mode is that of the file it points to. A
// file of another user is not tested: a test cannot make one.
func TestReadTokenFileSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode is not checked on Windows")
	}
	link := func(target string) string {
		path := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(target, path))
		return path
	}
	token, err := ReadTokenFile(link(tokenFile(t, "stb_secret\n", 0o600)))
	require.NoError(t, err)
	assert.Equal(t, "stb_secret", token)

	_, err = ReadTokenFile(link(tokenFile(t, "stb_secret\n", 0o644)))
	assert.ErrorContains(t, err, "may be read by others")
}

func TestCheckServer(t *testing.T) {
	t.Setenv(InsecureHTTPEnv, "")
	for server, ok := range map[string]bool{
		"https://ci.example.com": true, "http://localhost": true, "http://LOCALHOST:80": true, "http://127.1.2.3:9": true,
		"http://[::1]": true, "http://ci.example.com": false, "http://192.168.1.1": false, "ci.example.com": false,
		"ws://ci.example.com": false, "https://": false,
	} {
		assert.Equal(t, ok, CheckServer(server) == nil, server)
	}
}

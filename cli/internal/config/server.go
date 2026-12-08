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
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/urfave/cli/v3"
)

// InsecureHTTPEnv, set to 1, allows a server address that is http and not
// on this machine.
const InsecureHTTPEnv = "STRATIM_INSECURE_HTTP"

// CheckServer refuses a server address that is not a URL, or is not https
// and not on this machine (localhost, 127.0.0.0/8, ::1), unless
// InsecureHTTPEnv is 1.
func CheckServer(server string) error {
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("the server address %q is not an https:// URL", server)
	}
	if u.Scheme == "https" || isLoopback(u.Hostname()) || os.Getenv(InsecureHTTPEnv) == "1" {
		return nil
	}
	return fmt.Errorf("the server address %s is not https: the token would cross the network in the clear; "+
		"use https://, or set %s=1 to allow it", server, InsecureHTTPEnv)
}

// isLoopback tells whether a host is this machine.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var skipVerifyWarned sync.Once

// WarnSkipVerify writes to w (stderr if nil), once in a process, that the
// certificate of the server is not checked.
func WarnSkipVerify(w io.Writer) {
	if w == nil {
		w = os.Stderr
	}
	skipVerifyWarned.Do(func() {
		_, _ = fmt.Fprintln(w, "warning: --skip-verify is on: the certificate of the server is not checked")
	})
}

// Endpoint is a server and its token, from one place.
type Endpoint struct {
	Server string
	Token  string
	// LogLevel is that of the setup context, if the endpoint is.
	LogLevel string
}

// The environment variables of the server and the token of Stratim.
const (
	ServerEnv    = "STRATIM_SERVER"
	TokenEnv     = "STRATIM_TOKEN"
	TokenFileEnv = "STRATIM_TOKEN_FILE"
)

// pairSource is a place the server and the token may come from, with the
// names it gives them.
type pairSource struct {
	serverName, tokenName, tokenFileName string
	server, token, tokenFile             string
}

// tokenFrom names where the token of a source comes from.
func (s pairSource) tokenFrom() string {
	if s.token == "" && s.tokenFile != "" {
		return s.tokenFileName
	}
	return s.tokenName
}

// Resolve gives the server and the token from one place: both from the
// flags (--server with --token or --token-file), both from STRATIM_SERVER
// with STRATIM_TOKEN or STRATIM_TOKEN_FILE, both from WOODPECKER_SERVER with
// WOODPECKER_TOKEN, or both from the setup context, first found first. One
// from a place and the other from another is an error. With neither
// anywhere, the endpoint is empty.
func Resolve(ctx context.Context, c *cli.Command) (*Endpoint, error) {
	flags := pairSource{serverName: "--server", tokenName: "--token", tokenFileName: "--token-file"}
	if c.IsSet("server") {
		flags.server = c.String("server")
	}
	if c.IsSet("token") {
		flags.token = c.String("token")
	}
	if c.IsSet("token-file") {
		flags.tokenFile = c.String("token-file")
	}
	return resolve(flags, os.Getenv, func() (*Config, error) { return setupConfig(ctx, c) })
}

// setupConfig is the server and token of the setup context, else of the
// legacy config file.
func setupConfig(ctx context.Context, c *cli.Command) (*Config, error) {
	if conf, err := GetCurrentContext(ctx, c); err == nil {
		return conf, nil
	}
	// TODO: remove with next major release
	return Get(ctx, c, c.String("config"))
}

func resolve(flags pairSource, getenv func(string) string, setup func() (*Config, error)) (*Endpoint, error) {
	sources := []pairSource{
		flags,
		{
			serverName: ServerEnv, tokenName: TokenEnv, tokenFileName: TokenFileEnv,
			server: getenv(ServerEnv), token: getenv(TokenEnv), tokenFile: getenv(TokenFileEnv),
		},
		{
			serverName: "WOODPECKER_SERVER", tokenName: "WOODPECKER_TOKEN",
			server: getenv("WOODPECKER_SERVER"), token: getenv("WOODPECKER_TOKEN"),
		},
	}
	var serverAt, tokenAt *pairSource
	for i := range sources {
		s := &sources[i]
		if s.token != "" && s.tokenFile != "" {
			return nil, fmt.Errorf("set %s or %s, not both", s.tokenName, s.tokenFileName)
		}
		if serverAt == nil && s.server != "" {
			serverAt = s
		}
		if tokenAt == nil && (s.token != "" || s.tokenFile != "") {
			tokenAt = s
		}
	}
	switch {
	case serverAt == nil && tokenAt == nil:
		conf, err := setup()
		if err != nil || conf.ServerURL == "" || conf.Token == "" {
			// not set up: the caller tells how to
			return &Endpoint{}, nil //nolint:nilerr // no setup is no endpoint
		}
		return &Endpoint{Server: conf.ServerURL, Token: conf.Token, LogLevel: conf.LogLevel}, nil
	case serverAt == nil:
		return nil, mixed("the setup context", tokenAt.tokenFrom())
	case tokenAt == nil:
		return nil, mixed(serverAt.serverName, "the setup context")
	case serverAt != tokenAt:
		return nil, mixed(serverAt.serverName, tokenAt.tokenFrom())
	}
	token := tokenAt.token
	if token == "" {
		var err error
		if token, err = ReadTokenFile(tokenAt.tokenFile); err != nil {
			return nil, fmt.Errorf("%s: %w", tokenAt.tokenFileName, err)
		}
	}
	return &Endpoint{Server: serverAt.server, Token: token}, nil
}

func mixed(server, token string) error {
	return fmt.Errorf("the server and the token come from different places: the server from %s, the token from %s; "+
		"set both in one place", server, token)
}

// ReadTokenFile reads a token from a file only its owner may read, trimmed.
func ReadTokenFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("the token file %s may be read by others (mode %04o); make it the owner's only with chmod 600",
			path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("the token file " + path + " is empty")
	}
	return token, nil
}

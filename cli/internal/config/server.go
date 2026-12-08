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
	return resolve(flagSource(c), os.Getenv, func() (*Config, error) { return setupConfig(ctx, c) })
}

// ResolveSetup gives the server and the token setup is to save, by the
// rule of Resolve but never from the setup context, which setup makes: the
// server from --server or the argument with --token or --token-file, else
// from STRATIM_* or WOODPECKER_*. Either may be empty, as setup asks for the
// server and gets the token from the server's web UI; a token without its
// server is an error, as is a pair from two places.
func ResolveSetup(c *cli.Command) (*Endpoint, error) {
	flags := flagSource(c)
	if flags.server == "" {
		flags.server = c.Args().First()
	}
	flags.serverName = "--server or the argument"
	return resolveSetup(flags, os.Getenv)
}

// flagSource is the server and the token of the flags.
func flagSource(c *cli.Command) pairSource {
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
	return flags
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

// findPair gives the first source with a server and the first with a token,
// nil where none has one.
func findPair(flags pairSource, getenv func(string) string) (serverAt, tokenAt *pairSource, err error) {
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
	for i := range sources {
		s := &sources[i]
		if s.token != "" && s.tokenFile != "" {
			return nil, nil, fmt.Errorf("set %s or %s, not both", s.tokenName, s.tokenFileName)
		}
		if serverAt == nil && s.server != "" {
			serverAt = s
		}
		if tokenAt == nil && (s.token != "" || s.tokenFile != "") {
			tokenAt = s
		}
	}
	return serverAt, tokenAt, nil
}

func resolve(flags pairSource, getenv func(string) string, setup func() (*Config, error)) (*Endpoint, error) {
	serverAt, tokenAt, err := findPair(flags, getenv)
	if err != nil {
		return nil, err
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
	token, err := tokenAt.read()
	if err != nil {
		return nil, err
	}
	return &Endpoint{Server: serverAt.server, Token: token}, nil
}

func resolveSetup(flags pairSource, getenv func(string) string) (*Endpoint, error) {
	serverAt, tokenAt, err := findPair(flags, getenv)
	switch {
	case err != nil:
		return nil, err
	case serverAt == nil && tokenAt == nil:
		return &Endpoint{}, nil
	case tokenAt == nil:
		// the token comes from the web UI of this server
		return &Endpoint{Server: serverAt.server}, nil
	case serverAt == nil:
		return nil, mixed("the prompt of setup", tokenAt.tokenFrom())
	case serverAt != tokenAt:
		return nil, mixed(serverAt.serverName, tokenAt.tokenFrom())
	}
	token, err := tokenAt.read()
	if err != nil {
		return nil, err
	}
	return &Endpoint{Server: serverAt.server, Token: token}, nil
}

// read is the token of a source, from its file if it names one.
func (s *pairSource) read() (string, error) {
	if s.token != "" {
		return s.token, nil
	}
	token, err := ReadTokenFile(s.tokenFile)
	if err != nil {
		return "", fmt.Errorf("%s: %w", s.tokenFileName, err)
	}
	return token, nil
}

func mixed(server, token string) error {
	return fmt.Errorf("the server and the token come from different places: the server from %s, the token from %s; "+
		"set both in one place", server, token)
}

// ReadTokenFile reads a token from a file only its owner may read, trimmed:
// the file is opened once, and its mode and owner are those of the open
// file, a symlink followed. It is refused if the group or others may read
// it, if another user owns it, or if the token has a line break inside. On
// Windows the mode and owner are not checked: Go reports every file as
// mode 666 there, and the access to it is in its ACL.
func ReadTokenFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("the token file %s is not a regular file", path)
	}
	if err := checkOwnerOnly(path, info); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxTokenFile {
		return "", fmt.Errorf("the token file %s is longer than %d bytes", path, maxTokenFile)
	}
	token := strings.TrimSpace(string(data))
	switch {
	case token == "":
		return "", errors.New("the token file " + path + " is empty")
	case strings.ContainsAny(token, "\r\n"):
		return "", fmt.Errorf("the token file %s has more than one line; a token is one line", path)
	}
	return token, nil
}

// maxTokenFile is the longest token file read.
const maxTokenFile = 64 << 10

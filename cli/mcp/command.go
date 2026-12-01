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

package mcp

import (
	"context"
	"crypto/tls"
	_ "embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
)

// skillMarkdown is the skill that tells agents how to use the tools: its
// front matter names it and tells when to use it.
//
//go:embed SKILL.md
var skillMarkdown string

// skillName is the name of the skill, the directory it is installed in.
const skillName = "stratim-ci"

// Command runs the bridge to the MCP server of Stratim.
var Command = &cli.Command{
	Name:  "mcp",
	Usage: "serve the CI tools of Stratim to an agent over MCP (stdio)",
	Description: "Add it to an agent, e.g. `claude mcp add stratim -- woodpecker-cli mcp`. The server and token are " +
		"STRATIM_SERVER and STRATIM_TOKEN, else those of woodpecker-cli (flags, WOODPECKER_*, setup). The repo, branch " +
		"and commit of the working directory's checkout are what the tools take when not told.",
	Flags: []cli.Flag{
		&cli.BoolFlag{Name: "readonly", Usage: "offer no tool that changes anything", Sources: cli.EnvVars("STRATIM_MCP_READONLY")},
		&cli.StringFlag{Name: "repo", Usage: "the repo of the checkout, owner/name, instead of its remotes upstream and origin", Sources: cli.EnvVars("STRATIM_REPO")},
	},
	Action: run,
	Commands: []*cli.Command{{
		Name:  "skill",
		Usage: "print the skill that tells agents how to use the tools, or install it",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "install", Usage: "write it to .claude/skills/" + skillName + "/SKILL.md"},
			&cli.StringFlag{Name: "dir", Usage: "the directory of .claude, the working directory by default"},
		},
		Action: installSkill,
	}},
}

func run(ctx context.Context, c *cli.Command) error {
	// stdout is the agent's: every log goes to stderr
	log.Logger = log.Logger.Output(os.Stderr)
	// the server and the token come from one place, never one from here and
	// the other from there
	server, token := os.Getenv("STRATIM_SERVER"), os.Getenv("STRATIM_TOKEN")
	if server == "" || token == "" {
		server, token = c.String("server"), c.String("token")
	}
	if server == "" || token == "" {
		server, token = "", ""
		// the context of setup; none is fine: the tools tell how to set it up
		if conf, err := config.GetCurrentContext(ctx, c); err == nil {
			server, token = conf.ServerURL, conf.Token
		} else if conf, err := config.Get(ctx, c, c.String("config")); err == nil {
			server, token = conf.ServerURL, conf.Token
		}
	}
	b := &Bridge{Server: server, Token: token, ReadOnly: c.Bool("readonly"), Repo: c.String("repo"), Client: newClientTLS(c.Bool("skip-verify"))}
	return b.Run(ctx, os.Stdin, os.Stdout)
}

func installSkill(_ context.Context, c *cli.Command) error {
	if !c.Bool("install") {
		_, err := fmt.Fprint(os.Stdout, skillMarkdown)
		return err
	}
	dir := c.String("dir")
	if dir == "" {
		dir = "."
	}
	path := filepath.Join(dir, ".claude", "skills", skillName, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(skillMarkdown), 0o644); err != nil {
		return err
	}
	_, err := fmt.Fprintln(os.Stdout, "wrote", path)
	return err
}

const (
	// How long connecting to the server may take.
	connectTimeout = 5 * time.Second
	keepAlive      = 30 * time.Second
)

// newClientTLS is a client that connects within 5 s, and waits for answers
// as long as a call takes.
func newClientTLS(skipVerify bool) *http.Client {
	t, _ := http.DefaultTransport.(*http.Transport)
	t = t.Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: keepAlive}).DialContext
	t.TLSHandshakeTimeout = connectTimeout
	if skipVerify {
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // asked for with --skip-verify
	}
	// a redirect is not followed: the token is only for the server
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

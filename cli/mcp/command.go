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
	Description: "Add it to an agent, e.g. `claude mcp add stratim -- woodpecker-cli mcp`. The server and token come " +
		"from one place: --server with --token or --token-file, STRATIM_SERVER with STRATIM_TOKEN_FILE or STRATIM_TOKEN, " +
		"WOODPECKER_SERVER with WOODPECKER_TOKEN, or the setup context. The server is https unless it is on this machine. " +
		"The repo, branch and commit of the working directory's checkout are what the tools take when not told.",
	Flags:  bridgeFlags(),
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

// bridgeFlags are the flags of a bridge, of mcp and ci alike.
func bridgeFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "readonly", Usage: "offer no tool that changes anything", Sources: cli.EnvVars("STRATIM_MCP_READONLY")},
		&cli.StringFlag{Name: "repo", Usage: "the repo of the checkout, owner/name, instead of its remotes upstream and origin", Sources: cli.EnvVars("STRATIM_REPO")},
	}
}

// newBridge is the bridge the flags tell, with the server and the token
// from one place; when they cannot be found, its Problem tells why.
func newBridge(ctx context.Context, c *cli.Command) *Bridge {
	b := &Bridge{ReadOnly: c.Bool("readonly"), Repo: c.String("repo"), Transport: newTransport(c.Bool("skip-verify"))}
	if endpoint, err := config.Resolve(ctx, c); err != nil {
		b.Problem = err.Error()
	} else {
		b.Server, b.Token = endpoint.Server, endpoint.Token
	}
	return b
}

func run(ctx context.Context, c *cli.Command) error {
	// stdout is the agent's: every log goes to stderr
	log.Logger = log.Logger.Output(os.Stderr)
	// none is fine: the tools tell how to set them up, and why a pair was
	// refused
	return newBridge(ctx, c).Run(ctx, os.Stdin, os.Stdout)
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

// newTransport is a transport that connects within 5 s, and waits for
// answers as long as a call takes.
func newTransport(skipVerify bool) *http.Transport {
	t, _ := http.DefaultTransport.(*http.Transport)
	t = t.Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: keepAlive}).DialContext
	t.TLSHandshakeTimeout = connectTimeout
	if skipVerify {
		config.WarnSkipVerify(os.Stderr)
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // asked for with --skip-verify
	}
	return t
}

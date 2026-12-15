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
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
)

// toolPrefix is the start of every tool's name, which ci may leave out.
const toolPrefix = "ci_"

// CICommand calls the tools of the MCP server of Stratim from a shell, as an
// agent calls them through the bridge.
var CICommand = &cli.Command{
	Name:      "ci",
	Usage:     "call a CI tool of Stratim (ci_status, ci_wait, ci_log...) and print its answer",
	ArgsUsage: "[tool [name=value...]]",
	Description: "Without a tool, lists the tools the token may call and their arguments. A tool is named with or " +
		"without ci_, e.g. `woodpecker-cli ci status pr=53` or `woodpecker-cli ci ci_log step=9912 grep=FAIL`. " +
		"The repo, branch and commit of the working directory's checkout are what a tool takes when not told, " +
		"as for an agent. A wait (ci wait commit=<sha>) is called again until its verdict is final. The exit " +
		"status is 1 when the tool answers an error. The server and token come from the same places as for " +
		"woodpecker-cli mcp.",
	Flags: []cli.Flag{
		&cli.BoolFlag{Name: "readonly", Usage: "use the server that offers no tool that changes anything", Sources: cli.EnvVars("STRATIM_MCP_READONLY")},
		&cli.StringFlag{Name: "repo", Usage: "the repo of the checkout, owner/name, instead of its remotes upstream and origin", Sources: cli.EnvVars("STRATIM_REPO")},
		&cli.StringFlag{Name: "json", Usage: "the arguments as a JSON object; name=value pairs after the tool override them"},
	},
	Action: runCI,
}

func runCI(ctx context.Context, c *cli.Command) error {
	endpoint, err := config.Resolve(ctx, c)
	if err != nil {
		return err
	}
	b := &Bridge{
		Server: endpoint.Server, Token: endpoint.Token, ReadOnly: c.Bool("readonly"), Repo: c.String("repo"),
		Transport: newTransport(c.Bool("skip-verify")),
	}
	return ci(ctx, b, c.Args().Slice(), c.String("json"), os.Stdout, os.Stderr)
}

// ci lists the tools, or calls the one args name with the arguments after it
// and in raw, a JSON object, and prints its answer to out; the waits of a
// wait that is not final go to progress.
func ci(ctx context.Context, b *Bridge, args []string, raw string, out, progress io.Writer) error {
	tools, err := b.Tools(ctx)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		listTools(out, tools)
		return nil
	}
	name := args[0]
	if !strings.HasPrefix(name, toolPrefix) {
		name = toolPrefix + name
	}
	i := slices.IndexFunc(tools, func(t ToolInfo) bool { return t.Name == name })
	if i < 0 {
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			names = append(names, strings.TrimPrefix(t.Name, toolPrefix))
		}
		return fmt.Errorf("no tool %s the token may call; the tools: %s", args[0], strings.Join(names, ", "))
	}
	call, err := toolArgs(&tools[i], args[1:], raw)
	if err != nil {
		return err
	}
	for {
		res, err := b.CallTool(ctx, name, call)
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(res.Text, "\n")
		if name == verdict.WaitTool && !res.IsError && strings.HasPrefix(first, verdict.Wait) {
			_, _ = fmt.Fprintln(progress, first)
			continue
		}
		_, _ = fmt.Fprintln(out, res.Text)
		if res.IsError {
			return cli.Exit("", 1)
		}
		return nil
	}
}

// listTools prints each tool, without ci_, and its arguments.
func listTools(out io.Writer, tools []ToolInfo) {
	for _, t := range tools {
		_, _ = fmt.Fprintf(out, "%s — %s\n", strings.TrimPrefix(t.Name, toolPrefix), t.Description)
		names := make([]string, 0, len(t.InputSchema.Properties))
		for n := range t.InputSchema.Properties {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			p := t.InputSchema.Properties[n]
			req := ""
			if slices.Contains(t.InputSchema.Required, n) {
				req = ", required"
			}
			_, _ = fmt.Fprintf(out, "    %s=<%s%s> %s\n", n, p.Type, req, p.Description)
		}
	}
}

// toolArgs are the arguments of a call of the tool: raw, a JSON object, then
// each name=value, typed as the tool's schema has the argument.
func toolArgs(t *ToolInfo, pairs []string, raw string) (map[string]any, error) {
	args := make(map[string]any)
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			return nil, fmt.Errorf("--json: want a JSON object: %w", err)
		}
	}
	for _, pair := range pairs {
		n, v, ok := strings.Cut(pair, "=")
		if !ok || n == "" {
			return nil, fmt.Errorf("%s: want name=value", pair)
		}
		p, known := t.InputSchema.Properties[n]
		if !known {
			names := make([]string, 0, len(t.InputSchema.Properties))
			for k := range t.InputSchema.Properties {
				names = append(names, k)
			}
			sort.Strings(names)
			return nil, fmt.Errorf("%s takes no %s; it takes: %s", t.Name, n, strings.Join(names, ", "))
		}
		switch p.Type {
		case "integer":
			i, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s: want an integer, not %q", n, v)
			}
			args[n] = i
		case "boolean":
			bv, err := strconv.ParseBool(v)
			if err != nil {
				return nil, fmt.Errorf("%s: want true or false, not %q", n, v)
			}
			args[n] = bv
		default:
			args[n] = v
		}
	}
	return args, nil
}

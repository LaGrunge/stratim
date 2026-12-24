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
	"time"

	"github.com/urfave/cli/v3"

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
		"as for an agent. A wait (ci wait commit=<sha>) is called again until its verdict is final, --max-wait " +
		"at most. The answer goes to stdout, a tool's error to stderr. The exit status: 0 done (a wait: END " +
		"success, or MET of a step or a stall), 1 the tool or the server answered an error, 2 a wait ended otherwise (END failure, " +
		"killed..., MET failed, or NEVER), 3 a wait reached --max-wait. The server and token come from the same places as for " +
		"woodpecker-cli mcp.",
	Flags: append(bridgeFlags(),
		&cli.StringFlag{Name: "json", Usage: "the arguments as a JSON object; name=value pairs after the tool override them"},
		&cli.DurationFlag{Name: "max-wait", Usage: "how long a wait may take in all", Value: defaultMaxWait, Sources: cli.EnvVars("STRATIM_CI_MAX_WAIT")},
	),
	Action: runCI,
}

// The exit statuses of ci.
const (
	exitError    = 1
	exitFailed   = 2
	exitTimedOut = 3
)

// defaultMaxWait is how long a wait of ci takes at most unless told.
const defaultMaxWait = 2 * time.Hour

// quickWait is a call of a wait that answered WAIT sooner than this: the
// next waits a pause, so that a server that answers at once, as one that
// stops does, is not asked again at once.
const quickWait = 5 * time.Second

func runCI(ctx context.Context, c *cli.Command) error {
	b := newBridge(ctx, c)
	return CI(ctx, b, Call{Args: c.Args().Slice(), JSON: c.String("json"), MaxWait: c.Duration("max-wait")}, os.Stdout, os.Stderr)
}

// Call is what ci is asked: a tool and its name=value arguments, those in
// JSON, and how long a wait may take in all.
type Call struct {
	Args    []string
	JSON    string
	MaxWait time.Duration
}

// CI lists the tools, or calls the one the call names, and prints its
// answer to out; a tool's error, and the waits of a wait that is not final,
// go to errOut. A wait ends with the exit status of its verdict.
func CI(ctx context.Context, b *Bridge, call Call, out, errOut io.Writer) error {
	args := call.Args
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
	toolCall, err := toolArgs(&tools[i], args[1:], call.JSON)
	if err != nil {
		return err
	}
	if name != verdict.WaitTool {
		res, err := b.CallTool(ctx, name, toolCall)
		if err != nil {
			return err
		}
		return answer(res, out, errOut)
	}
	return wait(ctx, b, toolCall, call.MaxWait, out, errOut)
}

// answer prints the answer of a tool: to out, or of an error to errOut and
// exit status 1.
func answer(res *ToolResult, out, errOut io.Writer) error {
	if res.IsError {
		_, _ = fmt.Fprintln(errOut, res.Text)
		return cli.Exit("", exitError)
	}
	_, _ = fmt.Fprintln(out, res.Text)
	return nil
}

// wait calls ci_wait until its verdict is final, maxWait at most, and ends
// with the exit status of the verdict.
func wait(ctx context.Context, b *Bridge, args map[string]any, maxWait time.Duration, out, errOut io.Writer) error {
	if maxWait <= 0 {
		maxWait = defaultMaxWait
	}
	deadline := time.Now().Add(maxWait)
	pause := retryFirst
	for {
		started := time.Now()
		res, err := b.CallTool(ctx, verdict.WaitTool, args)
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(res.Text, "\n")
		if res.IsError || !verdict.IsWait(first) {
			if err := answer(res, out, errOut); err != nil {
				return err
			}
			return waitExit(first)
		}
		_, _ = fmt.Fprintln(errOut, first)
		if !time.Now().Before(deadline) {
			_, _ = fmt.Fprintf(errOut, "the wait took --max-wait %s and did not end\n", maxWait)
			return cli.Exit("", exitTimedOut)
		}
		if time.Since(started) < quickWait {
			if !sleep(ctx, min(pause, time.Until(deadline))) {
				return ctx.Err()
			}
			pause = min(retryGrowth*pause, retryMax)
		} else {
			pause = retryFirst
		}
	}
}

// waitExit is the exit of a wait by its final verdict: none for END
// success and a MET other than of failed, exitFailed for the others.
func waitExit(line string) error {
	word, rest, _ := strings.Cut(line, " ")
	what, _, _ := strings.Cut(rest, " ")
	if word == verdict.Met && what != "failed" || word == verdict.End && what == "success" {
		return nil
	}
	return cli.Exit("", exitFailed)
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
		if v == "" {
			// an empty value is a command substitution that failed, more
			// likely than an argument meant to be empty
			return nil, fmt.Errorf("%s: no value; leave the argument out instead", n)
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
		case "object":
			o := make(map[string]any)
			if err := json.Unmarshal([]byte(v), &o); err != nil {
				return nil, fmt.Errorf("%s: want a JSON object, not %q", n, v)
			}
			args[n] = o
		default:
			args[n] = v
		}
	}
	return args, nil
}

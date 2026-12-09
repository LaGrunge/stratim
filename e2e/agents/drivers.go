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

//go:build test

package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/cli/pipeline/watch"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
)

// SyncBuffer is one file that stdout and stderr are written to, as 2>&1.
type SyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Verdict is the final verdict an agent read, and when.
type Verdict struct {
	Line string
	At   time.Time
	// Code is the exit code of pipeline watch.
	Code int
	// Out is all the watch wrote, or the last answer of ci_wait.
	Out string
	// Finals are the final verdicts read before, none if right; Waits the
	// WAIT verdicts.
	Finals, Waits []string
	// Err is why the agent read no verdict.
	Err error
}

// Watch waits as an agent with a shell does: woodpecker-cli pipeline watch
// --commit, in-process, stdout and stderr to out. The exit code and the
// error writer of the command are globals of the process: they are set
// while it runs, so one Watch runs at a time.
func Watch(ctx context.Context, server, token, repo, commit, timeout string, out *SyncBuffer) Verdict {
	code := -1
	exiter, errWriter := cli.OsExiter, cli.ErrWriter
	cli.OsExiter, cli.ErrWriter = func(c int) { code = c }, out
	defer func() { cli.OsExiter, cli.ErrWriter = exiter, errWriter }()
	app := &cli.Command{
		// no common.Before: its logger setup would race with the server's
		// logs; the watch loads the server and the token itself
		Name: "woodpecker-cli", Flags: common.GlobalFlags,
		Commands: []*cli.Command{watch.Command}, Writer: out, ErrWriter: out,
	}
	err := app.Run(ctx, []string{
		"woodpecker-cli", "--server", server, "--token", token,
		"watch", "--commit", commit, "--timeout", timeout, repo,
	})
	if code == -1 && err == nil {
		code = 0
	}
	got := out.String()
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	v := Verdict{Line: lines[len(lines)-1], At: time.Now(), Code: code, Out: got}
	for _, l := range lines[:len(lines)-1] {
		if verdict.Final(l) {
			v.Finals = append(v.Finals, l)
		}
	}
	return v
}

// WaitMCP waits as an agent with only the MCP tools does: ci_wait of the
// commit with a window of windowS seconds, called again while the first
// word of the answer is WAIT, at most calls times.
func WaitMCP(s *Session, commit string, windowS, calls int) Verdict {
	var v Verdict
	for range calls {
		text, isError, err := s.Tool(verdict.WaitTool, map[string]any{"commit": commit, "timeout_s": windowS})
		switch {
		case err != nil:
			v.Err = err
			return v
		case isError:
			v.Err, v.Out = errors.New("a tool error"), text
			return v
		}
		first, _, _ := strings.Cut(text, "\n")
		if verdict.Final(first) {
			v.Line, v.At, v.Out = first, time.Now(), text
			return v
		}
		if !strings.HasPrefix(first, verdict.Wait+" ") {
			v.Err, v.Out = errors.New("neither a final verdict nor WAIT"), text
			return v
		}
		v.Waits = append(v.Waits, first)
	}
	v.Err = fmt.Errorf("the wait did not end in %d calls", calls)
	return v
}

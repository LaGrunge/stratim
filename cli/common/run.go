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

package common

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
)

// FailureTeller tells a failure of a command its own way and returns the
// error to end with, a cli.ExitCoder with the exit code.
type FailureTeller func(c *cli.Command, err error) error

// failureTellerKey is the key of the Metadata of a command that tells its
// own failures; OwnFailures sets it.
const failureTellerKey = "stratim.failureTeller"

// preparedKey is the key of the Metadata of a command whose action Prepare
// wrapped.
const preparedKey = "stratim.prepared"

// OwnFailures marks the command as one that tells its own failures with
// tell, also the ones before its action runs: of the logger, of the server
// and the token, and of the usage of the command line. It returns the
// command.
func OwnFailures(cmd *cli.Command, tell FailureTeller) *cli.Command {
	if cmd.Metadata == nil {
		cmd.Metadata = make(map[string]any)
	}
	cmd.Metadata[failureTellerKey] = tell
	return cmd
}

// FailureOwner is the teller of the failures of the command, or of the
// nearest command above it that tells its own; nil if none does.
func FailureOwner(cmd *cli.Command) FailureTeller {
	for _, c := range cmd.Lineage() {
		if tell, ok := c.Metadata[failureTellerKey].(FailureTeller); ok {
			return tell
		}
	}
	return nil
}

// MarkLoadsItself is config.MarkLoadsItself, for the commands defined
// outside cli/.
func MarkLoadsItself(cmd *cli.Command) *cli.Command {
	return config.MarkLoadsItself(cmd)
}

// Prepare makes every command under root, as it runs, set up the logger
// and load the server and the token first, unless it loads them itself
// (config.MarkLoadsItself). A failure of that goes to the command's
// FailureOwner, if any.
func Prepare(root *cli.Command) {
	_ = root.Walk(func(cmd *cli.Command) error {
		if cmd.Action == nil {
			return nil
		}
		if _, done := cmd.Metadata[preparedKey]; done {
			return nil
		}
		action := cmd.Action
		cmd.Action = func(ctx context.Context, c *cli.Command) error {
			if err := prepare(ctx, c); err != nil {
				if tell := FailureOwner(c); tell != nil {
					return tell(c, err)
				}
				return err
			}
			return action(ctx, c)
		}
		if cmd.Metadata == nil {
			cmd.Metadata = make(map[string]any)
		}
		cmd.Metadata[preparedKey] = true
		return nil
	})
}

// prepare sets up the logger and, unless the command loads them itself,
// loads the server and the token.
func prepare(ctx context.Context, c *cli.Command) error {
	if err := setupGlobalLogger(ctx, c); err != nil {
		return err
	}
	if config.LoadsItself(c) {
		return nil
	}
	return config.Load(ctx, c)
}

// Run runs the app with the arguments, as main does, and returns the exit
// code. An error the app ends with is written to its ErrWriter, or logged.
// One that came before any command ran, such as a wrong flag of the root
// command, goes to the FailureOwner of the command the arguments name.
func Run(ctx context.Context, app *cli.Command, args []string) int {
	// the exit code is returned, not exited with
	app.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	err := app.Run(ctx, args)
	if err == nil {
		return 0
	}
	if _, ok := errors.AsType[cli.ExitCoder](err); !ok {
		cmd := named(app, args)
		if tell := FailureOwner(cmd); tell != nil {
			err = tell(cmd, err)
		}
	}
	if exitErr, ok := errors.AsType[cli.ExitCoder](err); ok {
		if msg := err.Error(); msg != "" {
			fmt.Fprintln(app.ErrWriter, msg)
		}
		return exitErr.ExitCode()
	}
	log.Error().Err(err).Msg("error running cli")
	return 1
}

// named is the command the arguments name: the deepest one whose name, and
// the names of the commands above it, are words of the arguments in order.
// It is used only for a failure that came before urfave/cli found the
// command.
func named(root *cli.Command, args []string) *cli.Command {
	cmd := root
	for _, arg := range args[min(1, len(args)):] {
		if sub := cmd.Command(arg); sub != nil {
			cmd = sub
		}
	}
	return cmd
}

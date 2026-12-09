// Copyright 2024 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
	"go.woodpecker-ci.org/woodpecker/v3/cli/setup/ui"
)

// Command exports the setup command.
var Command = config.MarkLoadsItself(&cli.Command{
	Name:      "setup",
	Usage:     "setup the woodpecker-cli for the first time",
	ArgsUsage: "[server]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "server",
			Usage: "URL of the woodpecker server",
		},
		&cli.StringFlag{
			Name:  "token",
			Usage: "token to authenticate with the woodpecker server",
		},
		&cli.StringFlag{
			Name:    "context",
			Aliases: []string{"ctx"},
			Usage:   "name for the context (defaults to 'default')",
		},
	},
	Action: setup,
})

func setup(ctx context.Context, c *cli.Command) error {
	// the server and the token are checked before anything is asked
	endpoint, err := config.ResolveSetup(c)
	if err != nil {
		return err
	}

	contextName := c.String("context")
	if contextName == "" {
		contextName = "default"
	}

	// Check if context already exists
	contexts, err := config.LoadContexts()
	if err != nil {
		return err
	}

	if existingCtx, exists := contexts.Contexts[contextName]; exists {
		setupAgain, err := ui.Confirm(fmt.Sprintf("Context '%s' already exists (server: %s). Do you want to reconfigure it?", contextName, existingCtx.ServerURL))
		if err != nil {
			return err
		}

		if !setupAgain {
			log.Info().Msg("configuration skipped")
			return nil
		}
	}

	serverURL, err := serverOf(endpoint.Server, func() (string, error) {
		return ui.Ask("Enter the URL of the woodpecker server", "https://ci.woodpecker-ci.org", true)
	})
	if err != nil {
		return err
	}
	// a token not given comes from the web UI of the server
	token := endpoint.Token
	if token == "" {
		token, err = receiveTokenFromUI(ctx, serverURL)
		if err != nil {
			return err
		}

		if token == "" {
			return errors.New("no token received from the UI")
		}
	}

	// Save as context
	err = config.AddOrUpdateContext(c, contextName, serverURL, token, "info", true)
	if err != nil {
		return err
	}

	log.Info().Msgf("Context '%s' has been successfully created and set as current", contextName)

	return nil
}

// serverOf is the server setup saves: the one given (config.ResolveSetup),
// else asked for; https unless it says otherwise, and refused as
// config.CheckServer refuses it, before any token is sent to it.
func serverOf(server string, ask func() (string, error)) (string, error) {
	if server == "" {
		var err error
		if server, err = ask(); err != nil {
			return "", err
		}
		if server == "" {
			return "", errors.New("server URL cannot be empty")
		}
	}
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	if err := config.CheckServer(server); err != nil {
		return "", err
	}
	return server, nil
}

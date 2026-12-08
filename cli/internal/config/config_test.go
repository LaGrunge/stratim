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

package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestConfigMerge(t *testing.T) {
	config := &Config{
		ServerURL: "http://localhost:8080",
		Token:     "1234567890",
		LogLevel:  "debug",
	}

	configFromFile := &Config{
		ServerURL: "https://ci.woodpecker-ci.org",
		Token:     "",
		LogLevel:  "info",
	}

	config.MergeIfNotSet(configFromFile)

	assert.Equal(t, config.ServerURL, "http://localhost:8080")
	assert.Equal(t, config.Token, "1234567890")
	assert.Equal(t, config.LogLevel, "debug")
}

// TestLoadLeavesCommand: Load leaves a command that loads the server and
// the token itself to the command, and fails before any other.
func TestLoadLeavesCommand(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{ServerEnv, TokenEnv, TokenFileEnv, "WOODPECKER_SERVER", "WOODPECKER_TOKEN"} {
		t.Setenv(name, "")
	}
	var loadErr error
	ran := ""
	app := &cli.Command{
		Name: "woodpecker-cli",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "server"}, &cli.StringFlag{Name: "token"}, &cli.StringFlag{Name: "token-file"},
			&cli.StringFlag{Name: "config"}, &cli.StringFlag{Name: "log-level"},
		},
		Before: func(ctx context.Context, c *cli.Command) (context.Context, error) { return ctx, Load(ctx, c) },
		Commands: []*cli.Command{{Name: "pipeline", Commands: []*cli.Command{
			{Name: "show", Action: func(context.Context, *cli.Command) error { ran = "show"; return nil }},
			{
				Name: "watch", Metadata: map[string]any{LoadsItself: true},
				Action: func(ctx context.Context, c *cli.Command) error {
					ran, loadErr = "watch", LoadNow(ctx, c)
					return nil
				},
			},
		}}},
	}
	require.NoError(t, app.Run(t.Context(), []string{"woodpecker-cli", "pipeline", "watch", "owner/name"}))
	assert.Equal(t, "watch", ran, "the command runs and loads itself")
	assert.EqualError(t, loadErr, "woodpecker-cli is not configured")

	ran = ""
	err := app.Run(t.Context(), []string{"woodpecker-cli", "pipeline", "show", "owner/name"})
	assert.EqualError(t, err, "woodpecker-cli is not configured", "any other command fails before it runs")
	assert.Empty(t, ran)
}

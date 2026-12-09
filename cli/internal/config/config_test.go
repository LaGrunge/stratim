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

// TestMarkLoadsItself: a command marked loads the server and the token
// itself, and so do the commands under it; no other does.
func TestMarkLoadsItself(t *testing.T) {
	sub := &cli.Command{Name: "use", Action: func(context.Context, *cli.Command) error { return nil }}
	marked := MarkLoadsItself(&cli.Command{Name: "context", Commands: []*cli.Command{sub}})
	other := &cli.Command{Name: "show", Metadata: map[string]any{"stratim.loadsConfigItself": true}, Action: func(context.Context, *cli.Command) error { return nil }}
	app := &cli.Command{Name: "woodpecker-cli", Commands: []*cli.Command{marked, other}}

	ran := make(map[string]bool)
	for _, cmd := range []*cli.Command{sub, other} {
		cmd.Action = func(_ context.Context, c *cli.Command) error {
			ran[c.Name] = LoadsItself(c)
			return nil
		}
	}
	require.NoError(t, app.Run(t.Context(), []string{"woodpecker-cli", "context", "use"}))
	require.NoError(t, app.Run(t.Context(), []string{"woodpecker-cli", "show"}))
	assert.Equal(t, map[string]bool{"use": true, "show": false}, ran, "a value set by hand is no mark")
	assert.True(t, LoadsItself(marked))
	assert.False(t, LoadsItself(app))
}

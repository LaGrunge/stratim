// Copyright 2026 Woodpecker Authors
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

package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
)

func TestNewAppHasDecodeBase64Command(t *testing.T) {
	for _, command := range newApp().Commands {
		if command.Name == "decode-base64" {
			assert.True(t, command.Hidden)
			return
		}
	}

	t.Fatal("decode-base64 command not found")
}

func TestNewAppRunsDecodeBase64WithoutConfig(t *testing.T) {
	if os.Getenv("WOODPECKER_DECODE_BASE64_HELPER") == "1" {
		err := newApp().Run(t.Context(), []string{"woodpecker-cli", "decode-base64", "KyBlY2hvIGhpCg=="})
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNewAppRunsDecodeBase64WithoutConfig$")
	command.Env = append(
		os.Environ(),
		"WOODPECKER_DECODE_BASE64_HELPER=1",
		"WOODPECKER_DISABLE_UPDATE_CHECK=true",
		"XDG_CONFIG_HOME="+t.TempDir(),
	)
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	assert.Equal(t, "+ echo hi\n", string(output))
}

// runApp runs the app as main builds it, with no configuration, stdout and
// stderr written to one buffer as 2>&1 does; the global logger writes there
// too. It returns the exit code and the output.
func runApp(t *testing.T, args ...string) (int, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{
		"STRATIM_SERVER", "STRATIM_TOKEN", "STRATIM_TOKEN_FILE", "WOODPECKER_SERVER", "WOODPECKER_TOKEN",
		"WOODPECKER_CONFIG", "WOODPECKER_LOG_LEVEL", "WOODPECKER_LOG_FILE",
	} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	logger, level := log.Logger, zerolog.GlobalLevel()
	t.Cleanup(func() {
		log.Logger = logger
		zerolog.SetGlobalLevel(level)
	})
	var both bytes.Buffer
	app := newApp()
	app.Writer, app.ErrWriter = &both, &both
	code := common.Run(t.Context(), app, append([]string{"woodpecker-cli"}, args...))
	return code, both.String()
}

// lastLine is the last line of the output.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[len(lines)-1]
}

// TestWatchOwnsItsFailures: pipeline watch ends a failure before it runs,
// of the configuration, the logger or a flag of the root, with the error and
// then the verdict ERROR as the last line, code 3; another command keeps
// exit 1 and no verdict.
func TestWatchOwnsItsFailures(t *testing.T) {
	const errorVerdict = "ERROR the watch could not run — see the error"
	for _, tc := range []struct {
		name    string
		args    []string
		message string
	}{
		{"no config", []string{"pipeline", "watch", "--commit", "abcd", "owner/name"}, "woodpecker-cli is not configured"},
		{"log level", []string{"--log-level", "bogus", "pipeline", "watch", "--commit", "abcd", "owner/name"}, "unknown logging level: bogus"},
		{"root flag", []string{"--bogus", "pipeline", "watch", "--commit", "abcd", "owner/name"}, "flag provided but not defined: -bogus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runApp(t, tc.args...)
			assert.Equal(t, 3, code, out)
			assert.Equal(t, errorVerdict, lastLine(out), out)
			assert.Equal(t, 1, strings.Count(out, errorVerdict), out)
			assert.Contains(t, out, tc.message)
		})
	}

	code, out := runApp(t, "pipeline", "show", "owner/name", "1")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "woodpecker-cli is not configured")
	assert.NotContains(t, out, "ERROR the watch")
}

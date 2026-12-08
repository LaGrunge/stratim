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
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/adrg/xdg"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"github.com/zalando/go-keyring"
)

type Config struct {
	ServerURL string `json:"server_url"`
	Token     string `json:"-"`
	LogLevel  string `json:"log_level"`
}

func (c *Config) MergeIfNotSet(c2 *Config) {
	if c.ServerURL == "" {
		c.ServerURL = c2.ServerURL
	}
	if c.Token == "" {
		c.Token = c2.Token
	}
	if c.LogLevel == "" {
		c.LogLevel = c2.LogLevel
	}
}

var skipSetupForCommands = []string{"setup", "help", "h", "version", "update", "lint", "exec", "decode-base64", "completion", "", "context", "ctx", "mcp"}

// LoadsItself is the key of the Metadata of a command that loads the server
// and the token itself, with LoadNow, to tell a failure its own way: Load
// leaves it to the command.
const LoadsItself = "stratim.loadsConfigItself"

// Load sets the server and the token of the command line before a command
// runs, unless the command needs none or loads them itself.
func Load(ctx context.Context, c *cli.Command) error {
	if firstArg := c.Args().First(); slices.Contains(skipSetupForCommands, firstArg) {
		return nil
	}
	if loadsItself, _ := invoked(c).Metadata[LoadsItself].(bool); loadsItself {
		return nil
	}
	return LoadNow(ctx, c.Root())
}

// invoked is the command the arguments of the root command name, as far as
// they name subcommands.
func invoked(root *cli.Command) *cli.Command {
	cmd := root
	for _, arg := range root.Args().Slice() {
		sub := cmd.Command(arg)
		if sub == nil {
			break
		}
		cmd = sub
	}
	return cmd
}

// LoadNow sets the server and the token of the command line, for a command
// that loads them itself.
func LoadNow(ctx context.Context, c *cli.Command) error {
	c = c.Root()
	endpoint, err := Resolve(ctx, c)
	if err != nil {
		return err
	}
	if endpoint.Server == "" || endpoint.Token == "" {
		log.Info().Msg("woodpecker-cli is not set up, run `woodpecker-cli setup` to create a context")
		return errors.New("woodpecker-cli is not configured")
	}
	if err := c.Set("server", endpoint.Server); err != nil {
		return err
	}
	if err := c.Set("token", endpoint.Token); err != nil {
		return err
	}
	if !c.IsSet("log-level") && endpoint.LogLevel != "" {
		if err := c.Set("log-level", endpoint.LogLevel); err != nil {
			return err
		}
	}
	log.Debug().Str("server", endpoint.Server).Msg("loaded the server and the token")
	return nil
}

func getConfigPath(configPath string) (string, error) {
	if configPath != "" {
		return configPath, nil
	}

	configPath, err := xdg.ConfigFile("woodpecker/config.json")
	if err != nil {
		return "", err
	}

	return configPath, nil
}

func Get(_ context.Context, c *cli.Command, _configPath string) (*Config, error) {
	conf := &Config{
		LogLevel:  c.String("log-level"),
		Token:     c.String("token"),
		ServerURL: c.String("server"),
	}

	configPath, err := getConfigPath(_configPath)
	if err != nil {
		return nil, err
	}

	log.Debug().Str("configPath", configPath).Msg("checking for config file")

	content, err := os.ReadFile(configPath)
	switch {
	case err != nil && !os.IsNotExist(err):
		log.Debug().Err(err).Msg("failed to read the config file")
		return nil, err

	case err != nil && os.IsNotExist(err):
		log.Debug().Msg("config file does not exist")

	default:
		configFromFile := &Config{}
		err = json.Unmarshal(content, configFromFile)
		if err != nil {
			return nil, err
		}
		conf.MergeIfNotSet(configFromFile)
		log.Debug().Msg("loaded config from file")
	}

	// if server or token are explicitly set, use them
	if c.IsSet("server") || c.IsSet("token") {
		return conf, nil
	}

	// load token from keyring
	service := c.Root().Name
	secret, err := keyring.Get(service, conf.ServerURL)
	if errors.Is(err, keyring.ErrUnsupportedPlatform) {
		log.Warn().Msg("keyring is not supported on this platform")
		return conf, nil
	}
	if errors.Is(err, keyring.ErrNotFound) {
		log.Warn().Msg("token not found in keyring")
		return conf, nil
	}
	conf.Token = secret

	return conf, nil
}

func Save(_ context.Context, c *cli.Command, _configPath string, conf *Config) error {
	config, err := json.Marshal(conf)
	if err != nil {
		return err
	}

	configPath, err := getConfigPath(_configPath)
	if err != nil {
		return err
	}

	// save token to keyring
	service := c.Root().Name
	err = keyring.Set(service, conf.ServerURL, conf.Token)
	if err != nil {
		return err
	}

	err = os.WriteFile(configPath, config, 0o600)
	if err != nil {
		return err
	}

	return nil
}

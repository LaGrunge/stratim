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

// loadsItselfKey is the key of the Metadata of a command that loads the
// server and the token itself, if it needs them; MarkLoadsItself sets it.
const loadsItselfKey = "stratim.loadsConfigItself"

// loadsItself is the value of loadsItselfKey.
type loadsItself struct{}

// MarkLoadsItself marks the command, and the commands under it, as ones
// that load the server and the token themselves, if they need them: they
// are not loaded before they run. It returns the command.
func MarkLoadsItself(cmd *cli.Command) *cli.Command {
	if cmd.Metadata == nil {
		cmd.Metadata = make(map[string]any)
	}
	cmd.Metadata[loadsItselfKey] = loadsItself{}
	return cmd
}

// LoadsItself tells whether the command, or a command above it, is marked
// by MarkLoadsItself.
func LoadsItself(cmd *cli.Command) bool {
	for _, c := range cmd.Lineage() {
		if _, ok := c.Metadata[loadsItselfKey].(loadsItself); ok {
			return true
		}
	}
	return false
}

// Load sets the server and the token of the command line.
func Load(ctx context.Context, c *cli.Command) error {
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

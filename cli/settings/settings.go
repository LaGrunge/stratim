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

// Package settings has the commands that show and change the settings of a repo,
// an organization or the server.
package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// inherit is the value that has a setting inherited again.
const inherit = "inherit"

var (
	errNoTarget   = errors.New("tell which one, by its id or name")
	errNoSettings = errors.New("give the settings to change as <setting>=<value>, with the value " + inherit + " to inherit one again")
	errNoArgs     = errors.New("no argument is taken")
)

// target is whose settings the commands are of.
type target struct {
	// name is what the usage calls its argument, empty when it has none
	name  string
	find  func(woodpecker.Client, string) (int64, error)
	get   func(woodpecker.Client, int64) (*woodpecker.SettingsView, error)
	patch func(woodpecker.Client, int64, woodpecker.SettingsPatch) (*woodpecker.SettingsView, error)
}

// RepoCommand is the settings command of repos.
func RepoCommand() *cli.Command {
	return command("the settings of a repository", target{
		name: "<repo-id|repo-full-name>", find: internal.ParseRepo,
		get:   woodpecker.Client.RepoSettings,
		patch: woodpecker.Client.RepoSettingsPatch,
	})
}

// OrgCommand is the settings command of organizations.
func OrgCommand() *cli.Command {
	return command("the settings of an organization, for its repositories that do not set them", target{
		name: "<org-id|org-name>", find: findOrg,
		get:   woodpecker.Client.OrgSettings,
		patch: woodpecker.Client.OrgSettingsPatch,
	})
}

// ServerCommand is the settings command of the server.
func ServerCommand() *cli.Command {
	return command("the settings of the server, for the repositories whose organization does not set them either", target{
		get: func(c woodpecker.Client, _ int64) (*woodpecker.SettingsView, error) { return c.ServerSettings() },
		patch: func(c woodpecker.Client, _ int64, in woodpecker.SettingsPatch) (*woodpecker.SettingsView, error) {
			return c.ServerSettingsPatch(in)
		},
	})
}

func command(usage string, t target) *cli.Command {
	return &cli.Command{
		Name:  "settings",
		Usage: "show and change " + usage,
		Commands: []*cli.Command{
			{
				Name:      "get",
				Usage:     "show the settings that hold, and where each comes from",
				ArgsUsage: t.name,
				Action:    withClient(t.runGet),
			},
			{
				Name:      "set",
				Usage:     "change settings; the value " + inherit + " has one inherited again",
				ArgsUsage: strings.TrimSpace(t.name + " <setting>=<value>..."),
				Action:    withClient(t.runSet),
			},
		},
	}
}

func withClient(run func(io.Writer, woodpecker.Client, []string) error) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		client, err := internal.NewClient(ctx, c)
		if err != nil {
			return err
		}
		return run(c.Root().Writer, client, c.Args().Slice())
	}
}

// of finds whose settings the arguments are of, and gives the other arguments.
func (t *target) of(client woodpecker.Client, args []string) (int64, []string, error) {
	if t.name == "" {
		return 0, args, nil
	}
	if len(args) == 0 || args[0] == "" || strings.Contains(args[0], "=") {
		return 0, nil, errNoTarget
	}
	id, err := t.find(client, args[0])
	return id, args[1:], err
}

func (t *target) runGet(w io.Writer, client woodpecker.Client, args []string) error {
	id, rest, err := t.of(client, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("%q: %w", rest[0], errNoArgs)
	}
	settings, err := t.get(client, id)
	if err != nil {
		return err
	}
	return show(w, settings)
}

func (t *target) runSet(w io.Writer, client woodpecker.Client, args []string) error {
	id, rest, err := t.of(client, args)
	if err != nil {
		return err
	}
	patch, err := parsePatch(rest)
	if err != nil {
		return err
	}
	settings, err := t.patch(client, id, patch)
	if err != nil {
		return err
	}
	return show(w, settings)
}

// parsePatch reads <setting>=<value> of each argument. What settings there are,
// and their values, is for the server to tell.
func parsePatch(args []string) (woodpecker.SettingsPatch, error) {
	if len(args) == 0 {
		return nil, errNoSettings
	}
	patch := make(woodpecker.SettingsPatch, len(args))
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("%q: %w", arg, errNoSettings)
		}
		if _, twice := patch[key]; twice {
			return nil, fmt.Errorf("%s is given twice", key)
		}
		if patch[key] = value; value == inherit {
			patch[key] = nil
		}
	}
	return patch, nil
}

func show(w io.Writer, settings *woodpecker.SettingsView) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) //nolint:mnd
	fmt.Fprintln(table, "SETTING\tVALUE\tFROM")
	v := settings.Settings.ReviewBeforeMerge
	fmt.Fprintf(table, "%s\t%s\t%s\n", woodpecker.SettingReviewBeforeMerge, v.Value, v.From)
	return table.Flush()
}

func findOrg(client woodpecker.Client, idOrName string) (int64, error) {
	if id, err := strconv.ParseInt(idOrName, 10, 64); err == nil {
		return id, nil
	}
	org, err := client.OrgLookup(idOrName)
	if err != nil {
		return 0, err
	}
	return org.ID, nil
}

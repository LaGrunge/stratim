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

// Package settings has the commands that show and change the settings of a repo
// or an organization.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// inherit is the value that has a setting inherited again.
const inherit = "inherit"

const (
	flagDryRun    = "dry-run"
	flagIfVersion = "if-version"
)

var (
	errNoTarget   = errors.New("tell which one, by its id or name")
	errNoSettings = errors.New("give the settings to change as <setting>=<value>, or <setting>:=<json>, with the value " + inherit + " to inherit one again")
	errValues     = errors.New("a list is given as <setting>:='[\"a\"]', and <setting>=" + inherit + " has one inherited again")
	errNoArgs     = errors.New("no argument is taken")
	errStale      = errors.New("somebody changed the settings meanwhile, and nothing was written")
)

// target is whose settings the commands are of.
type target struct {
	// name is what the usage calls its argument
	name string
	// what it is in words
	what  string
	find  func(woodpecker.Client, string) (int64, error)
	get   func(woodpecker.Client, int64) (*woodpecker.SettingsView, error)
	patch func(woodpecker.Client, int64, woodpecker.SettingsChange) (*woodpecker.SettingsChanged, error)
}

// RepoCommand is the settings command of repos.
func RepoCommand() *cli.Command {
	return command("the settings of a repository", target{
		name: "<repo-id|repo-full-name>", what: "repository", find: internal.ParseRepo,
		get:   woodpecker.Client.RepoSettings,
		patch: woodpecker.Client.RepoSettingsPatch,
	})
}

// OrgCommand is the settings command of organizations.
func OrgCommand() *cli.Command {
	return command("the settings of an organization, for its repositories that do not set them", target{
		name: "<org-id|org-name>", what: "organization", find: findOrg,
		get:   woodpecker.Client.OrgSettings,
		patch: woodpecker.Client.OrgSettingsPatch,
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
				Action: withClient(func(_ *cli.Command, w io.Writer, client woodpecker.Client, args []string) error {
					return t.runGet(w, client, args)
				}),
			},
			{
				Name:      "set",
				Usage:     "change settings, by a word or, with :=, by JSON; the value " + inherit + " has one inherited again",
				ArgsUsage: t.name + " <setting>=<value>...",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: flagDryRun, Usage: "tell what would change, and write nothing"},
					&cli.StringFlag{Name: flagIfVersion, Usage: "change them only if they are still of this version, as get tells it"},
				},
				Action: withClient(func(c *cli.Command, w io.Writer, client woodpecker.Client, args []string) error {
					return t.runSet(w, client, args, woodpecker.SettingsChange{Version: c.String(flagIfVersion), DryRun: c.Bool(flagDryRun)})
				}),
			},
		},
	}
}

func withClient(run func(*cli.Command, io.Writer, woodpecker.Client, []string) error) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		client, err := internal.NewClient(ctx, c)
		if err != nil {
			return err
		}
		return run(c, c.Root().Writer, client, c.Args().Slice())
	}
}

// of finds whose settings the arguments are of, and gives the other arguments.
func (t *target) of(client woodpecker.Client, args []string) (int64, []string, error) {
	if len(args) == 0 || args[0] == "" || strings.Contains(args[0], "=") {
		return 0, nil, errNoTarget
	}
	id, err := t.find(client, args[0])
	return id, args[1:], t.explained(err, args[0])
}

// explained is an answer of the server in the words of who asked.
func (t *target) explained(err error, asked string) error {
	refused, ok := errors.AsType[*woodpecker.ClientError](err)
	switch {
	case ok && refused.StatusCode == http.StatusNotFound:
		return fmt.Errorf("there is no %s %q, or you may not see it", t.what, asked)
	case ok && refused.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("%w\n%w", err, errValues)
	}
	return err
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
		return t.explained(err, args[0])
	}
	return show(w, settings)
}

// runSet makes the change of the settings the arguments tell, and shows what became of
// it.
func (t *target) runSet(w io.Writer, client woodpecker.Client, args []string, change woodpecker.SettingsChange) error {
	id, rest, err := t.of(client, args)
	if err != nil {
		return err
	}
	if change.Settings, err = parsePatch(rest); err != nil {
		return err
	}
	changed, err := t.patch(client, id, change)
	if refused, ok := errors.AsType[*woodpecker.ClientError](err); ok && refused.Settings != nil {
		return stale(w, refused.Settings, change.Settings)
	}
	if err != nil {
		return t.explained(err, args[0])
	}
	return showChanged(w, changed)
}

// parsePatch reads <setting>=<value> of each argument, no value being the empty text, or
// <setting>:=<json>. What settings there are,
// and their values, is for the server to tell.
func parsePatch(args []string) (woodpecker.SettingsPatch, error) {
	if len(args) == 0 {
		return nil, errNoSettings
	}
	patch := make(woodpecker.SettingsPatch, len(args))
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("%q: %w", arg, errNoSettings)
		}
		key, isJSON := strings.CutSuffix(key, ":")
		if key == "" {
			return nil, fmt.Errorf("%q: %w", arg, errNoSettings)
		}
		if _, twice := patch[key]; twice {
			return nil, fmt.Errorf("%s is given twice", key)
		}
		switch {
		case isJSON && !json.Valid([]byte(value)):
			return nil, fmt.Errorf("%s: not valid JSON: %s", key, value)
		case isJSON:
			patch[key] = json.RawMessage(value)
		case value == inherit:
			patch[key] = nil
		default:
			patch[key] = typed(value)
		}
	}
	return patch, nil
}

// typed is what a word is meant as: true, false, a whole number or a text. A text that
// looks like one of the others is given as JSON.
func typed(value string) any {
	if value == "true" || value == "false" {
		return value == "true"
	}
	if n, err := strconv.ParseInt(value, 10, 64); err == nil && strconv.FormatInt(n, 10) == value {
		return n
	}
	return value
}

// show lists the settings as the server told them, those this client does not know too,
// and their version if it did.
func show(w io.Writer, settings *woodpecker.SettingsView) error {
	table := newTable(w)
	fmt.Fprintln(table, "SETTING\tVALUE\tFROM")
	row := func(name string, v woodpecker.SettingValue) {
		fmt.Fprintf(table, "%s\t%s\t%s\n", name, word(v.Value), strings.TrimSpace(v.From+" "+v.FromName))
	}
	for _, key := range slices.Sorted(maps.Keys(settings.Settings)) {
		v := settings.Settings[key]
		if v.Value != nil || v.From != "" {
			row(key, v)
		}
		for _, entry := range slices.Sorted(maps.Keys(v.Entries)) {
			row(key+" "+entry, v.Entries[entry])
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	switch settings.RightsState {
	case "stale":
		fmt.Fprintln(w, "There may be more: the forge is asked again what you may see, repeat it in a few seconds.")
	case "unknown":
		fmt.Fprintln(w, "The forge has not told your rights on this repository: if you are an admin of it, there is more to see.")
	}
	if settings.Version == "" { // for who may change them
		return nil
	}
	_, err := fmt.Fprintln(w, "version", settings.Version)
	return err
}

// stale tells of a change made for other settings than there are what holds now of
// those it names, and what to do.
func stale(w io.Writer, now *woodpecker.SettingsView, change woodpecker.SettingsPatch) error {
	named := *now
	named.Settings, named.Version = maps.Clone(now.Settings), ""
	maps.DeleteFunc(named.Settings, func(key string, _ woodpecker.SettingValue) bool {
		_, is := change[key]
		return !is
	})
	const says = "%w: above is what holds now of those you change. If the change is still right, run it again with --%s %s"
	return errors.Join(show(w, &named), fmt.Errorf(says, errStale, flagIfVersion, now.Version))
}

// showChanged tells what changed, or would have.
func showChanged(w io.Writer, changed *woodpecker.SettingsChanged) error {
	if len(changed.Changed) == 0 {
		fmt.Fprintln(w, "nothing changes: all of it is set so already")
	} else {
		table := newTable(w)
		fmt.Fprintln(table, "SETTING\tWAS\tIS")
		for _, c := range changed.Changed {
			fmt.Fprintf(table, "%s\t%s\t%s\n", strings.TrimSpace(c.Key+" "+c.Entry), word(c.Was), word(c.Is))
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}
	if changed.DryRun {
		fmt.Fprintln(w, "nothing was written")
	}
	_, err := fmt.Fprintln(w, "version", changed.Version)
	return err
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) //nolint:mnd
}

// word is a value as it is shown: a text as it is, but an empty one, else its JSON.
func word(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) != nil || text == "" {
		return string(value)
	}
	return text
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

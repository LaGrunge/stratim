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

package cron

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/template"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const argsUsage = "[repo-id|repo-full-name]"

// tmplCron tells of a cron.
const tmplCron = "\x1b[33m{{ .Name }} \x1b[0m" + `
ID: {{ .ID }}
Branch: {{ or .Branch "the default one" }}
Workflow: {{ or .Workflow "all" }}
Schedule: {{ .Schedule }} {{ .Timezone }}
{{- if .VariableNames }}
Variables: {{ range $i, $name := .VariableNames }}{{ if $i }}, {{ end }}{{ $name }}{{ end }}
{{- end }}
Enabled: {{ .Enabled }}
{{- if .Managed }}
From the config: {{ or .File "true" }}
{{- end }}
{{- if .NextAt }}
Next: {{ .NextAt }}
{{- end }}
{{- range .Problems }}
Problem: {{ .Message }}
{{- end }}
`

// settingFlags are what is set of a cron. Only those given are sent.
func settingFlags(required bool) []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "name", Usage: "cron name", Required: required},
		&cli.StringFlag{Name: "schedule", Usage: "cron schedule, as '0 3 * * *' or @daily", Required: required},
		&cli.StringFlag{Name: "timezone", Usage: "timezone of the schedule, as Europe/Berlin; UTC if empty"},
		&cli.StringFlag{Name: "branch", Usage: "cron branch; the default one of the repository if empty"},
		&cli.StringFlag{Name: "workflow", Usage: "only run this workflow and those it depends on; all if empty"},
		&cli.StringSliceFlag{
			Name: "variable", Usage: "key=value, may be repeated; the others the cron has stay",
			Config: cli.StringConfig{TrimSpace: true},
		},
		&cli.StringSliceFlag{Name: "remove-variable", Usage: "name of a variable to remove, may be repeated", Config: cli.StringConfig{TrimSpace: true}},
		&cli.BoolFlag{Name: "enabled", Usage: "whether the cron is enabled; a new one is unless told otherwise"},
	}
}

func command(name, usage string, run func(*cli.Command, woodpecker.Client, int64) error, flags ...cli.Flag) *cli.Command {
	return &cli.Command{
		Name: name, Usage: usage, ArgsUsage: argsUsage,
		// a variable may have a comma in it
		DisableSliceFlagSeparator: true,
		Flags:                     append([]cli.Flag{common.RepoFlag}, flags...),
		Action: func(ctx context.Context, c *cli.Command) error {
			repo := c.String("repository")
			if repo == "" {
				repo = c.Args().First()
			}
			client, err := internal.NewClient(ctx, c)
			if err != nil {
				return err
			}
			repoID, err := internal.ParseRepo(client, repo)
			if err != nil {
				return err
			}
			return run(c, client, repoID)
		},
	}
}

// requestOf is what the flags given set.
func requestOf(c *cli.Command) (*woodpecker.CronRequest, error) {
	given := func(name string) *string {
		if !c.IsSet(name) {
			return nil
		}
		return new(c.String(name))
	}
	req := &woodpecker.CronRequest{
		Name: given("name"), Schedule: given("schedule"), Timezone: given("timezone"), Branch: given("branch"), Workflow: given("workflow"),
	}
	if c.IsSet("enabled") {
		req.Enabled = new(c.Bool("enabled"))
	}
	set, remove := c.StringSlice("variable"), c.StringSlice("remove-variable")
	req.Variables = make(map[string]*string, len(set)+len(remove))
	for _, pair := range set {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("--variable %s: want key=value", pair)
		}
		req.Variables[name] = &value
	}
	for _, name := range remove {
		if name == "" || strings.Contains(name, "=") {
			return nil, fmt.Errorf("--remove-variable %s: want the name alone", name)
		}
		if _, given := req.Variables[name]; given {
			return nil, fmt.Errorf("--remove-variable %s: --variable sets it", name)
		}
		req.Variables[name] = nil
	}
	return req, nil
}

func write(c *cli.Command, crons ...woodpecker.CronView) error {
	tmpl, err := template.New("_").Parse(c.String("format") + "\n")
	if err != nil {
		return err
	}
	for i := range crons {
		if err := tmpl.Execute(c.Root().Writer, &crons[i]); err != nil {
			return err
		}
	}
	return nil
}

func cronCreate(c *cli.Command, client woodpecker.Client, repoID int64) error {
	req, err := requestOf(c)
	if err != nil {
		return err
	}
	cron, err := client.CronCreate(repoID, req)
	if err != nil {
		return err
	}
	return writeSaved(c, client, repoID, cron)
}

func cronUpdate(c *cli.Command, client woodpecker.Client, repoID int64) error {
	req, err := requestOf(c)
	if err != nil {
		return err
	}
	cron, err := client.CronUpdate(repoID, c.Int64("id"), req)
	if err != nil {
		return err
	}
	return writeSaved(c, client, repoID, cron)
}

// writeSaved tells of a cron that was saved, and what keeps it from starting.
func writeSaved(c *cli.Command, client woodpecker.Client, repoID int64, cron *woodpecker.CronView) error {
	if err := write(c, *cron); err != nil {
		return err
	}
	w := c.Root().ErrWriter
	preview, err := client.CronPreview(repoID, &woodpecker.CronPreviewRequest{ID: cron.ID})
	if err != nil {
		// it is saved all the same
		_, _ = fmt.Fprintf(w, "What it would start is not known: %s\n", err)
		return nil
	}
	writeProblems(w, preview)
	return nil
}

func writeProblems(w io.Writer, p *woodpecker.CronPreview) {
	for _, problem := range p.Problems {
		_, _ = fmt.Fprintf(w, "Problem: %s: %s\n", problem.Field, problem.Message)
	}
}

func cronDelete(c *cli.Command, client woodpecker.Client, repoID int64) error {
	if err := client.CronDelete(repoID, c.Int64("id")); err != nil {
		return err
	}
	_, err := fmt.Fprintln(c.Root().Writer, "Success")
	return err
}

func cronList(c *cli.Command, client woodpecker.Client, repoID int64) error {
	list, err := client.Crons(repoID)
	if err != nil {
		return err
	}
	return write(c, list.Items...)
}

func cronShow(c *cli.Command, client woodpecker.Client, repoID int64) error {
	list, err := client.Crons(repoID)
	if err != nil {
		return err
	}
	for i := range list.Items {
		if list.Items[i].ID == c.Int64("id") {
			return write(c, list.Items[i])
		}
	}
	return fmt.Errorf("%s has no cron with the id %d", list.Repo, c.Int64("id"))
}

func cronPreview(c *cli.Command, client woodpecker.Client, repoID int64) error {
	req, err := requestOf(c)
	if err != nil {
		return err
	}
	preview, err := client.CronPreview(repoID, &woodpecker.CronPreviewRequest{CronRequest: *req, ID: c.Int64("id")})
	if err != nil {
		return err
	}
	writePreview(c.Root().Writer, preview)
	switch {
	case len(preview.Problems) == 0:
		return nil
	case slices.ContainsFunc(preview.Problems, func(p woodpecker.CronProblem) bool { return p.Blocks }):
		return errors.New("such a cron cannot be saved")
	}
	return errors.New("such a cron can be saved, but would not start")
}

func writePreview(w io.Writer, p *woodpecker.CronPreview) {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	writeProblems(w, p)
	for _, at := range p.Next {
		line("Next: %s", at)
	}
	for _, at := range p.Skipped {
		line("Skipped, as the clocks change: %s", at)
	}
	for _, at := range p.Repeated {
		line("Twice, as the clocks change: %s", at)
	}
	if p.CancelsLast {
		line("Cancels its last run, if that still goes on")
	}
	if p.Run == nil {
		return
	}
	if p.VariablesHidden {
		line("Worked out without the values of its variables: the cron may start other workflows")
	}
	line("Branch: %s %s", p.Run.Branch, p.Run.Commit)
	for _, workflow := range p.Run.Workflows {
		text := workflow.State
		if why := workflow.Why; why != nil {
			text += ": " + why.Kind
			if len(why.Want) > 0 {
				text += ", wants " + strings.Join(why.Want, ", ")
			}
			if len(why.Except) > 0 {
				text += ", not on " + strings.Join(why.Except, ", ")
			}
		}
		line("Workflow: %s: %s", workflow.Name, text)
	}
	for _, e := range p.Run.Errors {
		line("Error: %s", e.Message)
	}
	if !p.Run.Starts {
		line("Nothing would start")
	}
}

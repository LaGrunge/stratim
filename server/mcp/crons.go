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

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

var cronsTool = &Tool{
	Name:        "ci_crons",
	Title:       "Crons of a repo",
	Description: "The crons of a repo: schedule, branch, workflow, next run. With cron, what it would start now. Whether they are green: ci_main.",
	Props: []Prop{
		propRepo,
		{Name: "cron", Type: "string", Desc: "name of one"},
	},
	ReadOnly: true,
	Call:     callCrons,
}

func callCrons(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo string `json:"repo"`
		Cron Str    `json:"cron"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo == "" {
		return "", noRepo(env.Defaults())
	}
	list, err := env.Backend.Crons(a.Repo)
	if err != nil {
		return "", err
	}
	var o out
	if a.Cron == "" {
		if len(list.Items) == 0 {
			o.linef("%s has no crons", oneLine(list.Repo))
		}
		for i := range list.Items {
			o.linef("%s", env.cronLine(list, &list.Items[i]))
		}
		return o.text(), nil
	}
	cron := cronNamed(list, string(a.Cron))
	if cron == nil {
		return "", view.Errorf(view.NotFound, "%s has no cron %s: ci_crons without cron lists them", oneLine(list.Repo), oneLine(string(a.Cron)))
	}
	preview, err := env.Backend.PreviewCron(a.Repo, cron.ID, &model.CronPatch{})
	if err != nil {
		return "", err
	}
	o.linef("%s", env.cronLine(list, cron))
	if len(cron.VariableNames) > 0 {
		o.linef("  sets %s", names(cron.VariableNames))
	}
	previewLines(&o, preview, cron.Enabled)
	return o.text(), nil
}

var cronSetTool = &Tool{
	Name:  "ci_cron_set",
	Title: "Set a cron",
	Description: "Make the cron of a name, or change what is given of it; tells what it would start. Only when the user asks. " +
		"One of the config can only be turned on and off.",
	Props: []Prop{
		propRepo,
		{Name: "cron", Type: "string", Desc: "its name; made if there is none", Required: true},
		{Name: "name", Type: "string", Desc: "new name"},
		{Name: "schedule", Type: "string", Desc: "as 0 3 * * * or @daily"},
		{Name: "timezone", Type: "string", Desc: "as Europe/Berlin; UTC if empty"},
		{Name: "branch", Type: "string", Desc: "the default one if empty"},
		{Name: "workflow", Type: "string", Desc: "the only one to run, with those it needs; all if empty"},
		{Name: "variables", Type: "object", Desc: "value by name, null to remove it; others stay"},
		{Name: "enabled", Type: "boolean", Desc: "on or off"},
		{Name: "delete", Type: "boolean", Desc: "delete it"},
		{Name: "dry_run", Type: "boolean", Desc: "only tell what would be"},
	},
	Destructive: true,
	Refused:     func(b Backend) error { return b.CronsRefused() },
	Call:        callCronSet,
}

func callCronSet(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo      string          `json:"repo"`
		Cron      Str             `json:"cron"`
		Name      *string         `json:"name"`
		Schedule  *string         `json:"schedule"`
		Timezone  *string         `json:"timezone"`
		Branch    *string         `json:"branch"`
		Workflow  *string         `json:"workflow"`
		Variables map[string]*Str `json:"variables"`
		Enabled   *bool           `json:"enabled"`
		Delete    bool            `json:"delete"`
		DryRun    bool            `json:"dry_run"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo == "" {
		return "", noRepo(env.Defaults())
	}
	if a.Cron == "" {
		return "", view.InvalidError("cron: give the name of a cron")
	}
	change := &model.CronPatch{Name: a.Name, Schedule: a.Schedule, Timezone: a.Timezone, Branch: a.Branch, Workflow: a.Workflow, Enabled: a.Enabled}
	if a.Variables != nil {
		change.Variables = make(map[string]*string, len(a.Variables))
		for name, value := range a.Variables {
			change.Variables[name] = (*string)(value)
		}
	}
	list, err := env.Backend.Crons(a.Repo)
	if err != nil {
		return "", err
	}
	cron := cronNamed(list, string(a.Cron))
	if a.Delete {
		return env.deleteCron(list, cron, a.Repo, string(a.Cron), change, a.DryRun)
	}
	id, did, would, on := int64(0), "made", "make", true
	if cron != nil {
		id, did, would, on = cron.ID, "changed", "change", cron.Enabled
	} else {
		if a.Name != nil {
			return "", view.Errorf(view.NotFound, "%s has no cron %s to rename", oneLine(list.Repo), oneLine(string(a.Cron)))
		}
		if a.Schedule == nil {
			return "", view.Errorf(view.NotFound, "%s has no cron %s; to make it, give a schedule; ci_crons lists those there are", oneLine(list.Repo), oneLine(string(a.Cron)))
		}
		change.Name = new(string(a.Cron))
	}
	if a.Enabled != nil {
		on = *a.Enabled
	}

	var o out
	if a.DryRun {
		preview, err := env.Backend.PreviewCron(a.Repo, id, change)
		if err != nil {
			return "", err
		}
		o.linef("dry run: nothing is changed; it would %s cron %s", would, oneLine(string(a.Cron)))
		previewLines(&o, preview, on)
		return o.text(), nil
	}
	set, err := env.Backend.SetCron(a.Repo, id, change)
	if err != nil {
		return "", err
	}
	o.linef("%s: %s", did, env.cronLine(list, set))
	preview, err := env.Backend.PreviewCron(a.Repo, set.ID, &model.CronPatch{})
	if err != nil {
		// it is saved all the same
		o.linef("  what it would start is not known: %s", oneLine(err.Error()))
		return o.text(), nil
	}
	previewLines(&o, preview, set.Enabled)
	return o.text(), nil
}

func (env *Env) deleteCron(list *view.CronList, cron *view.CronView, repo, name string, change *model.CronPatch, dry bool) (string, error) {
	switch {
	case change.Name != nil || change.Schedule != nil || change.Timezone != nil || change.Branch != nil || change.Workflow != nil ||
		change.Variables != nil || change.Enabled != nil:
		return "", view.InvalidError("delete: not with a change")
	case cron == nil:
		return "", view.Errorf(view.NotFound, "%s has no cron %s", oneLine(list.Repo), oneLine(name))
	case cron.Managed:
		return "", view.Errorf(view.Conflict, "%s: %s", oneLine(cron.Name), model.ErrManagedCron)
	case dry:
		return "dry run: nothing is changed; it would delete " + env.cronLine(list, cron), nil
	}
	if err := env.Backend.DeleteCron(repo, cron.ID); err != nil {
		return "", err
	}
	return "deleted: " + env.cronLine(list, cron), nil
}

func cronNamed(list *view.CronList, name string) *view.CronView {
	for i := range list.Items {
		if list.Items[i].Name == name {
			return &list.Items[i]
		}
	}
	return nil
}

// cronLine tells of a cron in a line.
func (env *Env) cronLine(list *view.CronList, c *view.CronView) string {
	branch := oneLine(c.Branch)
	if branch == "" {
		branch = oneLine(list.DefaultBranch) + " (the default)"
	}
	workflow := "all workflows"
	if c.Workflow != "" {
		workflow = "workflow " + oneLine(c.Workflow)
	}
	line := fmt.Sprintf("%s · %s %s · on %s · %s", oneLine(c.Name), oneLine(c.Schedule), oneLine(c.Timezone), branch, workflow)
	if c.Managed {
		line += " · of the config"
		if c.File != "" {
			line += ", " + oneLine(c.File)
		}
	}
	if !c.Enabled {
		line += " · off"
	}
	for _, problem := range c.Problems {
		line += " · " + cleanLine(problem.Message)
	}
	if !c.Enabled {
		return line
	}
	if next := at(c.NextAt); !next.IsZero() {
		line += " · next in " + duration(max(next.Sub(env.Now), 0))
	}
	if c.Missed != nil {
		line += fmt.Sprintf(" · the run due %s did not start: %s", ago(c.Missed.At, env.Now), oneLine(c.Missed.Text))
	}
	return line
}

// previewLines tell what a cron would do; on is whether it is turned on.
func previewLines(o *out, p *view.CronPreview, on bool) {
	starts := on && p.Run != nil && p.Run.Starts
	for _, problem := range p.Problems {
		does := "it can be saved"
		if problem.Blocks {
			does, starts = "it cannot be saved", false
		}
		o.linef("  problem, %s: %s: %s", does, problem.Field, cleanLine(problem.Message))
	}
	if len(p.Next) > 0 {
		o.linef("  next runs: %s", strings.Join(p.Next, ", "))
	}
	if len(p.Skipped) > 0 {
		o.linef("  skipped, as the clocks change: %s", names(p.Skipped))
	}
	if len(p.Repeated) > 0 {
		o.linef("  twice, as the clocks change: %s", names(p.Repeated))
	}
	switch {
	case !starts: // no run of it meets the last one
	case p.CancelsLast:
		o.linef("  cancels its last run, if that still goes on")
	default:
		o.linef("  starts beside its last run, if that still goes on")
	}
	if p.Run == nil {
		return
	}
	var runs, left []string
	for i := range p.Run.Workflows {
		w := &p.Run.Workflows[i]
		switch {
		case w.State == view.RunStateRuns && w.Count > 1:
			runs = append(runs, fmt.Sprintf("%s x%d", oneLine(w.Name), w.Count))
		case w.State == view.RunStateRuns:
			runs = append(runs, oneLine(w.Name))
		default:
			left = append(left, oneLine(w.Name)+" ("+leftOut(w)+")")
		}
	}
	if p.VariablesHidden {
		o.linef("  worked out without the values of its variables, which this token is not told: the cron may start other workflows")
	}
	if p.Run.Starts {
		does := "starts"
		if !on {
			does = "would start, if turned on,"
		}
		o.linef("  %s on %s %s: %s", does, oneLine(p.Run.Branch), short(p.Run.Commit), names(runs))
	} else {
		o.linef("  starts nothing on %s %s", oneLine(p.Run.Branch), short(p.Run.Commit))
	}
	if len(left) > 0 {
		o.linef("  left out: %s", names(left))
	}
	for i, e := range p.Run.Errors {
		if i == maxNames {
			break
		}
		o.linef("  error: %s", cleanLine(e.Message))
	}
}

// leftOut is why a workflow does not run.
func leftOut(w *view.RunWorkflow) string {
	switch {
	case w.State == view.RunStateNotPicked:
		return "not picked"
	case w.State == view.RunStateUnread:
		return "has an error"
	case w.Why == nil:
		return "left out"
	case len(w.Why.Want) > 0:
		return w.Why.Kind + ": wants " + names(w.Why.Want)
	case len(w.Why.Except) > 0:
		return w.Why.Kind + ": not on " + names(w.Why.Except)
	}
	return w.Why.Kind
}

// maxNames is how many names a line lists.
const maxNames = 12

func names(all []string) string {
	told := make([]string, 0, min(len(all), maxNames))
	for _, name := range all[:min(len(all), maxNames)] {
		told = append(told, cleanLine(name))
	}
	line := strings.Join(told, ", ")
	if more := len(all) - len(told); more > 0 {
		line += fmt.Sprintf(", %d more", more)
	}
	return line
}

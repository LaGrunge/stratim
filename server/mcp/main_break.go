// Copyright 2026 LaGrunge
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

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// Of a red row ci_main names breakSteps failed steps and breakSuspects
	// suspects at most.
	breakSteps    = 5
	breakSuspects = 5
	// A newest run that waits for an agent is told so after longWait.
	longWait = 10 * time.Minute
)

var mainTool = &Tool{
	Name:        "ci_main",
	Title:       "Is main red",
	Description: "Whether the default branch and the crons are green and started; of red ones since which run, who repairs it, suspects.",
	Props:       []Prop{{Name: "repo", Type: "string", Desc: "owner/name", Default: repoDefault}},
	ReadOnly:    true,
	Call:        callMain,
}

func callMain(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	var repos []string
	if a.Repo = cmp.Or(a.Repo, env.Defaults().Repo); a.Repo != "" {
		repos = []string{a.Repo}
	}
	list, err := env.Backend.Heads(repos)
	if err != nil {
		return "", err
	}
	var o out
	if a.Repo == "" {
		o.linef("your repos, the %d most recently active at most", view.MaxRepos)
	}
	if len(list.Items) == 0 {
		o.linef("no default branch and no cron is known")
	}
	red := false
	for i := range list.Items {
		env.headLines(&o, &list.Items[i], a.Repo != "")
		red = red || list.Items[i].Break != nil
	}
	if red && a.Repo == "" {
		o.linef("ci_main repo=<owner/name> tells the failed steps and the suspects of its red ones")
	}
	return o.text(), nil
}

// notStarted tells of the run that should have started and has not: the last one of
// a cron, or the newest one, waiting for an agent.
func (env *Env) notStarted(h *view.HeadView) string {
	var text string
	if m := h.Missed; m != nil {
		text = fmt.Sprintf(" · the run due %s did not start: %s", ago(m.At, env.Now), oneLine(m.Text))
		switch retry := at(m.RetryAt); {
		case !retry.IsZero():
			text += ", tried again in " + duration(max(retry.Sub(env.Now), 0))
		case m.Code != string(model.CronMissedLate):
			text += ", not tried again"
		}
	}
	if since := at(h.WaitingSince); !since.IsZero() && env.Now.Sub(since) > longWait {
		text += " · waits for an agent for " + duration(env.Now.Sub(since))
	}
	return text
}

// headLines tell of a default branch or a cron: one line, but whole of one that is
// red.
func (env *Env) headLines(o *out, h *view.HeadView, whole bool) {
	name := oneLine(h.Repo) + " " + oneLine(h.Name)
	if h.Kind == view.HeadCron {
		name = oneLine(h.Repo) + " cron " + oneLine(h.Name)
	}
	if h.Disabled {
		o.linef("%s disabled", name)
		return
	}
	late := env.notStarted(h)
	if h.RedSince == nil {
		line := name + " " + h.State
		if n := len(h.Runs); n > 0 {
			line += fmt.Sprintf(" · last run #%d %s", h.Runs[n-1].Number, h.Runs[n-1].Status)
		}
		o.linef("%s%s", line, late)
		return
	}
	state := "red"
	if h.State == view.HeadRunning {
		state = "red, a newer run runs"
	}
	b := h.Break
	if b == nil { // its last run is not judged yet
		o.linef("%s %s since #%d, %s · not judged yet%s", name, state, h.RedSince.Number, ago(h.RedSince.FinishedAt, env.Now), late)
		return
	}
	line := fmt.Sprintf("%s %s since #%d, %s", name, state, b.RedSince.Number, ago(b.RedSince.FinishedAt, env.Now))
	if b.Owner != "" {
		line += " · " + oneLine(b.Owner) + " repairs it"
	} else {
		line += " · nobody is known to repair it"
	}
	if !b.Confirmed {
		line += " · not confirmed: no earlier run since the last green one failed the same, it may be a flake"
	}
	o.linef("%s%s", line, late)
	if !whole {
		return
	}
	if len(h.FailedSteps) > 0 {
		steps := make([]string, 0, breakSteps)
		for i := range h.FailedSteps[:min(len(h.FailedSteps), breakSteps)] {
			s := &h.FailedSteps[i]
			steps = append(steps, fmt.Sprintf("step %d %s/%s", s.ID, oneLine(s.Workflow), oneLine(s.Name)))
		}
		line := "  failed: " + strings.Join(steps, ", ")
		if more := h.FailedStepsTotal - len(steps); more > 0 {
			line += fmt.Sprintf(", %d more", more)
		}
		o.linef("%s", line)
	}
	if b.LastGreen == nil {
		o.linef("  last green: none known")
		return
	}
	o.linef("  last green: #%d %s, %s", b.LastGreen.Number, short(b.LastGreen.Commit), ago(b.LastGreen.FinishedAt, env.Now))
	if b.LastGreen.Commit == b.RedSince.Commit {
		o.linef("  suspects: none, the same commit was green")
		return
	}
	told := min(len(b.Suspects), breakSuspects)
	o.linef("  suspects, the newest first:")
	for i := range told {
		s := &b.Suspects[i]
		line := fmt.Sprintf("  #%d %s", s.Number, short(s.Commit))
		if s.PullRequest > 0 {
			line += fmt.Sprintf(" · PR %d", s.PullRequest)
		}
		if s.Author != "" {
			line += " · by " + oneLine(s.Author)
		}
		o.linef("%s | %s", line, oneLine(s.Title))
	}
	if more := b.SuspectsTotal - int64(told); more > 0 {
		o.linef("  %d more", more)
	}
	if b.CompareURL != "" {
		o.linef("  compare: %s", b.CompareURL)
	}
}

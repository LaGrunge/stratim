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
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// The most names of steps told of what runs, or is credited, in a workflow.
	maxPlanSteps = 40
	// The most workflows named of a note.
	maxNoteWorkflows = 3
	// The most bytes of the plan up to the end of its workflows, of its notes and of
	// its warnings. What comes after is short.
	maxPlanWorkflowBytes = 4000
	maxPlanBytes         = 7000
	maxPlanWarningBytes  = 7500
)

// restartPlanText is the plan of a restart as ci_restart tells it.
func restartPlanText(plan *view.RestartPlan) string {
	var o out
	head := fmt.Sprintf("plan of a restart of the failed workflows of pipeline %d", plan.PipelineID)
	if plan.FromID != plan.PipelineID {
		head += fmt.Sprintf(", from its newest restart, pipeline %d #%d", plan.FromID, plan.FromNumber)
	}
	o.linef("%s; nothing was restarted", head)
	see := fmt.Sprintf("see GET /api/v2/pipelines/%d/restart-plan", plan.PipelineID)

	blocks := make([]string, 0, len(plan.Workflows))
	for i := range plan.Workflows {
		blocks = append(blocks, planWorkflow(&plan.Workflows[i]))
	}
	o.blocks(blocks, maxPlanWorkflowBytes, "workflows, "+see)
	notes, adds := planNotes(plan.Workflows)
	o.blocks(notes, maxPlanBytes, "notes, "+see)

	if n := len(plan.Reused); n > 0 {
		o.linef("taken over whole: %d workflows", n)
	}
	if takes := takesOf(plan.EstimateS, plan.WholeS); takes != "" && len(plan.Workflows) > 1 {
		o.linef("in all: %s", takes)
	}
	if plan.WholePipelineS != nil {
		o.linef("all from the start: ~%s", duration(time.Duration(*plan.WholePipelineS)*time.Second))
	}
	warnings := make([]string, 0, len(plan.Warnings))
	for _, w := range plan.Warnings {
		warnings = append(warnings, "| "+cleanLine(w)+"\n")
	}
	if len(warnings) > 0 {
		// they may quote the config
		o.linef("warnings (%s):", DataNote)
	}
	o.blocks(warnings, maxPlanWarningBytes, "warnings, "+see)
	if p := plan.PassedIn; p != nil {
		o.linef("passed already: pipeline %d #%d", p.ID, p.Number)
	}
	if p := plan.FurtherIn; p != nil {
		line := fmt.Sprintf("got further: pipeline %d #%d", p.ID, p.Number)
		if plan.Key != "" { // not to a reader
			line += fmt.Sprintf("; to go on from it: ci_restart pipeline=%d", p.ID)
		}
		o.linef("%s", line)
	}
	if plan.ConfigWarnings > 0 {
		o.linef("config warnings: %d, listed on the pipeline's page", plan.ConfigWarnings)
	}
	if plan.Key == "" { // the plan of a reader
		o.linef("%s", plan.Next)
		return o.text()
	}
	next := fmt.Sprintf("next: ci_restart pipeline=%d", plan.PipelineID)
	if len(plan.Run) > 0 {
		next += " run=" + strconv.Quote(strings.Join(plan.Run, ","))
	}
	if plan.FromStart {
		next += " from_start=true"
	}
	next += fmt.Sprintf(" plan_key=%s does this, or nothing if it changed", plan.Key)
	if adds {
		next += ", with the config they ran with; " + view.RestartPlanAdds
	}
	if slices.ContainsFunc(plan.Workflows, func(w view.RestartPlanWorkflow) bool { return w.Credited > 0 }) {
		next += "; " + view.RestartPlanCredits
	}
	o.linef("%s", next)
	return o.text()
}

// blocks writes the blocks of lines as long as the answer stays within most bytes, and
// how many more there are; of the first at least the lines that fit.
func (o *out) blocks(blocks []string, most int, more string) {
	for i, block := range blocks {
		if o.Len()+len(block) <= most {
			o.WriteString(block)
			continue
		}
		if i == 0 {
			for line := range strings.Lines(block) {
				if o.Len()+len(line) > most {
					break
				}
				o.WriteString(line)
			}
			o.linef("  …")
			i++
		}
		if i < len(blocks) {
			o.linef("and %d more %s", len(blocks)-i, more)
		}
		return
	}
}

// planRef names a workflow as run= takes it before a step: pkg(ARCH=amd64).
func planRef(w *view.RestartPlanWorkflow) string {
	if len(w.Steps) > 0 {
		if of, _, ok := strings.Cut(w.Steps[0].Ref, "/"); ok {
			return oneLine(of)
		}
	}
	return strings.TrimSpace(oneLine(w.Name) + " " + oneLine(w.Variant))
}

// takesOf tells about how long the steps that run take, and all of them if that is
// longer; "" if it is not known.
func takesOf(estimate, whole *int64) string {
	if estimate == nil {
		return ""
	}
	takes := "~" + duration(time.Duration(*estimate)*time.Second)
	if whole != nil && *whole > *estimate {
		takes += " of ~" + duration(time.Duration(*whole)*time.Second)
	}
	return takes
}

// planWorkflow tells the plan of a workflow.
func planWorkflow(w *view.RestartPlanWorkflow) string {
	var o out
	name := planRef(w)
	takes := takesOf(w.EstimateS, w.WholeS)
	if takes != "" {
		takes = " · " + takes
	}
	switch {
	case w.Whole != "":
		o.linef("%s · from the start, %d steps%s: %s", name, w.Run, takes, cleanLine(w.Whole))
		return o.String()
	case w.FromStep == "":
		o.linef("%s · no step has to run but those that always do", name)
	default:
		o.linef("%s · goes on from step %s", name, oneLine(w.FromStep))
	}
	var run, credited, skipped, why []string
	for i := range w.Steps {
		s := &w.Steps[i]
		step := oneLine(s.Name)
		switch s.Action {
		case "run":
			is := strings.ReplaceAll(s.Reason, "_", " ")
			if s.Reason == "after" {
				is += " " + oneLine(s.Of)
			}
			if s.OnlyOnFailure {
				is += ", if one fails"
			}
			run = append(run, step+" ("+is+")")
		case "credit":
			if s.Reason == "ignored" {
				step += " (failed, ignored)"
			}
			credited = append(credited, step)
		case "skip":
			skipped = append(skipped, step)
		}
		if s.Reason == "asked" || s.Reason == "files_gone" || s.Reason == "judged" {
			why = append(why, fmt.Sprintf("  %s runs: %s", step, cleanLine(s.Why)))
		}
	}
	o.linef("  run %d: %s%s", len(run), few(run, maxPlanSteps), takes)
	if len(credited) > 0 {
		o.linef("  not run again %d: %s", len(credited), few(credited, maxPlanSteps))
	}
	if len(skipped) > 0 {
		o.linef("  skipped %d: %s", len(skipped), few(skipped, maxPlanSteps))
	}
	for i, line := range why {
		if i == maxPlanSteps {
			break
		}
		o.linef("%s", line)
	}
	return o.String()
}

// planNotes are the notes of the workflows, each once for all that have it, as the
// variants of one do; adds tells whether one has lines for the config.
func planNotes(workflows []view.RestartPlanWorkflow) (notes []string, adds bool) {
	type key struct{ text, add, file string }
	var order []key
	of := make(map[key][]string)
	for i := range workflows {
		w := &workflows[i]
		for _, m := range w.Mind {
			k := key{text: m.Text, add: m.Add}
			if m.Add != "" {
				k.file = w.File
			}
			if _, has := of[k]; !has {
				order = append(order, k)
			}
			of[k] = append(of[k], planRef(w))
			adds = adds || m.Add != ""
		}
	}
	for _, k := range order {
		var o out
		o.linef("mind %s: %s", few(of[k], maxNoteWorkflows), cleanLine(k.text))
		if k.file != "" {
			o.linef("  in %s:", oneLine(k.file))
		}
		if k.add != "" {
			for line := range strings.SplitSeq(k.add, "\n") {
				o.linef("    %s", line)
			}
		}
		notes = append(notes, o.String())
	}
	return notes, adds
}

// few are the names, the first of them if they are more than most.
func few(names []string, most int) string {
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}

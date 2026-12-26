// Copyright 2022 Woodpecker Authors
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

package common

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func GetPipelineStatusContext(repo *model.Repo, pipeline *model.Pipeline, workflow *model.Workflow) string {
	event := string(pipeline.Event)
	if pipeline.Event == model.EventPull {
		event = "pr"
	}

	tmpl, err := template.New("context").Parse(server.Config.Server.StatusContextFormat)
	if err != nil {
		log.Error().Err(err).Msg("could not create status from template")
		return ""
	}
	var ctx bytes.Buffer
	err = tmpl.Execute(&ctx, map[string]any{
		"context":  server.Config.Server.StatusContext,
		"event":    event,
		"workflow": workflow.Name,
		"owner":    repo.Owner,
		"repo":     repo.Name,
		"axis_id":  workflow.AxisID,
	})
	if err != nil {
		log.Error().Err(err).Msg("could not create status context")
		return ""
	}

	return ctx.String()
}

// StatusDescription is the description a forge shows with the status of a
// workflow: its note (model.Workflow.StatusNote) on one line, or how it went on from
// the steps of a run before, or who canceled its pipeline, cut to limit characters; the
// usual description of its state when there is none of them or limit is 0, for a forge
// that shows none (forge.Capabilities).
func StatusDescription(pipeline *model.Pipeline, workflow *model.Workflow, limit int) string {
	usual := GetPipelineStatusDescription(model.ToldState(workflow.State, pipeline.Status))
	if skipped := skippedBy(pipeline, workflow); skipped != "" {
		usual = skipped
	}
	if limit <= 0 {
		return usual
	}
	text := cmp.Or(model.StatusNoteText(workflow.StatusNote), wentOn(workflow), canceledBy(pipeline, workflow), usual)
	return cutTo(text, limit)
}

func cutTo(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

const (
	// A step is named with so many characters, for what comes after to be seen too.
	maxStatusStep = 60
	// More runs than these are told by how many they are.
	maxStatusRuns = 3
)

// wentOn tells how a workflow ended that steps of a run before are credited to, as
// "Passed from mtr on, 13 steps not run again (#4631)"; "" of another, and of one that
// did not pass nor fail. It fails at the first of its Children that did.
func wentOn(w *model.Workflow) string {
	var runs []string
	credited := 0
	for _, s := range w.ReusedSteps {
		if s.State == model.StatusSkipped {
			continue
		}
		credited++
		if run := fmt.Sprintf("#%d", s.PipelineNumber); !slices.Contains(runs, run) {
			runs = append(runs, run)
		}
	}
	if credited == 0 || w.Restart == nil {
		return ""
	}
	var text string
	switch w.State {
	case model.StatusSuccess:
		text = "Passed"
		if len(w.Restart.Starts) > 1 {
			text += fmt.Sprintf(" from %d steps on", len(w.Restart.Starts))
		} else if w.Restart.FromStep != "" {
			text += " from " + cutTo(w.Restart.FromStep, maxStatusStep) + " on"
		}
	case model.StatusFailure:
		text = "Failed"
		if i := slices.IndexFunc(w.Children, func(s *model.Step) bool { return s.Failing() && s.Failure != model.FailureIgnore }); i >= 0 {
			text += " at " + cutTo(w.Children[i].Name, maxStatusStep)
		}
	default:
		return ""
	}
	plural := "s"
	if credited == 1 {
		plural = ""
	}
	from := strings.Join(runs, ", ")
	if len(runs) > maxStatusRuns {
		from = fmt.Sprintf("%d runs", len(runs))
	}
	return model.StatusNoteText(fmt.Sprintf("%s, %d step%s not run again (%s)", text, credited, plural, from))
}

// skippedBy tells of a workflow that was skipped how its pipeline ended, which decides
// the state shown of it; "" of any other, and of one whose pipeline runs or was canceled.
func skippedBy(p *model.Pipeline, w *model.Workflow) string {
	if w.State != model.StatusSkipped {
		return ""
	}
	switch p.Status {
	case model.StatusSuccess:
		return "Skipped: the pipeline passed without it"
	case model.StatusFailure, model.StatusError:
		return "Skipped, and the pipeline failed"
	case model.StatusTimeout:
		return "Skipped, and the pipeline timed out"
	case model.StatusSkipped:
		return "Skipped, as all of the pipeline was"
	}
	return ""
}

// canceledBy tells who canceled the pipeline of a workflow the cancel stopped; "" of
// another. Guests may read it on the forge: a token is not named.
func canceledBy(p *model.Pipeline, w *model.Workflow) string {
	info := p.CancelInfo
	state := model.ToldState(w.State, p.Status)
	if info == nil || state != model.StatusKilled && state != model.StatusCanceled {
		return ""
	}
	switch {
	case info.CanceledByUser != "" && p.CanceledByToken != "":
		return "Canceled by a token of " + info.CanceledByUser
	case info.CanceledByUser != "":
		return "Canceled by " + info.CanceledByUser
	case info.CanceledByStep != "":
		return fmt.Sprintf("Canceled by step %s (failure: cancel)", cutTo(info.CanceledByStep, maxStatusStep))
	case info.SupersededBy != 0:
		return fmt.Sprintf("Canceled: #%d is newer", info.SupersededBy)
	}
	return ""
}

// GetPipelineStatusDescription is a helper function that generates a description
// message for the current pipeline status.
func GetPipelineStatusDescription(status model.StatusValue) string {
	switch status {
	case model.StatusPending, model.StatusCreated:
		return "Pipeline is pending"
	case model.StatusRunning:
		return "Pipeline is running"
	case model.StatusSuccess:
		return "Pipeline was successful"
	case model.StatusFailure, model.StatusError:
		return "Pipeline failed"
	case model.StatusTimeout:
		return "Pipeline timed out"
	case model.StatusKilled:
		return "Pipeline was canceled"
	case model.StatusBlocked:
		return "Pipeline is pending approval"
	case model.StatusDeclined:
		return "Pipeline was rejected"
	case model.StatusCanceled:
		return "Pipeline was canceled"
	case model.StatusSkipped:
		return "Pipeline was skipped"
	default:
		return "unknown status"
	}
}

// GetPipelineStatusURL is the link of a commit status: the pipeline's page in
// the web UI, opened on the workflow if one is given. The host of the server
// includes its root path.
func GetPipelineStatusURL(repo *model.Repo, pipeline *model.Pipeline, workflow *model.Workflow) string {
	pid := 0
	if workflow != nil {
		pid = workflow.PID
	}
	return links.PipelineURL(server.Config.Server.Host, repo.Owner, repo.Name, pipeline.Number, pid)
}

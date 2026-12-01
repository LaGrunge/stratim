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
	"text/template"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/web/links"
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
// workflow in state: its note (model.Workflow.StatusNote) on one line, cut
// to limit characters; the usual description of the state when there is no
// note or limit is 0, for a forge that shows none (forge.Capabilities).
func StatusDescription(state model.StatusValue, note string, limit int) string {
	note = model.StatusNoteText(note)
	if note == "" || limit <= 0 {
		return GetPipelineStatusDescription(state)
	}
	if runes := []rune(note); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return note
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
// the web UI, opened on the workflow if one is given; in the old UI when the
// new one (web-next) is not served. The host of the server includes its root
// path.
func GetPipelineStatusURL(repo *model.Repo, pipeline *model.Pipeline, workflow *model.Workflow) string {
	pid := 0
	if workflow != nil {
		pid = workflow.PID
	}
	return links.StatusPipelineURL(server.Config.Server.Host, repo.ID, repo.Owner, repo.Name, pipeline.Number, pid)
}

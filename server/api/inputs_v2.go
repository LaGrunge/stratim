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

package api

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// StepInputsV2 tells the inputs of a step.
//
//	@Summary		Get the inputs of a step
//	@Description	The outputs of other steps whose files the step has before it starts, each with the step that made it
//	@Description	and what became of it. There are none before the agent of the step asked for them.
//	@Router			/v2/steps/{step_id}/inputs [get]
//	@Produce		json
//	@Success		200	{object}	view.InputsPage
//	@Success		304
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Tags			Pipelines
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			step_id			path	int		true	"the id of the step"
func StepInputsV2(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil || id <= 0 {
		abortV2f(c, view.Invalid, "step_id: want a step id")
		return
	}
	if _, err := readableStep(c.Request.Context(), c, id); err != nil {
		writeV2Error(c, err)
		return
	}
	rows, err := store.FromContext(c).InputsOfStep(id)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	page := view.InputsPage{Inputs: view.InputsOf(rows)}
	writeTagged(c, page, view.ETagOf(page))
}

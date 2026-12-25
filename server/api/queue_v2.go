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
	"net/http"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// QueueV2 tells what the queue holds.
//
//	@Summary		The queue of the server
//	@Description	What waits, in the order it is handed to agents, why, and what runs where, over all repos. The workflows
//	@Description	of a pipeline that wait for the same are one row. For admins of the server, not with a bot token.
//	@Router			/v2/queue [get]
//	@Produce		json
//	@Success		200	{object}	view.QueueView
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Pipeline queues
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func QueueV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !session.User(c).Admin {
			abortV2f(c, view.Forbidden, "only an admin of the server sees its queue")
			return
		}
		told, err := views.Queue(v2Access(c))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		noStore(c)
		c.JSON(http.StatusOK, told)
	}
}

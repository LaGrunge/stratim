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

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// ForgesV2 tells the forges of the server.
//
//	@Summary		Forges of the server
//	@Description	Where the repos are and the users come from: each forge as it is set, with how many repos and users are of
//	@Description	it. Never a secret: whether one is set is told. Of admins of the server only. They are changed by
//	@Description	/forges.
//	@Router			/v2/forges [get]
//	@Produce		json
//	@Success		200	{object}	view.ForgeList
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Forges
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func ForgesV2(c *gin.Context) {
	if !session.User(c).Admin {
		abortV2f(c, view.Forbidden, "only an admin of the server sees how its forges are set")
		return
	}
	list, err := view.Forges(store.FromContext(c), server.Config.Server.OAuthHost)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	noStore(c)
	c.JSON(http.StatusOK, list)
}

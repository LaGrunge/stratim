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
	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// OrgsV2 lists the organizations of the user.
//
//	@Summary		List the organizations of the user
//	@Description	The user's own organization first, then by name those of the repos the user may read by a permission of
//	@Description	their forge and is a member of, each with whether they administer it. The forge is not waited for: one
//	@Description	whose rights are unknown is listed as not administered, and may turn out not to be the user's. Those not
//	@Description	fresh are asked of the forge beside the answer, for a later request. Not with a bot token. With
//	@Description	If-None-Match and the ETag of a list that did not change, 304.
//	@Router			/v2/orgs [get]
//	@Produce		json
//	@Success		200	{object}	view.OrgViewList
//	@Success		304
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Organizations
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func OrgsV2(views *view.Service, renewals *session.Renewals) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, due, err := views.Orgs(v2Access(c))
		if err != nil {
			writeV2Error(c, err)
			return
		}
		renewals.Orgs(c, due...)
		writeTagged(c, list, list.ETag())
	}
}

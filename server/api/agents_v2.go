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

// AgentsV2 lists all agents.
//
//	@Summary		The agents of the server
//	@Description	All agents, those of organizations and users too: whether each is there, what it told of itself as it
//	@Description	connected and which workflows it runs. No token is told. For admins of the server, not with a bot token.
//	@Router			/v2/agents [get]
//	@Produce		json
//	@Success		200	{object}	view.AgentList
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Tags			Agents
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func AgentsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !session.User(c).Admin {
			abortV2f(c, view.Forbidden, "only an admin of the server sees its agents")
			return
		}
		list, err := views.Agents(c, v2Access(c))
		writeAgents(c, list, err)
	}
}

// OrgAgentsV2 lists the agents of an organization.
//
//	@Summary		The agents of an organization
//	@Description	The agents that run the pipelines of its repos only, as those of the server are told. Of the workflows
//	@Description	they run those in repos the user may read are told, the others are counted. For admins of the
//	@Description	organization, not with a bot token. 404 on a server that lets organizations have none.
//	@Router			/v2/orgs/{org_id}/agents [get]
//	@Produce		json
//	@Success		200	{object}	view.AgentList
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Agents
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			org_id			path	int		true	"the id of the organization"
func OrgAgentsV2(views *view.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, perm := settingsOrg(c)
		if org == nil {
			return
		}
		if !perm.Admin {
			abortV2f(c, view.Forbidden, "only an admin of the organization sees its agents")
			return
		}
		list, err := views.OrgAgentList(c, v2Access(c), org)
		writeAgents(c, list, err)
	}
}

func writeAgents(c *gin.Context, list *view.AgentList, err error) {
	if err != nil {
		writeV2Error(c, err)
		return
	}
	noStore(c)
	c.JSON(http.StatusOK, list)
}

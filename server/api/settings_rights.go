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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// mayChangeSettings tells whether the login of the request may change settings and crons
// at all, and why not: a bot token needs the scope for it, and that to read, as the answers
// tell what holds. Every such change asks here; what its user may on the repo is asked
// beside it.
func mayChangeSettings(c *gin.Context) error {
	bot := session.Bot(c)
	if bot == nil {
		return nil
	}
	for _, scope := range []model.BotScope{model.BotScopeSettings, model.BotScopeRead} {
		if !bot.HasScope(scope) {
			return &view.Error{Kind: view.MissingScope, Msg: "missing scope: " + string(scope), Scope: string(scope)}
		}
	}
	return nil
}

// whose tells of a right that is missing whether it is the user's or, of a bot token,
// its owner's.
func whose(c *gin.Context, user, owner string) string {
	if session.Bot(c) != nil {
		return owner
	}
	return user
}

// changedBy is who the journal of the settings names for a change by the request.
func changedBy(c *gin.Context) model.ChangedBy {
	var by model.ChangedBy
	if user := session.User(c); user != nil {
		by.UserID, by.Login = user.ID, user.Login
	}
	if bot := session.Bot(c); bot != nil {
		by.TokenID, by.Token = bot.ID, bot.Name
	}
	return by
}

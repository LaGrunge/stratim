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

// peopleOnly tells whether the login of the request may change what is named, as
// settings or crons, at all, and why not: no scope of a bot token covers it. Every such
// change asks here.
func peopleOnly(c *gin.Context, what string) error {
	if session.Bot(c) != nil {
		return view.Errorf(view.Forbidden, "a bot token changes no %s: use the login of a person", what)
	}
	return nil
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

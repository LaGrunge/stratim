// Copyright 2018 Drone.IO Inc.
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

package token

import (
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Refresh refreshes the forge token of the user of the request, when it
// is about to expire. A request made with a bot token has the owner as the
// token acts, which is not stored: it refreshes nothing. Without the forge the
// request goes on: most of them, the logout and another login too, do not need it.
func Refresh(c *gin.Context) {
	user := session.User(c)
	if user != nil && session.Bot(c) == nil {
		_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
		if err != nil {
			log.Error().Err(err).Msgf("no forge to refresh the token of user '%s'", user.Login)
		} else {
			forge.Refresh(c, _forge, store.FromContext(c), user)
		}
	}

	c.Next()
}

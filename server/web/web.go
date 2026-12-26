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

package web

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	webnext "go.woodpecker-ci.org/woodpecker/v3/web-next"
)

// nextHTTPFS gives the files of web-next; tests replace it.
var nextHTTPFS = webnext.HTTPFS

// New returns a gin engine to serve the web frontend, web-next. Without its
// files the server runs all the same, and has no pages.
func New() *gin.Engine {
	e := gin.New()
	rootPath := server.Config.Server.RootPath

	files, err := nextHTTPFS()
	if err != nil {
		log.Warn().Err(err).Msg("web-next cannot be read: the server has no web UI")
		return withoutUI(e)
	}
	next, err := newNextUI(files, rootPath)
	if err != nil {
		log.Warn().Err(err).Msg("web-next is not built: the server has no web UI")
		return withoutUI(e)
	}

	// web-next links its icon as icon.svg; browsers and others ask for this one
	e.GET(rootPath+"/favicon.svg", func(c *gin.Context) { next.serve(c, "/icon.svg") })
	e.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if !under(p, rootPath) {
			c.Status(http.StatusNotFound)
			return
		}
		next.serve(c, strings.TrimPrefix(p, rootPath))
	})
	return e
}

// withoutUI answers every page with a 404 that tells why.
func withoutUI(e *gin.Engine) *gin.Engine {
	e.NoRoute(func(c *gin.Context) {
		c.String(http.StatusNotFound, "This server was built without its web UI.\n")
	})
	return e
}

// under tells whether the path is the prefix or below it; any path is under
// the empty root path.
func under(p, prefix string) bool {
	return prefix == "" || p == prefix || strings.HasPrefix(p, prefix+"/")
}

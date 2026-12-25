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
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/web"
	webnext "go.woodpecker-ci.org/woodpecker/v3/web-next"
)

var indexHTML []byte

// legacyHTTPFS and legacyLookup give the files of the old UI, nextHTTPFS
// those of web-next; tests replace them.
var (
	legacyHTTPFS = web.HTTPFS
	legacyLookup = web.Lookup
)

// nextHTTPFS gives the files of web-next; tests replace it.
var nextHTTPFS = webnext.HTTPFS

type prefixFS struct {
	fs     http.FileSystem
	prefix string
}

func (f *prefixFS) Open(name string) (http.File, error) {
	return f.fs.Open(strings.TrimPrefix(name, f.prefix))
}

// New returns a gin engine to serve the web frontend.
func New() (*gin.Engine, error) {
	e := gin.New()
	// /legacy is a route, /legacy/ the old UI: no slash added or taken away
	e.RedirectTrailingSlash = false
	var err error
	indexHTML, err = parseIndex()
	if err != nil {
		return nil, err
	}

	rootPath := server.Config.Server.RootPath
	legacy := legacyPath()

	httpFS, err := legacyHTTPFS()
	if err != nil {
		return nil, err
	}
	// the old UI, at /legacy since the new one took the root
	f := &prefixFS{httpFS, legacy}
	e.GET(legacy+"/favicons/*filepath", serveFile(f))
	e.GET(legacy+"/assets/*filepath", handleCustomFilesAndAssets(f))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		e.Handle(method, legacy, redirect(legacy+"/", http.StatusMovedPermanently))
		// the links of the time the new UI was at /next
		e.Handle(method, rootPath+links.NextPath, redirectUnder(rootPath+links.NextPath, rootPath, http.StatusMovedPermanently))
		e.Handle(method, rootPath+links.NextPath+"/*rest", redirectUnder(rootPath+links.NextPath, rootPath, http.StatusMovedPermanently))
		// the pages of the old UI that bookmarks and old links lead to
		for _, page := range legacyPages {
			e.Handle(method, rootPath+page, redirectUnder(rootPath, legacy, http.StatusFound))
			e.Handle(method, rootPath+page+"/*rest", redirectUnder(rootPath, legacy, http.StatusFound))
		}
	}

	// the new UI at the root; without its files, the old one is
	var next *nextUI
	if nextFS, err := nextHTTPFS(); err != nil {
		log.Warn().Err(err).Msgf("web-next cannot be read: the old UI is served at %s/", legacy)
	} else if n := newNextUI(nextFS, rootPath); n.index != nil {
		next = n
	}
	// links lead to the old UI while the new one is not served
	links.SetNextServed(next != nil)
	// the icon at the root is the new UI's own (web-next links it as icon.svg,
	// a URL no browser has kept a redirect of); the old UI's without it
	if next != nil {
		e.GET(rootPath+"/favicon.svg", func(c *gin.Context) { next.serve(c, "/icon.svg") })
	} else {
		e.GET(rootPath+"/favicon.svg", redirect(legacy+"/favicons/favicon-light-default.svg", http.StatusFound))
	}

	e.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		switch {
		case under(p, legacy):
			handleIndex(c)
		case !under(p, rootPath):
			c.Status(http.StatusNotFound)
		case next != nil:
			next.serve(c, strings.TrimPrefix(p, rootPath))
		default:
			redirectUnder(rootPath, legacy, http.StatusFound)(c)
		}
	})

	return e, nil
}

func handleCustomFilesAndAssets(fs *prefixFS) func(ctx *gin.Context) {
	serveFileOrEmptyContent := func(w http.ResponseWriter, r *http.Request, localFileName, fileName string) {
		if len(localFileName) > 0 {
			http.ServeFile(w, r, localFileName)
		} else {
			// prefer zero content over sending a 404 Not Found
			http.ServeContent(w, r, fileName, time.Now(), bytes.NewReader([]byte{}))
		}
	}
	return func(ctx *gin.Context) {
		switch {
		case strings.HasSuffix(ctx.Request.RequestURI, "/assets/custom.js"):
			serveFileOrEmptyContent(ctx.Writer, ctx.Request, server.Config.Server.CustomJsFile, "file.js")
		case strings.HasSuffix(ctx.Request.RequestURI, "/assets/custom.css"):
			serveFileOrEmptyContent(ctx.Writer, ctx.Request, server.Config.Server.CustomCSSFile, "file.css")
		default:
			serveFile(fs)(ctx)
		}
	}
}

func serveFile(f *prefixFS) func(ctx *gin.Context) {
	return func(ctx *gin.Context) {
		file, err := f.Open(ctx.Request.URL.Path)
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, fs.ErrNotExist) {
				code = http.StatusNotFound
			} else if errors.Is(err, fs.ErrPermission) {
				code = http.StatusForbidden
			}
			ctx.Status(code)
			return
		}
		data, err := io.ReadAll(file)
		if err != nil {
			ctx.Status(http.StatusInternalServerError)
			return
		}
		var mime string
		switch {
		case strings.HasSuffix(ctx.Request.URL.Path, ".js"):
			mime = "text/javascript"
		case strings.HasSuffix(ctx.Request.URL.Path, ".css"):
			mime = "text/css"
		case strings.HasSuffix(ctx.Request.URL.Path, ".png"):
			mime = "image/png"
		case strings.HasSuffix(ctx.Request.URL.Path, ".svg"):
			mime = "image/svg+xml"
		}
		ctx.Status(http.StatusOK)
		ctx.Writer.Header().Set("Cache-Control", "public, max-age=31536000")
		ctx.Writer.Header().Del("Expires")
		ctx.Writer.Header().Set("Content-Type", mime)
		if _, err := ctx.Writer.Write(replaceBytes(data)); err != nil {
			log.Error().Err(err).Msgf("cannot write %s", ctx.Request.URL.Path)
		}
	}
}

// legacyPages are the first segments of the paths of the old UI's pages,
// which are sent on to it under /legacy, but /login and /cli, which the new
// UI has. Its other paths (/:owner/:repo/…) are left to the new UI.
var legacyPages = []string{"/repos", "/orgs", "/org", "/admin", "/user"}

// legacyPath is where the old UI is served: under the root path.
func legacyPath() string { return server.Config.Server.RootPath + links.LegacyPath }

// under tells whether the path is the prefix or below it; any path is under
// the empty root path.
func under(p, prefix string) bool {
	return prefix == "" || p == prefix || strings.HasPrefix(p, prefix+"/")
}

// redirectUnder sends a request on from its path under one prefix to the
// same path under another, with its query.
func redirectUnder(from, to string, status int) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
			c.Status(http.StatusBadRequest)
			return
		}
		// redirects keep to this server's paths: one leading slash, cleaned
		location := redirectLocation(to, strings.TrimPrefix(p, from), c.Request.URL.RawQuery)
		c.Header("Location", location)
		c.Status(status)
	}
}

// redirectLocation is the path rest under the prefix to, cleaned, with the
// query: always a path of this server, starting with one slash.
func redirectLocation(to, rest, query string) string {
	// cleaned on its own, rest cannot climb out of the prefix
	tail := path.Clean("/" + rest)
	if (rest == "" || strings.HasSuffix(rest, "/")) && tail != "/" {
		tail += "/"
	}
	// one leading slash: a second would name a host
	clean := "/" + strings.TrimLeft(to+tail, "/")
	return (&url.URL{Path: clean, RawQuery: query}).String()
}

// redirect return gin helper to redirect a request.
func redirect(location string, status ...int) func(ctx *gin.Context) {
	return func(ctx *gin.Context) {
		code := http.StatusFound
		if len(status) == 1 {
			code = status[0]
		}

		http.Redirect(ctx.Writer, ctx.Request, location, code)
	}
}

func handleIndex(c *gin.Context) {
	rw := c.Writer
	rw.Header().Set("Cache-Control", "no-cache")
	rw.Header().Set("Content-Type", "text/html; charset=UTF-8")
	rw.WriteHeader(http.StatusOK)
	if _, err := rw.Write(indexHTML); err != nil {
		log.Error().Err(err).Msg("cannot write index.html")
	}
}

func loadFile(path string) ([]byte, error) {
	data, err := legacyLookup(path)
	if err != nil {
		return nil, err
	}
	return replaceBytes(data), nil
}

// replaceBytes puts the path of the old UI where its build has /BASE_PATH.
func replaceBytes(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte("/BASE_PATH"), []byte(legacyPath()))
}

func parseIndex() ([]byte, error) {
	data, err := loadFile("index.html")
	if err != nil {
		return nil, fmt.Errorf("cannot find index.html: %w", err)
	}
	data = bytes.ReplaceAll(data, []byte("/web-config.js"), []byte(server.Config.Server.RootPath+"/web-config.js"))
	data = bytes.ReplaceAll(data, []byte(`"/assets/custom.css"`), []byte(`"`+legacyPath()+`/assets/custom.css"`))
	data = bytes.ReplaceAll(data, []byte(`"/assets/custom.js"`), []byte(`"`+legacyPath()+`/assets/custom.js"`))
	return data, nil
}

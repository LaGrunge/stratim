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

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
)

// basePathPlaceholder is what the build of web-next has where the root path
// goes: Vite builds it with base /BASE_PATH/. The server replaces it in its
// text files as they are served, as it does for the old UI.
const basePathPlaceholder = "/BASE_PATH"

// textTypes are the extensions of the files of web-next whose placeholder is
// replaced; the others are served as they are.
var textTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
}

// binaryTypes are the types of the other files web-next has, which the
// platform's table of types may not know.
var binaryTypes = map[string]string{
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".png":   "image/png",
	".ico":   "image/x-icon",
}

// nextFile is a file of web-next, its placeholder replaced.
type nextFile struct {
	data        []byte
	etag        string
	contentType string
}

// nextUI serves web-next: the files under assets/, which Vite names by
// their hash, are cached for a year; any other file that is there, e.g. a
// font of public/, is revalidated; any other path is a route of the app,
// answered with index.html, revalidated too.
type nextUI struct {
	fs       http.FileSystem
	rootPath string
	// files are the files read, by path; a file is read once.
	files sync.Map
	// index is index.html; nil when web-next has none.
	index *nextFile
}

func newNextUI(httpFS http.FileSystem, rootPath string) *nextUI {
	n := &nextUI{fs: httpFS, rootPath: rootPath}
	index, err := n.file("/index.html")
	if err != nil {
		log.Warn().Err(err).Msgf("web-next is not built: the old UI is served at %s%s/", rootPath, links.LegacyPath)
		return n
	}
	n.index = withCustomFiles(index, rootPath)
	return n
}

// The operator's own CSS and JS, which both UIs load when they are set.
const (
	customCSS = "/assets/custom.css"
	customJS  = "/assets/custom.js"
)

// withCustomFiles is index.html loading the operator's own CSS and JS, those
// of them that are set; as it is when none is.
func withCustomFiles(index *nextFile, rootPath string) *nextFile {
	data := index.data
	if server.Config.Server.CustomCSSFile != "" {
		data = insertBefore(data, "</head>", `<link rel="stylesheet" href="`+rootPath+customCSS+`">`)
	}
	if server.Config.Server.CustomJsFile != "" {
		data = insertBefore(data, "</body>", `<script src="`+rootPath+customJS+`"></script>`)
	}
	if bytes.Equal(data, index.data) {
		return index
	}
	sum := sha256.Sum256(data)
	return &nextFile{data: data, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, contentType: index.contentType}
}

// insertBefore puts the tag before the first end tag, or at the end without
// one.
func insertBefore(data []byte, end, tag string) []byte {
	i := bytes.Index(data, []byte(end))
	if i < 0 {
		return append(bytes.Clone(data), tag...)
	}
	out := make([]byte, 0, len(data)+len(tag))
	out = append(out, data[:i]...)
	out = append(out, tag...)
	return append(out, data[i:]...)
}

// serve answers the file or route of web-next with the name, its path under
// the root path.
func (n *nextUI) serve(c *gin.Context, name string) {
	name = path.Clean("/" + name)
	switch name {
	case customCSS:
		serveCustom(c, server.Config.Server.CustomCSSFile, "custom.css")
		return
	case customJS:
		serveCustom(c, server.Config.Server.CustomJsFile, "custom.js")
		return
	}
	if name == "/assets" || strings.HasPrefix(name, "/assets/") {
		f, err := n.file(name)
		if err != nil {
			c.Status(statusOf(err))
			return
		}
		n.write(c, f, "public, max-age=31536000, immutable")
		return
	}
	if name != "/" && name != "/index.html" {
		if f, err := n.file(name); err == nil {
			n.write(c, f, "no-cache")
			return
		}
	}
	if n.index == nil {
		c.Status(http.StatusNotFound)
		return
	}
	n.write(c, n.index, "no-cache")
}

// write answers the file, or 304 to a client that has it.
func (n *nextUI) write(c *gin.Context, f *nextFile, cacheControl string) {
	h := c.Writer.Header()
	h.Set("Cache-Control", cacheControl)
	h.Del("Expires")
	h.Del("Last-Modified")
	h.Set("ETag", f.etag)
	if matches(c.GetHeader("If-None-Match"), f.etag) {
		c.Status(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", f.contentType)
	c.Status(http.StatusOK)
	if c.Request.Method == http.MethodHead {
		return
	}
	if _, err := c.Writer.Write(f.data); err != nil {
		log.Debug().Err(err).Msgf("web-next: cannot write %s", c.Request.URL.Path)
	}
}

// file reads a file of web-next, once: a directory is none.
func (n *nextUI) file(name string) (*nextFile, error) {
	if cached, ok := n.files.Load(name); ok {
		if f, ok := cached.(*nextFile); ok {
			return f, nil
		}
	}
	file, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if stat, err := file.Stat(); err != nil {
		return nil, err
	} else if stat.IsDir() {
		return nil, fs.ErrNotExist
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(path.Ext(name))
	contentType, text := textTypes[ext]
	if text {
		data = bytes.ReplaceAll(data, []byte(basePathPlaceholder), []byte(n.rootPath))
	} else if contentType = binaryTypes[ext]; contentType == "" {
		if contentType = mime.TypeByExtension(ext); contentType == "" {
			contentType = "application/octet-stream"
		}
	}
	sum := sha256.Sum256(data)
	f := &nextFile{data: data, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, contentType: contentType}
	n.files.Store(name, f)
	return f, nil
}

// statusOf is the status of an error opening a file.
func statusOf(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// matches tells whether an If-None-Match header names the ETag: one of its
// tags, compared weakly, or *.
func matches(header, etag string) bool {
	etag = strings.TrimPrefix(etag, "W/")
	for tag := range strings.SplitSeq(header, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == etag || tag == "*" {
			return true
		}
	}
	return false
}

// serveCustom answers the operator's own file, or nothing when none is set,
// as the old UI does.
func serveCustom(c *gin.Context, file, name string) {
	c.Header("Cache-Control", "no-cache")
	if file != "" {
		http.ServeFile(c.Writer, c.Request, file)
		return
	}
	http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(nil))
}

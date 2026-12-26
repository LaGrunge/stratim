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
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
)

// nextBuild is a build of web-next as Vite makes it with base /BASE_PATH/.
var nextBuild = fstest.MapFS{
	"index.html": {Data: []byte(`<script type="module" src="/BASE_PATH/assets/index-abc123.js"></script>` +
		`<link rel="preload" href="/BASE_PATH/fonts/golos.woff2">`)},
	"assets/index-abc123.js":     {Data: []byte(`const base="/BASE_PATH/";fetch(base+"api/v2/meta")`)},
	"assets/index-abc123.css":    {Data: []byte(`@font-face{src:url(/BASE_PATH/fonts/golos.woff2)}`)},
	"assets/index-abc123.js.map": {Data: []byte(`{"file":"/BASE_PATH/x"}`)},
	"fonts/golos.woff2":          {Data: []byte("wOF2/BASE_PATH")},
	"icon.svg":                   {Data: []byte(`<svg id="next"/>`)},
}

// engine is the web engine of a server under the root path, with the build
// of web-next given; one that cannot be read if nil.
func engine(t *testing.T, next fstest.MapFS, rootPath string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	wasRoot, wasFS := server.Config.Server.RootPath, nextHTTPFS
	t.Cleanup(func() { server.Config.Server.RootPath, nextHTTPFS = wasRoot, wasFS })
	server.Config.Server.RootPath = rootPath
	if next == nil {
		nextHTTPFS = func() (http.FileSystem, error) { return nil, errors.New("no web-next root") }
	} else {
		nextHTTPFS = func() (http.FileSystem, error) { return http.FS(next), nil }
	}
	return New()
}

func get(e http.Handler, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func TestNextUIServesTheBuild(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			w := get(e, root+"/assets/index-abc123.js")
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, `const base="`+root+`/";fetch(base+"api/v2/meta")`, w.Body.String(), "the placeholder replaced")
			assert.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
			assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
			assert.NotEmpty(t, w.Header().Get("ETag"))

			css := get(e, root+"/assets/index-abc123.css")
			assert.Equal(t, `@font-face{src:url(`+root+`/fonts/golos.woff2)}`, css.Body.String())
			assert.Equal(t, "text/css; charset=utf-8", css.Header().Get("Content-Type"))
			assert.Equal(t, `{"file":"`+root+`/x"}`, get(e, root+"/assets/index-abc123.js.map").Body.String())

			font := get(e, root+"/fonts/golos.woff2")
			require.Equal(t, http.StatusOK, font.Code)
			assert.Equal(t, "wOF2/BASE_PATH", font.Body.String(), "a binary file as it is")
			assert.Equal(t, "font/woff2", font.Header().Get("Content-Type"))
			assert.Equal(t, "no-cache", font.Header().Get("Cache-Control"), "not named by its hash: revalidated")

			for _, route := range []string{"/", "/index.html", "/r/owner/name/p/12", "/r/owner/name.js/p/1", "/fonts/", "/main", "/nextcloud", "/cli/auth?port=8080", "/login?error=oauth_error"} {
				w := get(e, root+route)
				require.Equal(t, http.StatusOK, w.Code, route)
				assert.Equal(t, `<script type="module" src="`+root+`/assets/index-abc123.js"></script>`+
					`<link rel="preload" href="`+root+`/fonts/golos.woff2">`, w.Body.String(), route)
				assert.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"), route)
				assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"), route)
			}

			assert.Equal(t, http.StatusNotFound, get(e, root+"/assets/gone-123.js").Code, "a missing asset is not the app")
			assert.Equal(t, http.StatusNotFound, get(e, root+"/assets/").Code)
		})
	}
}

func TestNextUIOutsideTheRootPath(t *testing.T) {
	e := engine(t, nextBuild, "/ci")
	assert.Equal(t, http.StatusNotFound, get(e, "/other").Code)
	assert.Equal(t, http.StatusNotFound, get(e, "/cidr").Code)
}

// TestOldAddressesAreTheApp: the addresses of the UI there was before are
// no routes: the app tells there is no such page.
func TestOldAddressesAreTheApp(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			index := get(e, root+"/").Body.String()
			for _, old := range []string{"/legacy", "/legacy/", "/legacy/repos/5", "/repos/5/pipeline/3/2", "/admin", "/next/r/o/n/p/4", "/web-config.js", "/next//evil.example"} {
				w := get(e, root+old)
				assert.Equal(t, http.StatusOK, w.Code, old)
				assert.Equal(t, index, w.Body.String(), old)
				assert.Empty(t, w.Header().Get("Location"), old)
			}
			assert.Equal(t, http.StatusNotFound, get(e, root+"/assets/index-old.js").Code)
		})
	}
}

// TestIcon: the icon is at the URL the index links and at favicon.svg.
func TestIcon(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		e := engine(t, nextBuild, root)
		for _, icon := range []string{"/icon.svg", "/favicon.svg"} {
			w := get(e, root+icon)
			assert.Equal(t, http.StatusOK, w.Code, icon)
			assert.Equal(t, `<svg id="next"/>`, w.Body.String(), icon)
			assert.Contains(t, w.Header().Get("Content-Type"), "image/svg+xml", icon)
		}
	}
}

func TestNextUIRevalidates(t *testing.T) {
	e := engine(t, nextBuild, "")
	for _, target := range []string{"/assets/index-abc123.js", "/", "/fonts/golos.woff2"} {
		etag := get(e, target).Header().Get("ETag")
		require.NotEmpty(t, etag, target)
		w := get(e, target, "If-None-Match", etag)
		assert.Equal(t, http.StatusNotModified, w.Code, target)
		assert.Empty(t, w.Body.String(), target)
		assert.Equal(t, http.StatusOK, get(e, target, "If-None-Match", `"other"`).Code, target)
	}
	assert.Equal(t, get(e, "/").Header().Get("ETag"), get(e, "/some/route").Header().Get("ETag"), "a route is the index")
}

func TestNextUIStaysInsideItsFiles(t *testing.T) {
	e := engine(t, nextBuild, "")
	w := get(e, "/assets/../../../etc/passwd")
	assert.NotContains(t, w.Body.String(), "root:")
	w = get(e, "/%2e%2e/%2e%2e/etc/passwd")
	assert.NotContains(t, w.Body.String(), "root:")
}

func TestNextUIHead(t *testing.T) {
	e := engine(t, nextBuild, "")
	req := httptest.NewRequest(http.MethodHead, "/assets/index-abc123.js", nil)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
}

// TestWithoutTheNextUI: a server whose web-next is not built starts, and
// answers its pages with a 404 that tells why.
func TestWithoutTheNextUI(t *testing.T) {
	for name, next := range map[string]fstest.MapFS{
		"no files":  nil,
		"not built": {".gitkeep": {Data: []byte{}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := engine(t, next, "/ci")
			for _, target := range []string{"/ci", "/ci/", "/ci/login?error=x", "/ci/r/o/n/p/4", "/ci/favicon.svg", "/ci/assets/custom.css", "/ci/legacy/"} {
				w := get(e, target)
				assert.Equal(t, http.StatusNotFound, w.Code, target)
				assert.Contains(t, w.Body.String(), "without its web UI", target)
			}
		})
	}
}

// TestNextUIServesCustomFiles: the operator's own CSS and JS are served, and
// the index loads those that are set.
func TestNextUIServesCustomFiles(t *testing.T) {
	dir := t.TempDir()
	css := filepath.Join(dir, "custom.css")
	require.NoError(t, os.WriteFile(css, []byte("body{color:red}"), 0o600))
	wasCSS, wasJS := server.Config.Server.CustomCSSFile, server.Config.Server.CustomJsFile
	t.Cleanup(func() { server.Config.Server.CustomCSSFile, server.Config.Server.CustomJsFile = wasCSS, wasJS })
	server.Config.Server.CustomCSSFile, server.Config.Server.CustomJsFile = css, ""

	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			w := get(e, root+"/assets/custom.css")
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, "body{color:red}", w.Body.String())
			js := get(e, root+"/assets/custom.js")
			assert.Equal(t, http.StatusOK, js.Code, "none set: empty, not a 404")
			assert.Empty(t, js.Body.String())

			index := get(e, root+"/").Body.String()
			assert.Contains(t, index, `<link rel="stylesheet" href="`+root+`/assets/custom.css">`)
			assert.NotContains(t, index, "custom.js", "only the files that are set")
		})
	}

	server.Config.Server.CustomCSSFile = ""
	e := engine(t, nextBuild, "")
	assert.NotContains(t, get(e, "/").Body.String(), "custom", "none set: the index as it was built")
}

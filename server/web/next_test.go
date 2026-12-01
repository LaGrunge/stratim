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
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/web/links"
)

// nextBuild is a build of web-next as Vite makes it with base
// /BASE_PATH/next/.
var nextBuild = fstest.MapFS{
	"index.html": {Data: []byte(`<script type="module" src="/BASE_PATH/next/assets/index-abc123.js"></script>` +
		`<link rel="preload" href="/BASE_PATH/next/fonts/golos.woff2">`)},
	"assets/index-abc123.js":     {Data: []byte(`const base="/BASE_PATH/next/";fetch(base+"../api/v2/meta")`)},
	"assets/index-abc123.css":    {Data: []byte(`@font-face{src:url(/BASE_PATH/next/fonts/golos.woff2)}`)},
	"assets/index-abc123.js.map": {Data: []byte(`{"file":"/BASE_PATH/next/x"}`)},
	"fonts/golos.woff2":          {Data: []byte("wOF2/BASE_PATH")},
}

func nextEngine(t *testing.T, files fstest.MapFS, rootPath string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	e := gin.New()
	newNextUI(http.FS(files), rootPath).register(e)
	e.NoRoute(func(c *gin.Context) { c.String(http.StatusTeapot, "old UI") })
	return e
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
			e := nextEngine(t, nextBuild, root)

			w := get(e, root+"/next/assets/index-abc123.js")
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, `const base="`+root+`/next/";fetch(base+"../api/v2/meta")`, w.Body.String(), "the placeholder replaced")
			assert.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
			assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
			assert.NotEmpty(t, w.Header().Get("ETag"))

			css := get(e, root+"/next/assets/index-abc123.css")
			assert.Equal(t, `@font-face{src:url(`+root+`/next/fonts/golos.woff2)}`, css.Body.String())
			assert.Equal(t, "text/css; charset=utf-8", css.Header().Get("Content-Type"))
			assert.Equal(t, `{"file":"`+root+`/next/x"}`, get(e, root+"/next/assets/index-abc123.js.map").Body.String())

			font := get(e, root+"/next/fonts/golos.woff2")
			require.Equal(t, http.StatusOK, font.Code)
			assert.Equal(t, "wOF2/BASE_PATH", font.Body.String(), "a binary file as it is")
			assert.Equal(t, "font/woff2", font.Header().Get("Content-Type"))
			assert.Equal(t, "no-cache", font.Header().Get("Cache-Control"), "not named by its hash: revalidated")

			for _, route := range []string{"/next/", "/next/index.html", "/next/r/owner/name/p/12", "/next/r/owner/name.js/p/1", "/next/fonts/"} {
				w := get(e, root+route)
				require.Equal(t, http.StatusOK, w.Code, route)
				assert.Equal(t, `<script type="module" src="`+root+`/next/assets/index-abc123.js"></script>`+
					`<link rel="preload" href="`+root+`/next/fonts/golos.woff2">`, w.Body.String(), route)
				assert.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"), route)
				assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"), route)
			}

			w = get(e, root+"/next")
			assert.Equal(t, http.StatusMovedPermanently, w.Code)
			assert.Equal(t, root+"/next/", w.Header().Get("Location"))

			assert.Equal(t, http.StatusNotFound, get(e, root+"/next/assets/gone-123.js").Code, "a missing asset is not the app")
			assert.Equal(t, http.StatusNotFound, get(e, root+"/next/assets/").Code)
			assert.Equal(t, http.StatusTeapot, get(e, root+"/").Code, "the old UI keeps the rest")
			assert.Equal(t, http.StatusTeapot, get(e, root+"/nextcloud").Code)
		})
	}
}

func TestNextUIRevalidates(t *testing.T) {
	e := nextEngine(t, nextBuild, "")
	for _, target := range []string{"/next/assets/index-abc123.js", "/next/", "/next/fonts/golos.woff2"} {
		etag := get(e, target).Header().Get("ETag")
		require.NotEmpty(t, etag, target)
		w := get(e, target, "If-None-Match", etag)
		assert.Equal(t, http.StatusNotModified, w.Code, target)
		assert.Empty(t, w.Body.String(), target)
		assert.Equal(t, http.StatusOK, get(e, target, "If-None-Match", `"other"`).Code, target)
	}
	assert.Equal(t, get(e, "/next/").Header().Get("ETag"), get(e, "/next/some/route").Header().Get("ETag"), "a route is the index")
}

func TestNextUIStaysInsideItsFiles(t *testing.T) {
	e := nextEngine(t, nextBuild, "")
	w := get(e, "/next/assets/../../../etc/passwd")
	assert.NotContains(t, w.Body.String(), "root:")
	w = get(e, "/next/%2e%2e/%2e%2e/etc/passwd")
	assert.NotContains(t, w.Body.String(), "root:")
}

func TestNextUIHead(t *testing.T) {
	e := nextEngine(t, nextBuild, "")
	req := httptest.NewRequest(http.MethodHead, "/next/assets/index-abc123.js", nil)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, "text/javascript; charset=utf-8", w.Header().Get("Content-Type"))
}

func TestNextUINotBuilt(t *testing.T) {
	// none, or the .gitkeep of a clone that did not build it
	for _, files := range []fstest.MapFS{{}, {".gitkeep": {Data: []byte{}}}} {
		e := nextEngine(t, files, "")
		assert.Equal(t, http.StatusNotFound, get(e, "/next/").Code)
		assert.Equal(t, http.StatusNotFound, get(e, "/next/r/owner/name").Code)
		assert.Equal(t, http.StatusTeapot, get(e, "/").Code)
	}
}

func TestNewWithoutNextFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	was := nextHTTPFS
	t.Cleanup(func() { nextHTTPFS = was })
	t.Cleanup(func() { links.SetNextServed(true) })
	nextHTTPFS = func() (http.FileSystem, error) { return nil, errors.New("no web-next root") }

	e, err := New()
	require.NoError(t, err, "the server starts without web-next")
	w := get(e, "/next/")
	assert.Equal(t, http.StatusOK, w.Code, "the old UI answers its paths")
	assert.NotContains(t, w.Body.String(), "/next/assets/", "not web-next")
	assert.Equal(t, http.StatusOK, get(e, "/").Code, "the old UI")
	assert.False(t, links.NextServed(), "commit statuses link to the old UI")
}

func TestNewTellsWhetherTheNextUIIsServed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	was := nextHTTPFS
	t.Cleanup(func() {
		nextHTTPFS = was
		links.SetNextServed(true)
	})

	for _, tt := range []struct {
		name   string
		files  fstest.MapFS
		served bool
	}{
		{"built", nextBuild, true},
		{"not built", fstest.MapFS{".gitkeep": {Data: []byte{}}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			links.SetNextServed(!tt.served)
			nextHTTPFS = func() (http.FileSystem, error) { return http.FS(tt.files), nil }
			_, err := New()
			require.NoError(t, err)
			assert.Equal(t, tt.served, links.NextServed())
		})
	}
}

func TestNewServesTheNextUI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e, err := New()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, get(e, "/next/").Code)
	assert.Equal(t, http.StatusOK, get(e, "/").Code, "the old UI")
}

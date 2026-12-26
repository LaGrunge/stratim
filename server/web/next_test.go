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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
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

// legacyBuild is a build of the old UI, made with base /BASE_PATH.
var legacyBuild = fstest.MapFS{
	"index.html": {Data: []byte(`<script src="/web-config.js"></script>` +
		`<script type="module" src="/BASE_PATH/assets/index-old.js"></script>` +
		`<link rel="stylesheet" href="/assets/custom.css">`)},
	"assets/index-old.js":                {Data: []byte(`import("/BASE_PATH/assets/chunk.js")`)},
	"favicons/favicon-light-default.svg": {Data: []byte(`<svg/>`)},
}

// engine is the web engine of a server under the root path, with the
// builds given.
func engine(t *testing.T, next fstest.MapFS, rootPath string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	wasRoot, wasNext, wasFS, wasLookup := server.Config.Server.RootPath, nextHTTPFS, legacyHTTPFS, legacyLookup
	t.Cleanup(func() {
		server.Config.Server.RootPath, nextHTTPFS, legacyHTTPFS, legacyLookup = wasRoot, wasNext, wasFS, wasLookup
		links.SetNextServed(true)
	})
	server.Config.Server.RootPath = rootPath
	legacyHTTPFS = func() (http.FileSystem, error) { return http.FS(legacyBuild), nil }
	legacyLookup = func(name string) ([]byte, error) {
		f, err := http.FS(legacyBuild).Open("/" + name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(f)
	}
	if next == nil {
		nextHTTPFS = func() (http.FileSystem, error) { return nil, errors.New("no web-next root") }
	} else {
		nextHTTPFS = func() (http.FileSystem, error) { return http.FS(next), nil }
	}
	e, err := New()
	require.NoError(t, err)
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
			e := engine(t, nextBuild, root)
			assert.True(t, links.NextServed())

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

func TestOldNextLinksLeadToTheRoot(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			for target, want := range map[string]string{
				root + "/next":                               root + "/",
				root + "/next/":                              root + "/",
				root + "/next/r/o/n/p/4?workflow=2":          root + "/r/o/n/p/4?workflow=2",
				root + "/next//evil.example/x":               root + "/evil.example/x",
				root + "/next/r/o%2Fx/n/p/1":                 root + "/r/o/x/n/p/1",
				root + "/next/pipelines?repo=o%2Fn&status=x": root + "/pipelines?repo=o%2Fn&status=x",
			} {
				w := get(e, target)
				assert.Equal(t, http.StatusMovedPermanently, w.Code, target)
				assert.Equal(t, want, w.Header().Get("Location"), target)
			}
		})
	}
}

// TestRedirectsKeepToThisServer checks every redirect leads to a path of this
// server: one leading slash, never //host or /\host.
func TestRedirectsKeepToThisServer(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			for _, tt := range []struct {
				target, want string
				code         int
			}{
				{root + "/next//evil.com", root + "/evil.com", http.StatusMovedPermanently},
				{root + "/next///evil.com/a", root + "/evil.com/a", http.StatusMovedPermanently},
				{root + "/next/%2F%2Fevil.com", root + "/evil.com", http.StatusMovedPermanently},
				{root + "/next/%2F%2Fevil.com?x=1", root + "/evil.com?x=1", http.StatusMovedPermanently},
				{root + "/next/../../evil.com", root + "/evil.com", http.StatusMovedPermanently},
				{root + "/repos//evil.com", root + "/legacy/repos/evil.com", http.StatusFound},
				{root + "/repos/%2F%2Fevil.com", root + "/legacy/repos/evil.com", http.StatusFound},
				{root + `/next/\evil.com`, "", http.StatusBadRequest},
				{root + "/next/%5Cevil.com", "", http.StatusBadRequest},
				{root + "/next/%5C%5Cevil.com", "", http.StatusBadRequest},
				{root + "/repos/%5Cevil.com", "", http.StatusBadRequest},
				{root + "/next/a%09b", "", http.StatusBadRequest},
				{root + "/next/a%0Ab", "", http.StatusBadRequest},
				{root + "/next/a%0D%0ALocation:%20x", "", http.StatusBadRequest},
				{root + "/next/a%7Fb", "", http.StatusBadRequest},
			} {
				w := get(e, tt.target)
				assert.Equal(t, tt.code, w.Code, tt.target)
				location := w.Header().Get("Location")
				assert.Equal(t, tt.want, location, tt.target)
				if location != "" {
					assert.True(t, strings.HasPrefix(location, "/"), tt.target)
					assert.False(t, strings.HasPrefix(location, "//") || strings.HasPrefix(location, `/\`), tt.target)
				}
			}
		})
	}
}

func TestRedirectLocation(t *testing.T) {
	for _, tt := range []struct{ to, rest, query, want string }{
		{"", "", "", "/"},
		{"", "/", "", "/"},
		{"", "//evil.com", "", "/evil.com"},
		{"", "///evil.com/", "", "/evil.com/"},
		{"", "/a/../../evil.com", "", "/evil.com"},
		{"", "/r/o/n/p/1", "workflow=2", "/r/o/n/p/1?workflow=2"},
		{"/legacy", "//evil.com", "", "/legacy/evil.com"},
		{"/ci/legacy", "/repos/5/", "", "/ci/legacy/repos/5/"},
		{"/ci", "/../../evil.com", "", "/ci/evil.com"},
		{"/ci", "", "a=b", "/ci/?a=b"},
	} {
		got := redirectLocation(tt.to, tt.rest, tt.query)
		assert.Equal(t, tt.want, got, "%q %q", tt.to, tt.rest)
	}
}

func TestOldUIIsAtLegacy(t *testing.T) {
	for _, root := range []string{"", "/ci"} {
		t.Run("root "+root, func(t *testing.T) {
			e := engine(t, nextBuild, root)
			legacy := root + "/legacy"

			for _, route := range []string{"/", "/repos/5/pipeline/3", "/admin", "/login"} {
				w := get(e, legacy+route)
				require.Equal(t, http.StatusOK, w.Code, route)
				assert.Equal(t, `<script src="`+root+`/web-config.js"></script>`+
					`<script type="module" src="`+legacy+`/assets/index-old.js"></script>`+
					`<link rel="stylesheet" href="`+legacy+`/assets/custom.css">`, w.Body.String(), route)
			}
			w := get(e, legacy)
			assert.Equal(t, http.StatusMovedPermanently, w.Code)
			assert.Equal(t, legacy+"/", w.Header().Get("Location"))

			assert.Equal(t, `import("`+legacy+`/assets/chunk.js")`, get(e, legacy+"/assets/index-old.js").Body.String())
			assert.Equal(t, http.StatusOK, get(e, legacy+"/favicons/favicon-light-default.svg").Code)
			// the icon at the root is the new UI's own, at the URL its index links and at favicon.svg
			for _, icon := range []string{"/icon.svg", "/favicon.svg"} {
				w = get(e, root+icon)
				assert.Equal(t, http.StatusOK, w.Code, icon)
				assert.Equal(t, `<svg id="next"/>`, w.Body.String(), icon)
				assert.Contains(t, w.Header().Get("Content-Type"), "image/svg+xml", icon)
			}
			// without the new UI, the old UI's
			w = get(engine(t, fstest.MapFS{}, root), root+"/favicon.svg")
			assert.Equal(t, http.StatusFound, w.Code)
			assert.Equal(t, legacy+"/favicons/favicon-light-default.svg", w.Header().Get("Location"))

			for target, want := range map[string]string{
				root + "/repos/5/pipeline/3/2": legacy + "/repos/5/pipeline/3/2",
				root + "/repos":                legacy + "/repos",
				root + "/admin/settings":       legacy + "/admin/settings",
				root + "/user/bot-tokens":      legacy + "/user/bot-tokens",
				root + "/org/octo/x":           legacy + "/org/octo/x",
				root + "/orgs/7/settings":      legacy + "/orgs/7/settings",
				root + "/repos//evil.example":  legacy + "/repos/evil.example",
			} {
				w := get(e, target)
				assert.Equal(t, http.StatusFound, w.Code, target)
				assert.Equal(t, want, w.Header().Get("Location"), target)
			}
		})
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

func TestWithoutTheNextUI(t *testing.T) {
	for name, next := range map[string]fstest.MapFS{
		"no files":  nil,
		"not built": {".gitkeep": {Data: []byte{}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := engine(t, next, "/ci")
			assert.False(t, links.NextServed(), "links lead to the old UI")
			for target, want := range map[string]string{
				"/ci/":              "/ci/legacy/",
				"/ci":               "/ci/legacy/",
				"/ci/r/o/n/p/4?x=1": "/ci/legacy/r/o/n/p/4?x=1",
				"/ci/login?error=x": "/ci/legacy/login?error=x",
			} {
				w := get(e, target)
				assert.Equal(t, http.StatusFound, w.Code, target)
				assert.Equal(t, want, w.Header().Get("Location"), target)
			}
			assert.Equal(t, http.StatusOK, get(e, "/ci/legacy/").Code, "the old UI")
		})
	}
}

func TestNewServesTheBuilds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e, err := New()
	if err != nil {
		t.Skip("the old UI is not built:", err)
	}
	t.Cleanup(func() { links.SetNextServed(true) })
	assert.Equal(t, http.StatusOK, get(e, "/legacy/").Code, "the old UI")
}

// TestLegacyPagesMatchTheOldRouter: every top-level page of the old UI's
// router is sent on to it under /legacy, so its bookmarks keep working.
func TestLegacyPagesMatchTheOldRouter(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	src, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "web", "src", "router.ts"))
	require.NoError(t, err, "the router of the old UI")
	// the top-level routes, as indented in its routes array
	top := regexp.MustCompile(`(?m)^ {4}path: '(/[^'/:]+)`)
	var pages []string
	for _, m := range top.FindAllStringSubmatch(string(src), -1) {
		pages = append(pages, m[1])
	}
	require.NotEmpty(t, pages, "the routes are found")
	for _, page := range pages {
		// the new UI has this one at the same address
		if page == "/cli" || page == "/login" {
			assert.NotContains(t, legacyPages, page)
			continue
		}
		assert.Contains(t, legacyPages, page, "a top-level page of the old UI that legacyPages does not send on")
	}
}

// TestNextUIServesCustomFiles: the operator's own CSS and JS are served at
// the root as well, and the new UI's index loads those that are set.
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

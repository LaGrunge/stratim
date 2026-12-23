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
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

//go:embed download_login.html
var downloadLoginHTML string

var downloadLoginPage = template.Must(template.New("download_login").Parse(downloadLoginHTML))

// maxFileNameShown is the most characters of the name of a file the page has.
const maxFileNameShown = 200

// forgeLogin is a way to log in: with a forge.
type forgeLogin struct {
	Name, URL string
}

// OutputFileReader lets requests for a file of an output through, as
// OutputsReader does. A browser without a login that opens the link of one it
// may not read without is given a page to log in from, which leads back to the
// file: the same page whether there is such a file or not.
func OutputFileReader(public bool) gin.HandlerFunc {
	reader := OutputsReader(public)
	return func(c *gin.Context) {
		if session.User(c) != nil || !strings.Contains(c.GetHeader("Accept"), "text/html") || (public && readableByGuest(c)) {
			reader(c)
			return
		}
		writeDownloadLogin(c)
	}
}

// readableByGuest tells whether the step of the request is there to read for
// anybody.
func readableByGuest(c *gin.Context) bool {
	id, err := strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil {
		return false
	}
	_, err = readableStep(c.Request.Context(), c, id)
	return err == nil
}

func writeDownloadLogin(c *gin.Context) {
	forges, err := store.FromContext(c).ForgeList(&model.ListOptionsWithAll{All: true})
	if err != nil {
		writeV2Error(c, err)
		return
	}
	file, err := wildcardOf(c)
	if err != nil {
		writeV2Error(c, badRequest("path: %s", err))
		return
	}
	// where the login leads back to: this address, with what it knows of
	back := c.Request.URL.EscapedPath()
	if attempt := c.Query("attempt"); attempt != "" {
		back += "?" + url.Values{"attempt": {attempt}}.Encode()
	}
	data := struct {
		Root, File string
		Logins     []forgeLogin
	}{Root: server.Config.Server.RootPath, File: shownName(file)}
	for _, f := range forges {
		data.Logins = append(data.Logins, forgeLogin{
			Name: forgeName(f, forges),
			URL: data.Root + "/authorize?" + url.Values{
				"forge_id": {strconv.FormatInt(f.ID, 10)}, returnToParam: {back},
			}.Encode(),
		})
	}
	var page bytes.Buffer
	if err := downloadLoginPage.Execute(&page, data); err != nil {
		writeV2Error(c, err)
		return
	}
	h := c.Writer.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept, Cookie")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "same-origin")
	apiv2.WritePage(c, http.StatusUnauthorized, page.Bytes())
}

// shownName is the last part of the path of a file, for a page: it is whatever
// the link has.
func shownName(file string) string {
	name := []rune(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, path.Base(file)))
	if len(name) > maxFileNameShown {
		return string(name[:maxFileNameShown]) + "…"
	}
	return string(name)
}

var forgeNames = map[model.ForgeType]string{
	model.ForgeTypeGithub:              "GitHub",
	model.ForgeTypeGitlab:              "GitLab",
	model.ForgeTypeGitea:               "Gitea",
	model.ForgeTypeForgejo:             "Forgejo",
	model.ForgeTypeBitbucket:           "Bitbucket",
	model.ForgeTypeBitbucketDatacenter: "Bitbucket Data Center",
}

// forgeName names a forge, with its host if others are of the same type.
func forgeName(f *model.Forge, all []*model.Forge) string {
	name := forgeNames[f.Type]
	alone := !slices.ContainsFunc(all, func(o *model.Forge) bool { return o.ID != f.ID && o.Type == f.Type })
	if name != "" && alone {
		return name
	}
	host := f.URL
	if u, err := url.Parse(f.URL); err == nil && u.Host != "" {
		host = u.Host
	}
	switch {
	case name == "" && host == "":
		return "forge " + strconv.FormatInt(f.ID, 10)
	case name == "" || host == "":
		return name + host
	}
	return name + " (" + host + ")"
}

const (
	// returnToParam names where a login leads to once it is done, in the
	// request that starts it and in its state.
	returnToParam = "return_to"
	// The state goes to the forge and back in an address.
	maxReturnTo = 4096
)

// returnTo is where a login leads to: the address asked for if it is one of
// this server, its path with a query, else the first page.
func returnTo(asked string) string {
	root := server.Config.Server.RootPath
	if !isOwnAddress(asked, root) {
		return root + "/"
	}
	return asked
}

func isOwnAddress(address, root string) bool {
	// a browser reads a \ as a /, passes over a line break, and takes what
	// comes after two slashes for a host
	if len(address) > maxReturnTo || !strings.HasPrefix(address, "/") || strings.HasPrefix(address, "//") ||
		strings.ContainsFunc(address, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }) {
		return false
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") {
		return false
	}
	clean := path.Clean(u.Path)
	return clean == root || strings.HasPrefix(clean, root+"/")
}

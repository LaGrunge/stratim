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

package fixtures

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Handler returns an http.Handler that is capable of handling a variety of mock
// Bitbucket requests and returning mock responses.
func Handler() http.Handler {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	e.GET("/api/v3/repos/:owner/:name", getRepo)
	e.GET("/api/v3/repos/:owner/:name/pulls", getPulls)
	e.GET("/api/v3/repos/:owner/:name/pulls/:number", getPull)
	e.GET("/api/v3/repositories/:id", getRepoByID)
	e.GET("/api/v3/orgs/:org/memberships/:user", getMembership)
	e.GET("/api/v3/user/memberships/orgs/:org", getMembership)

	return e
}

func getPulls(c *gin.Context) {
	if c.Query("state") == "closed" {
		if c.Query("sort") != "updated" || c.Query("direction") != "desc" {
			c.String(http.StatusBadRequest, "")
			return
		}
		c.Header("X-RateLimit-Limit", "5000")
		c.Header("X-RateLimit-Remaining", "4321")
		c.Header("X-RateLimit-Reset", "1796117400")
		if c.Query("page") == "1" {
			c.Header("Link", `<https://api.github.com/repos/octocat/paged/pulls?page=2>; rel="next"`)
		}
		c.String(http.StatusOK, "["+pullPayloads["3"]+","+pullPayloads["2"]+"]")
		return
	}
	if c.Param("name") == "paged" && c.Query("page") == "1" {
		c.Header("Link", `<https://api.github.com/repos/octocat/paged/pulls?page=2>; rel="next"`)
	}
	c.String(http.StatusOK, pullsPayload)
}

// pullPayloads are the pull requests told by number.
var pullPayloads = map[string]string{
	"1": `{"number": 1, "title": "Open", "state": "open", "head": {"sha": "a1"}, "updated_at": "2026-12-01T09:30:00Z"}`,
	"2": `{"number": 2, "title": "Closed", "state": "closed", "merged": false, "closed_at": "2026-12-01T09:30:00Z"}`,
	"3": `{"number": 3, "title": "Merged", "state": "closed", "merged": true, "closed_at": "2026-12-01T09:30:00Z", "merged_at": "2026-12-01T09:30:00Z"}`,
	"4": `{"number": 4, "title": "Machine", "state": "open", "user": {"login": "Copilot", "type": "Bot"}}`,
}

func getPull(c *gin.Context) {
	if payload, ok := pullPayloads[c.Param("number")]; ok {
		c.String(http.StatusOK, payload)
		return
	}
	if code, err := strconv.Atoi(c.Param("number")); err == nil && http.StatusText(code) != "" {
		c.String(code, `{"message": "no"}`)
		return
	}
	c.String(http.StatusNotFound, "")
}

var pullsPayload = `
[
	{
		"number": 412,
		"title": "Fix join pushdown",
		"draft": true,
		"html_url": "https://github.com/octocat/Hello-World/pull/412",
		"created_at": "2026-11-29T10:00:00Z",
		"updated_at": "2026-12-01T09:30:00Z",
		"user": {"login": "leonid", "avatar_url": "https://avatars.example.test/u/1"},
		"head": {"ref": "feat/join", "sha": "3f2a1c9aaaabbbbccccddddeeeeffff000011112"},
		"base": {"ref": "main", "sha": "0000", "repo": {"id": 5}}
	},
	{
		"number": 7,
		"title": "Bare"
	}
]
`

func getRepo(c *gin.Context) {
	switch c.Param("name") {
	case "repo_not_found":
		c.String(http.StatusNotFound, "")
	default:
		c.String(http.StatusOK, repoPayload)
	}
}

func getRepoByID(c *gin.Context) {
	switch c.Param("id") {
	case "429":
		c.String(http.StatusTooManyRequests, `{"message": "no"}`)
	case "repo_not_found":
		c.String(http.StatusNotFound, "")
	default:
		c.String(http.StatusOK, repoPayload)
	}
}

func getMembership(c *gin.Context) {
	switch c.Param("org") {
	case "org_not_found":
		c.String(http.StatusNotFound, "")
	case "github":
		c.String(http.StatusOK, membershipIsMemberPayload)
	default:
		c.String(http.StatusOK, membershipIsOwnerPayload)
	}
}

var repoPayload = `
{
	"id": 5,
	"owner": {
		"login": "octocat",
		"avatar_url": "https://github.com/images/error/octocat_happy.gif"
	},
	"name": "Hello-World",
	"full_name": "octocat/Hello-World",
	"private": true,
	"html_url": "https://github.com/octocat/Hello-World",
	"clone_url": "https://github.com/octocat/Hello-World.git",
	"language": null,
	"permissions": {
		"admin": true,
		"push": true,
		"pull": true
	}
}
`

var membershipIsOwnerPayload = `
{
	"url": "https://api.github.com/orgs/octocat/memberships/octocat",
	"state": "active",
	"role": "admin",
	"organization_url": "https://api.github.com/orgs/octocat",
	"user": {
		"login": "octocat",
		"id": 5555555,
		"avatar_url": "https://github.com/images/error/octocat_happy.gif",
		"gravatar_id": "",
		"url": "https://api.github.com/users/octocat",
		"html_url": "https://github.com/octocat",
		"followers_url": "https://api.github.com/users/octocat/followers",
		"following_url": "https://api.github.com/users/octocat/following{/other_user}",
		"gists_url": "https://api.github.com/users/octocat/gists{/gist_id}",
		"starred_url": "https://api.github.com/users/octocat/starred{/owner}{/repo}",
		"subscriptions_url": "https://api.github.com/users/octocat/subscriptions",
		"organizations_url": "https://api.github.com/users/octocat/orgs",
		"repos_url": "https://api.github.com/users/octocat/repos",
		"events_url": "https://api.github.com/users/octocat/events{/privacy}",
		"received_events_url": "https://api.github.com/users/octocat/received_events",
		"type": "User",
		"site_admin": false
	},
	"organization": {
		"login": "octocat",
		"id": 5555556,
		"url": "https://api.github.com/orgs/octocat",
		"repos_url": "https://api.github.com/orgs/octocat/repos",
		"events_url": "https://api.github.com/orgs/octocat/events",
		"hooks_url": "https://api.github.com/orgs/octocat/hooks",
		"issues_url": "https://api.github.com/orgs/octocat/issues",
		"members_url": "https://api.github.com/orgs/octocat/members{/member}",
		"public_members_url": "https://api.github.com/orgs/octocat/public_members{/member}",
		"avatar_url": "https://github.com/images/error/octocat_happy.gif",
		"description": ""
	}
}
`

var membershipIsMemberPayload = `
{
	"url": "https://api.github.com/orgs/github/memberships/octocat",
	"state": "active",
	"role": "member",
	"organization_url": "https://api.github.com/orgs/github",
	"user": {
		"login": "octocat",
		"id": 5555555,
		"avatar_url": "https://github.com/images/error/octocat_happy.gif",
		"gravatar_id": "",
		"url": "https://api.github.com/users/octocat",
		"html_url": "https://github.com/octocat",
		"followers_url": "https://api.github.com/users/octocat/followers",
		"following_url": "https://api.github.com/users/octocat/following{/other_user}",
		"gists_url": "https://api.github.com/users/octocat/gists{/gist_id}",
		"starred_url": "https://api.github.com/users/octocat/starred{/owner}{/repo}",
		"subscriptions_url": "https://api.github.com/users/octocat/subscriptions",
		"organizations_url": "https://api.github.com/users/octocat/orgs",
		"repos_url": "https://api.github.com/users/octocat/repos",
		"events_url": "https://api.github.com/users/octocat/events{/privacy}",
		"received_events_url": "https://api.github.com/users/octocat/received_events",
		"type": "User",
		"site_admin": false
	},
	"organization": {
		"login": "octocat",
		"id": 5555557,
		"url": "https://api.github.com/orgs/github",
		"repos_url": "https://api.github.com/orgs/github/repos",
		"events_url": "https://api.github.com/orgs/github/events",
		"hooks_url": "https://api.github.com/orgs/github/hooks",
		"issues_url": "https://api.github.com/orgs/github/issues",
		"members_url": "https://api.github.com/orgs/github/members{/member}",
		"public_members_url": "https://api.github.com/orgs/github/public_members{/member}",
		"avatar_url": "https://github.com/images/error/octocat_happy.gif",
		"description": ""
	}
}
`

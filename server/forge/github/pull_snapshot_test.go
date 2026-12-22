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

package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type graphQuery struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// graphServer is a client of a GitHub whose GraphQL API answers with answer.
func graphServer(t *testing.T, answer func(http.ResponseWriter, graphQuery)) *client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/graphql", r.URL.Path)
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		var q graphQuery
		if assert.NoError(t, json.NewDecoder(r.Body).Decode(&q)) {
			answer(w, q)
		}
	}))
	t.Cleanup(srv.Close)
	return &client{API: srv.URL + "/", url: srv.URL}
}

var (
	graphUserModel = &model.User{AccessToken: "token"}
	graphRepoModel = &model.Repo{Owner: "acme", Name: "engine", ForgeRemoteID: "77"}
)

func unixAt(hour, minute int) int64 {
	return time.Date(2026, 12, 20, hour, minute, 0, 0, time.UTC).Unix()
}

func TestPullSnapshots(t *testing.T) {
	recorded, err := os.ReadFile("fixtures/graphql_snapshots.json")
	require.NoError(t, err)
	c := graphServer(t, func(w http.ResponseWriter, q graphQuery) {
		assert.Equal(t, map[string]any{"owner": "acme", "name": "engine"}, q.Variables)
		for _, number := range []int{412, 413, 414} {
			assert.Contains(t, q.Query, fmt.Sprintf("p%d:pullRequest(number:%d)", number, number))
		}
		_, _ = w.Write(recorded)
	})

	told, budget, err := c.PullSnapshots(t.Context(), graphUserModel, graphRepoModel, []int64{412, 413, 414})
	require.NoError(t, err, "one that is not there and a reviewer not told are no errors")
	assert.Equal(t, forge_types.CallBudget{Limit: 5000, Left: 4321, Reset: time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC), Calls: 1}, budget)
	require.Len(t, told, 2)

	user := func(login string) forge_types.PullUser {
		return forge_types.PullUser{Login: login, Avatar: "https://avatars.example.com/" + login}
	}
	ann, bob, cat := user("ann"), user("bob"), user("cat")
	copilot := forge_types.PullUser{Login: "copilot[bot]", Avatar: "https://avatars.example.com/copilot", Bot: true}
	team := forge_types.PullReviewer{PullUser: forge_types.PullUser{Login: "acme/storage", Avatar: "https://avatars.example.com/t"}, Team: true}
	asked := func(kind forge_types.PullEventKind, minute int, who forge_types.PullReviewer) forge_types.PullEvent {
		return forge_types.PullEvent{Kind: kind, At: unixAt(8, minute), Actor: ann, Subject: who}
	}
	assert.Equal(t, &forge_types.PullSnapshot{
		PullRequest: forge_types.PullRequest{
			PullRequest: model.PullRequest{
				Index: "412", Title: "Read ahead", Author: "ann", HeadSHA: "aaaa412", SourceBranch: "read-ahead", TargetBranch: "main",
				URL: "https://github.example.com/acme/engine/pull/412", CreatedAt: unixAt(8, 0), UpdatedAt: unixAt(15, 0),
			},
			State: model.PullOpen, BaseRepoID: "77", Partial: true,
		},
		HeadCommittedAt: unixAt(7, 30),
		PullMerge:       forge_types.PullMerge{Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateBehind},
		Requested:       []forge_types.PullReviewer{{PullUser: bob}, team, {PullUser: copilot}},
		Events: []forge_types.PullEvent{
			asked(forge_types.PullEventRequested, 1, forge_types.PullReviewer{PullUser: bob}),
			asked(forge_types.PullEventRequested, 1, team),
			asked(forge_types.PullEventRequested, 2, forge_types.PullReviewer{PullUser: user("dan")}),
			asked(forge_types.PullEventUnrequested, 3, forge_types.PullReviewer{PullUser: user("dan")}),
			{Kind: forge_types.PullEventComment, At: unixAt(9, 0), Actor: user("eve"), Body: "<!-- ci-report -->\nall green"},
			{
				Kind: forge_types.PullEventReview, At: unixAt(10, 0), Actor: cat, Body: "fine", Maintainer: true,
				State: model.PullReviewDismissed, Dismissed: model.PullReviewApproved,
			},
			{Kind: forge_types.PullEventReview, At: unixAt(12, 0), State: model.PullReviewApproved}, // of a deleted account
			{Kind: forge_types.PullEventForcePush, At: unixAt(13, 0), Actor: ann},
			{Kind: forge_types.PullEventReview, At: unixAt(14, 0), Actor: cat, State: model.PullReviewChangesRequested, Maintainer: true},
		},
		Threads: []forge_types.PullThread{
			{
				ID: "T_1", Path: "src/read.cc", Line: 17, URL: "https://github.example.com/acme/engine/pull/412#discussion_r1", Total: 1,
				Comments: []forge_types.PullComment{{Author: cat, At: unixAt(14, 0)}},
			},
			{
				ID: "T_2", Path: "src/old.cc", URL: "https://github.example.com/acme/engine/pull/412#discussion_r3", Total: 1,
				Resolved: true, ResolvedBy: "ann", Comments: []forge_types.PullComment{{At: unixAt(12, 0)}},
			},
		},
	}, told[0], "what is not published yet is not told")

	merged := told[1]
	assert.Equal(t, model.PullMerged, merged.State)
	assert.Equal(t, "dependabot[bot]", merged.Author, "the login REST tells")
	assert.True(t, merged.AuthorBot)
	assert.Equal(t, unixAt(16, 0), merged.MergedAt)
	assert.Zero(t, merged.HeadCommittedAt, "the commit told is not the head")
	assert.Equal(t, forge_types.PullMerge{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown, BaseGone: true}, merged.PullMerge,
		"the merge state tells nothing while it is not known whether it merges")
}

const noThreads = `"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[]}`

func snapshotJSON(number int64) string {
	return fmt.Sprintf(`"p%d":{"number":%d,"state":"OPEN","timelineItems":{"nodes":[]},%s}`, number, number, noThreads)
}

func numbersOf(told []*forge_types.PullSnapshot) (numbers []string) {
	for _, s := range told {
		numbers = append(numbers, string(s.Index))
	}
	return numbers
}

func TestPullSnapshotsPages(t *testing.T) {
	const comments = `"comments":{"totalCount":1,"nodes":[{"publishedAt":"2026-12-20T10:00:00Z"}]}`
	c := graphServer(t, func(w http.ResponseWriter, q graphQuery) {
		cursor, _ := q.Variables["cursor"].(string)
		switch {
		case strings.Contains(q.Query, "p1:"):
			fmt.Fprint(w, `{"data":{"repository":{"databaseId":77},"pulls":{"p1":{"number":1,"state":"OPEN",
"timelineItems":{"pageInfo":{"hasPreviousPage":true,"startCursor":"e1"},"nodes":[{"__typename":"IssueComment","body":"c"}]},
"reviewThreads":{"pageInfo":{"hasNextPage":true,"endCursor":"t1"},"nodes":[{"id":"A",`+comments+`}]}}}}}`)
		case strings.Contains(q.Query, "reviewThreads"):
			assert.Equal(t, "t1", cursor)
			fmt.Fprint(w, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"B",`+comments+`}]}}}}}`)
		default:
			more := map[string]string{"e1": `"hasPreviousPage":true,"startCursor":"e2"},"nodes":[{"__typename":"IssueComment","body":"b"}]`, "e2": `"hasPreviousPage":false},"nodes":[{"__typename":"IssueComment","body":"a"}]`}
			fmt.Fprint(w, `{"data":{"repository":{"pullRequest":{"timelineItems":{"pageInfo":{`+more[cursor]+`}}}}}`)
		}
	})
	told, budget, err := c.PullSnapshots(t.Context(), graphUserModel, graphRepoModel, []int64{1})
	require.NoError(t, err)
	require.Len(t, told, 1)
	assert.EqualValues(t, 4, budget.Calls)
	require.Len(t, told[0].Threads, 2)
	assert.Equal(t, "B", told[0].Threads[1].ID)
	bodies := ""
	for _, e := range told[0].Events {
		bodies += e.Body
	}
	assert.Equal(t, "abc", bodies, "the oldest first")
}

func TestPullSnapshotsTooHeavy(t *testing.T) {
	asked := 0
	c := graphServer(t, func(w http.ResponseWriter, q graphQuery) {
		asked++
		if strings.Count(q.Query, ":pullRequest(") > 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var pulls []string
		for n := int64(1); n <= 8; n++ {
			if strings.Contains(q.Query, fmt.Sprintf("p%d:", n)) {
				pulls = append(pulls, snapshotJSON(n))
			}
		}
		fmt.Fprintf(w, `{"data":{"repository":{"databaseId":77},"pulls":{%s}}}`, strings.Join(pulls, ","))
	})
	told, _, err := c.PullSnapshots(t.Context(), graphUserModel, graphRepoModel, []int64{1, 2, 3, 4, 5, 6, 7, 8})
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "2", "3", "4", "5", "6", "7", "8"}, numbersOf(told))
	assert.Equal(t, 7, asked)

	asked = 0
	down := graphServer(t, func(w http.ResponseWriter, _ graphQuery) {
		asked++
		w.WriteHeader(http.StatusBadGateway)
	})
	_, _, err = down.PullSnapshots(t.Context(), graphUserModel, graphRepoModel, []int64{1, 2, 3, 4, 5, 6, 7, 8})
	require.ErrorIs(t, err, errTooHeavy)
	assert.Equal(t, 4, asked, "GitHub that is down is not asked for each")
}

func TestPullSnapshotsErrors(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute).Truncate(time.Second)
	limited := func(w http.ResponseWriter) {
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset.Unix()))
	}
	for name, test := range map[string]struct {
		answer func(http.ResponseWriter)
		check  func(*testing.T, []*forge_types.PullSnapshot, error)
	}{
		"the limit, told with a 200": {
			func(w http.ResponseWriter) {
				limited(w)
				_, _ = io.WriteString(w, `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`)
			},
			func(t *testing.T, _ []*forge_types.PullSnapshot, err error) {
				require.ErrorIs(t, err, forge_types.ErrRateLimited)
				var limit *forge_types.RateLimitError
				require.ErrorAs(t, err, &limit)
				assert.True(t, reset.Equal(limit.Reset))
			},
		},
		"the limit of calls at once": {
			func(w http.ResponseWriter) {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"You have exceeded a secondary rate limit","documentation_url":"https://docs.github.com/#secondary-rate-limits"}`)
			},
			func(t *testing.T, _ []*forge_types.PullSnapshot, err error) {
				require.ErrorIs(t, err, forge_types.ErrRateLimited)
			},
		},
		"another repo's name": {
			func(w http.ResponseWriter) {
				_, _ = io.WriteString(w, `{"data":{"repository":null,"pulls":null},"errors":[{"type":"NOT_FOUND","path":["repository"],"message":"no"}]}`)
			},
			func(t *testing.T, _ []*forge_types.PullSnapshot, err error) {
				require.ErrorIs(t, err, forge_types.ErrRepoNotFound)
			},
		},
		"a part of one": {
			func(w http.ResponseWriter) {
				_, _ = io.WriteString(w, `{"data":{"repository":{"databaseId":77},"pulls":{`+snapshotJSON(1)+`,"p2":{"number":2,"reviewThreads":null}}},
"errors":[{"type":"INTERNAL","path":["pulls","p2","reviewThreads"],"message":"something went wrong"}]}`)
			},
			func(t *testing.T, told []*forge_types.PullSnapshot, err error) {
				require.ErrorContains(t, err, "pull request 2")
				assert.Equal(t, []string{"1"}, numbersOf(told), "what misses a part is not told, the other is")
			},
		},
		"no data": {
			func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{}`) },
			func(t *testing.T, _ []*forge_types.PullSnapshot, err error) { require.Error(t, err) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := graphServer(t, func(w http.ResponseWriter, _ graphQuery) { test.answer(w) })
			told, _, err := c.PullSnapshots(t.Context(), graphUserModel, graphRepoModel, []int64{1, 2})
			test.check(t, told, err)
		})
	}
}

func TestPullMerges(t *testing.T) {
	c := graphServer(t, func(w http.ResponseWriter, q graphQuery) {
		if q.Variables["after"] == nil {
			fmt.Fprint(w, `{"data":{"repository":{"databaseId":77,"pullRequests":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
{"number":1,"headRefOid":"a","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","baseRef":{"id":"x"}},
{"number":2,"headRefOid":"b","mergeable":"UNKNOWN","mergeStateStatus":"UNKNOWN","baseRef":{"id":"x"}}]}}}}`)
			return
		}
		assert.Equal(t, "c1", q.Variables["after"])
		fmt.Fprint(w, `{"data":{"repository":{"databaseId":77,"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":[
{"number":3,"headRefOid":"c","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","baseRef":null}]}}}}`)
	})
	told, budget, err := c.PullMerges(t.Context(), graphUserModel, graphRepoModel)
	require.NoError(t, err)
	assert.EqualValues(t, 2, budget.Calls)
	assert.Equal(t, []forge_types.PullMergeOf{
		{Number: 1, HeadSHA: "a", PullMerge: forge_types.PullMerge{Mergeable: model.PullMergeableNo, MergeState: model.PullMergeStateConflicts}},
		{Number: 2, HeadSHA: "b", PullMerge: forge_types.PullMerge{Mergeable: model.PullMergeableUnknown, MergeState: model.PullMergeStateUnknown}},
		{Number: 3, HeadSHA: "c", PullMerge: forge_types.PullMerge{Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady, BaseGone: true}},
	}, told)

	_, _, err = c.PullMerges(t.Context(), graphUserModel, &model.Repo{Owner: "acme", Name: "engine", ForgeRemoteID: "78"})
	require.ErrorIs(t, err, forge_types.ErrRepoNotFound)
}

func TestGraphURL(t *testing.T) {
	for api, want := range map[string]string{
		defaultAPI:                           "https://api.github.com/graphql",
		"https://github.example.com/api/v3/": "https://github.example.com/api/graphql",
	} {
		g, err := (&client{API: api}).newGraph(t.Context(), "token")
		require.NoError(t, err)
		assert.Equal(t, want, g.url)
	}
}

func TestEnsureHookEvents(t *testing.T) {
	const link = "https://ci.example.com"
	hook := func(url, events string) string {
		return fmt.Sprintf(`{"id":2,"active":false,"config":{"url":%q,"secret":"********"},"events":[%s]}`, url, events)
	}
	server := link + "/api/hook?access_token=x"
	old := `"push","pull_request","pull_request_review","deployment"`
	added := []string{"pull_request_review_comment", "pull_request_review_thread", "issue_comment"}
	for name, test := range map[string]struct {
		hooks string
		patch int // the status a change is answered with
		added []string
		err   error
		sent  string
	}{
		"one that misses some": {hook(server, old), http.StatusOK, added, nil, `{"add_events":["pull_request_review_comment","pull_request_review_thread","issue_comment"]}`},
		"one that has them":    {hook(server, old+`,"issue_comment","pull_request_review_comment","pull_request_review_thread"`), 0, nil, nil, ""},
		"one of all events":    {hook(server, `"*"`), 0, nil, nil, ""},
		"none":                 {"", 0, nil, forge_types.ErrHookNotFound, ""},
		"another of the host":  {hook(link+"/chat", old), 0, nil, forge_types.ErrHookNotFound, ""},
		"without the right to": {hook(server, old), http.StatusNotFound, nil, errAny, `{"add_events":["pull_request_review_comment","pull_request_review_thread","issue_comment"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			sent := ""
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /repos/acme/engine/hooks":
					fmt.Fprintf(w, "[%s]", test.hooks)
				case "PATCH /repos/acme/engine/hooks/2":
					body, _ := io.ReadAll(r.Body)
					sent = strings.TrimSpace(string(body))
					w.WriteHeader(test.patch)
					_, _ = io.WriteString(w, `{}`)
				default:
					t.Errorf("an unexpected call: %s %s", r.Method, r.URL)
				}
			}))
			defer srv.Close()
			got, err := (&client{API: srv.URL + "/"}).EnsureHookEvents(t.Context(), graphUserModel, graphRepoModel, link)
			switch test.err {
			case nil:
				require.NoError(t, err)
			case errAny:
				require.Error(t, err)
			default:
				require.ErrorIs(t, err, test.err)
			}
			assert.Equal(t, test.added, got)
			assert.Equal(t, test.sent, sent, "nothing but the events that are missing")
		})
	}
}

// errAny stands for whatever error.
var errAny = fmt.Errorf("any")

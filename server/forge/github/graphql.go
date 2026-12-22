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

// The client of the GraphQL API: what REST does not tell of pull requests.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/common"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
)

// mergeInfoPreview asks a GitHub Enterprise Server for the merge state, which
// older ones do not tell without it.
const mergeInfoPreview = "application/vnd.github.merge-info-preview+json, application/json"

// errTooHeavy is a query GitHub did not answer whole, in the time or with the
// resources it allows one: half of it may be answered.
var errTooHeavy = errors.New("github: the query is too heavy")

// graphRate is what each query asks of the limit of the token. GraphQL has one
// of its own, in points. Asking is free.
const graphRate = "rateLimit{limit remaining resetAt}"

// graphError is an error of the answer to a query, of what is at Path.
type graphError struct {
	Type    string `json:"type"`
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// at tells whether the error is of the field, or of what is in it.
func (e *graphError) at(field string) bool {
	return slices.Contains(e.Path, any(field))
}

// is tells whether the error is of the field itself, not of a part of it.
func (e *graphError) is(field string) bool {
	return len(e.Path) > 0 && e.Path[len(e.Path)-1] == any(field)
}

// node is the place in its list of the node the error is of a part of.
func (e *graphError) node() (int, bool) {
	at := slices.Index(e.Path, any("nodes"))
	if at < 0 || at+1 >= len(e.Path) {
		return 0, false
	}
	i, ok := e.Path[at+1].(float64)
	return int(i), ok
}

// tooHeavy tells whether GitHub gave up on the query.
func (e *graphError) tooHeavy() bool {
	return e.Type == "RESOURCE_LIMITS_EXCEEDED" || e.Type == "" && strings.Contains(e.Message, "timeout")
}

func (e *graphError) Error() string { return fmt.Sprintf("github: %s: %s", e.Type, e.Message) }

// graph is one user's client of the GraphQL API.
type graph struct {
	client *github.Client
	url    string
	budget forge_types.CallBudget
}

func (c *client) newGraph(ctx context.Context, token string) (*graph, error) {
	client, err := c.newClientToken(ctx, token)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(client.BaseURL(), "/")
	return &graph{client: client, url: strings.TrimSuffix(base, "/v3") + "/graphql"}, nil
}

// query asks the query with the variables and decodes the data of the answer.
// The errors are those of parts of it, each with its path: the rest is told. An
// answer cut off somewhere, it does not tell where, is errTooHeavy.
func (g *graph) query(ctx context.Context, query string, variables map[string]any, data any) ([]*graphError, error) {
	req, err := g.client.NewRequest(ctx, http.MethodPost, g.url, map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", mergeInfoPreview)
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []*graphError   `json:"errors"`
	}
	g.budget.Calls++
	resp, err := g.client.Do(req, &answer)
	if resp != nil && resp.Response != nil {
		if resp.Rate.Limit > 0 {
			g.tell(resp.Rate.Limit, resp.Rate.Remaining, resp.Rate.Reset.Time)
		}
		if err != nil && (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout) {
			return nil, fmt.Errorf("%w: %w", errTooHeavy, err)
		}
	}
	if err != nil {
		return nil, rateLimited(resp, err)
	}
	for _, e := range answer.Errors {
		if e.Type == "RATE_LIMITED" || e.Type == "RATE_LIMIT" {
			return nil, &forge_types.RateLimitError{Reset: common.RateLimitReset(resp.Header, time.Now()), Err: e}
		}
	}
	if len(answer.Data) == 0 || string(answer.Data) == "null" {
		if len(answer.Errors) == 0 {
			return nil, errors.New("github: the answer to a query has no data")
		}
		if e := answer.Errors[0]; !e.tooHeavy() {
			return nil, e
		}
	}
	for _, e := range answer.Errors {
		if e.tooHeavy() || len(e.Path) == 0 {
			return nil, fmt.Errorf("%w: %w", errTooHeavy, e)
		}
	}
	var rate struct {
		RateLimit *struct {
			Limit     int       `json:"limit"`
			Remaining int       `json:"remaining"`
			ResetAt   time.Time `json:"resetAt"`
		} `json:"rateLimit"`
	}
	if err := errors.Join(json.Unmarshal(answer.Data, &rate), json.Unmarshal(answer.Data, data)); err != nil {
		return nil, fmt.Errorf("github: cannot read the answer to a query: %w", err)
	}
	if r := rate.RateLimit; r != nil { // none where the server has no limit
		g.tell(r.Limit, r.Remaining, r.ResetAt)
	}
	return answer.Errors, nil
}

func (g *graph) tell(limit, left int, reset time.Time) {
	g.budget.Limit, g.budget.Left, g.budget.Reset = int64(limit), int64(left), reset
}

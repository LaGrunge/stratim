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
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/common"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
)

// isNotFound tells whether GitHub answered a call with a 404.
func isNotFound(err error) bool {
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok {
		return e.Response != nil && e.Response.StatusCode == http.StatusNotFound
	}
	return false
}

// rateLimited is err of a call GitHub answered with resp (nil if not at hand:
// the error may have it), telling a *types.RateLimitError if GitHub limits the
// token: the client's rate-limit errors, or a 429, or a 403 with no calls
// remaining or a Retry-After (the answer of a call that reads the status itself).
// The reset is the one its headers tell.
func rateLimited(resp *github.Response, err error) error {
	if err == nil {
		return nil
	}
	var header http.Header
	status := 0
	if resp != nil && resp.Response != nil {
		header, status = resp.Header, resp.StatusCode
	} else if e, ok := errors.AsType[*github.ErrorResponse](err); ok && e.Response != nil {
		header, status = e.Response.Header, e.Response.StatusCode
	}
	if e, ok := errors.AsType[*github.RateLimitError](err); ok {
		if e.Response != nil {
			header = e.Response.Header
		}
		return &types.RateLimitError{Reset: common.RateLimitReset(header, time.Now()), Err: err}
	}
	if e, ok := errors.AsType[*github.AbuseRateLimitError](err); ok {
		if e.Response != nil {
			header = e.Response.Header
		}
		return &types.RateLimitError{Reset: common.RateLimitReset(header, time.Now()), Err: err}
	}
	if status == http.StatusTooManyRequests || status == http.StatusForbidden &&
		(header.Get("X-RateLimit-Remaining") == "0" || header.Get("Retry-After") != "") {
		return &types.RateLimitError{Reset: common.RateLimitReset(header, time.Now()), Err: err}
	}
	return err
}

// repoRefused is the err of a call for a repository: rateLimited if the forge limits
// the calls, which it answers with a 403 too, else as common.RepoRefused tells. A
// token without the scope gets a 404 of every private repository: that is no answer.
func repoRefused(resp *github.Response, err error) error {
	err = rateLimited(resp, err)
	if errors.Is(err, types.ErrRateLimited) || resp == nil || resp.Response == nil {
		return err
	}
	// told of an OAuth token only, else missing or empty
	if scopes := resp.Header.Get("X-OAuth-Scopes"); strings.TrimSpace(scopes) != "" &&
		!slices.ContainsFunc(strings.Split(scopes, ","), func(s string) bool { return strings.TrimSpace(s) == "repo" }) {
		return err
	}
	return common.RepoRefused(resp.StatusCode, err)
}

// asStatusError tells the server whether a failed status request may pass if
// sent again (a 5xx, a rate limit, a dropped connection), and when.
func asStatusError(resp *github.Response, err error) error {
	var rateLimit *github.RateLimitError
	var abuse *github.AbuseRateLimitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &rateLimit):
		return &types.StatusError{Err: err, RetryAfter: common.ClampRetryAfter(time.Until(rateLimit.Rate.Reset.Time))}
	case errors.As(err, &abuse):
		if abuse.RetryAfter != nil {
			return &types.StatusError{Err: err, RetryAfter: common.ClampRetryAfter(*abuse.RetryAfter)}
		}
		return &types.StatusError{Err: err, RetryAfter: time.Minute}
	case resp == nil || resp.Response == nil:
		return common.StatusError(0, nil, err)
	default:
		return common.StatusError(resp.StatusCode, resp.Header, err)
	}
}

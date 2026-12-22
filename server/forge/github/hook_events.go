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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/go-github/v93/github"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// hookEvents are the events the webhook of a repo tells of.
var hookEvents = []string{
	"push",
	hookPull,
	hookReview,
	hookReviewComment,
	hookReviewThread,
	hookIssueComment,
	"deployment",
}

// reviewEvents are those of them that only tell the review of a pull request
// changed.
var reviewEvents = []string{hookReview, hookReviewComment, hookReviewThread, hookIssueComment}

// HookEvents names the events of hookEvents (forge.HookUpdater).
func (c *client) HookEvents() string { return strings.Join(hookEvents, ",") }

// hookPath ends the URL of the server's webhook.
const hookPath = "/api/hook"

// EnsureHookEvents adds the events the webhook of the repo does not have
// (forge.HookUpdater). They are added to those it has by then, and nothing
// else of it is sent: GitHub does not tell its secret.
func (c *client) EnsureHookEvents(ctx context.Context, u *model.User, r *model.Repo, link string) ([]string, error) {
	client, err := c.newClientToken(ctx, u.AccessToken)
	if err != nil {
		return nil, err
	}
	hook, err := findHook(ctx, client, r, link)
	switch {
	case err != nil:
		return nil, forbidden(rateLimited(nil, err))
	case hook == nil:
		return nil, forge_types.ErrHookNotFound
	case slices.Contains(hook.Events, "*"):
		return nil, nil
	}
	var missing []string
	for _, event := range hookEvents {
		if !slices.Contains(hook.Events, event) {
			missing = append(missing, event)
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	req, err := client.NewRequest(ctx, http.MethodPatch, fmt.Sprintf("repos/%s/%s/hooks/%d", r.Owner, r.Name, hook.GetID()),
		map[string]any{"add_events": missing})
	if err != nil {
		return nil, err
	}
	if resp, err := client.Do(req, nil); err != nil {
		return nil, forbidden(rateLimited(resp, err))
	}
	return missing, nil
}

// forbidden is err as types.ErrHookForbidden when GitHub answered that the user
// may not: it tells who may not read a webhook that there is none.
func forbidden(err error) error {
	if errors.Is(err, forge_types.ErrRateLimited) {
		return err
	}
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok && e.Response != nil &&
		(e.Response.StatusCode == http.StatusForbidden || e.Response.StatusCode == http.StatusNotFound) {
		return fmt.Errorf("%w: %w", forge_types.ErrHookForbidden, err)
	}
	return err
}

// isServerHook tells whether a webhook to the host of the server is to its
// API.
func isServerHook(hook *github.Hook) bool {
	link, err := url.Parse(hook.Config.GetURL())
	return err == nil && strings.HasSuffix(link.Path, hookPath)
}

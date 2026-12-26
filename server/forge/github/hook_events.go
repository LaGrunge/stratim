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
	"release",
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
	}
	missing := missingEvents(hook)
	if len(missing) == 0 {
		return nil, nil
	}
	if err := patchHook(ctx, client, r, hook.GetID(), map[string]any{"add_events": missing}); err != nil {
		return nil, err
	}
	return missing, nil
}

// missingEvents are the events of hookEvents the webhook does not tell of.
func missingEvents(hook *github.Hook) []string {
	if slices.Contains(hook.Events, "*") {
		return nil
	}
	var missing []string
	for _, event := range hookEvents {
		if !slices.Contains(hook.Events, event) {
			missing = append(missing, event)
		}
	}
	return missing
}

// patchHook changes the fields of a webhook that are given, no others.
func patchHook(ctx context.Context, client *github.Client, r *model.Repo, id int64, fields map[string]any) error {
	req, err := client.NewRequest(ctx, http.MethodPatch, fmt.Sprintf("repos/%s/%s/hooks/%d", r.Owner, r.Name, id), fields)
	if err != nil {
		return err
	}
	resp, err := client.Do(req, nil)
	return forbidden(rateLimited(resp, err))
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

// isServerHook tells whether a webhook is to the API of the server at link, with or
// without hookPath.
func isServerHook(hook *github.Hook, link string) bool {
	at, err := url.Parse(link)
	if err != nil || hook.ID == nil {
		return false
	}
	to, err := url.Parse(hook.Config.GetURL())
	base := strings.TrimSuffix(strings.TrimSuffix(at.Path, hookPath), "/")
	return err == nil && strings.EqualFold(to.Host, at.Host) && to.Path == base+hookPath
}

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
	"fmt"
	"strconv"

	"github.com/google/go-github/v93/github"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

var _ forge.RepoChecker = (*client)(nil)

// ServerHooks are the webhooks of the repo to link (forge.RepoChecker).
func (c *client) ServerHooks(ctx context.Context, u *model.User, r *model.Repo, link string) ([]*forge_types.Hook, error) {
	client, err := c.newClientToken(ctx, u.AccessToken)
	if err != nil {
		return nil, err
	}
	ours, err := serverHooks(ctx, client, r, link)
	if err != nil {
		return nil, forbidden(rateLimited(nil, err))
	}
	hooks := make([]*forge_types.Hook, 0, len(ours))
	for _, hook := range ours {
		hooks = append(hooks, &forge_types.Hook{
			ID: strconv.FormatInt(hook.GetID(), 10), URL: hook.Config.GetURL(),
			// one GitHub does not tell to be off is taken to be on
			Active: hook.Active == nil || hook.GetActive(), Partial: len(missingEvents(hook)) > 0,
		})
	}
	return hooks, nil
}

// CreateHook adds the webhook to link (forge.RepoChecker).
func (c *client) CreateHook(ctx context.Context, u *model.User, r *model.Repo, link string) error {
	client, err := c.newClientToken(ctx, u.AccessToken)
	if err != nil {
		return err
	}
	return forbidden(rateLimited(nil, createHook(ctx, client, r, link)))
}

func createHook(ctx context.Context, client *github.Client, r *model.Repo, link string) error {
	_, _, err := client.Repositories.CreateHook(ctx, r.Owner, r.Name, &github.Hook{
		Name:   new("web"),
		Events: hookEvents,
		Config: &github.HookConfig{
			URL:         &link,
			ContentType: new("form"),
		},
	})
	return err
}

// EditHook changes a webhook (forge.RepoChecker). The address is changed by the call
// that leaves the rest of the config: the one for the webhook drops its secret.
func (c *client) EditHook(ctx context.Context, u *model.User, r *model.Repo, id string, edit forge_types.HookEdit) error {
	hookID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return fmt.Errorf("not a GitHub webhook: %q", id)
	}
	client, err := c.newClientToken(ctx, u.AccessToken)
	if err != nil {
		return err
	}
	if edit.URL != "" {
		if _, resp, err := client.Repositories.UpdateHookConfiguration(ctx, r.Owner, r.Name, hookID, github.HookConfig{URL: &edit.URL}); err != nil {
			return forbidden(rateLimited(resp, err))
		}
	}
	if edit.Activate {
		return patchHook(ctx, client, r, hookID, map[string]any{"active": true})
	}
	return nil
}

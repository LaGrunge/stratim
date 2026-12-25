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

package forge

import (
	"context"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// RepoChecker is a forge the server can compare what it keeps of a repo with, to put
// right what differs: its Repo tells the ID of the owner, too. Of a forge without it the server does not know whether the
// webhook of a repo is there still.
//
// Its errors, as those of Forge.Repo, tell types.ErrRateLimited of a forge that
// limits the calls and types.ErrHookForbidden of a user who may not read or change
// the webhooks: any other is no answer.
type RepoChecker interface {
	HookUpdater
	// ServerHooks are the webhooks of the repo to link, the server's webhook URL as
	// Activate took it, without those of others, on the same host too.
	ServerHooks(ctx context.Context, u *model.User, r *model.Repo, link string) ([]*types.Hook, error)
	// CreateHook adds the webhook to link, the whole URL with the token. Unlike
	// Activate it deletes none.
	CreateHook(ctx context.Context, u *model.User, r *model.Repo, link string) error
	// EditHook changes the webhook with the id ServerHooks told.
	EditHook(ctx context.Context, u *model.User, r *model.Repo, id string, edit types.HookEdit) error
}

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

package pipeline

import (
	"context"
	"net/http"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
)

// errOnlyByAsking refuses a plan that is to be made of what is stored alone, and takes
// more.
var errOnlyByAsking = &ErrConflict{Msg: "what a restart does is not known without asking the forge or an extension, as is done for who may push to it"}

// extended tells whether an extension is asked to build a config with the settings, one of
// the server or of the repo.
func extended(manager services.Manager, is model.SettingsInForce) bool {
	return config.Extended(manager.ConfigServiceOf(is)) || secret.Extended(manager.SecretServiceOf(is)) || registry.Extended(manager.RegistryServiceOf(is))
}

// storedForge is a forge that is not asked: what takes that fails, whatever it is.
type storedForge struct{ forge forge.Forge }

var _ forge.Forge = (*storedForge)(nil) // not embedded: each new method is to be decided on

func (f *storedForge) Name() string { return f.forge.Name() } //nolint:forbidigo // passed on

func (f *storedForge) URL() string { return f.forge.URL() }

// Netrc is none: the config is built, and no step runs with it.
func (*storedForge) Netrc(*model.User, *model.Repo) (*model.Netrc, error) {
	return &model.Netrc{}, nil
}

func (*storedForge) Login(context.Context, *forge_types.OAuthRequest) (*model.User, string, error) {
	return nil, "", errOnlyByAsking
}

func (*storedForge) Teams(context.Context, *model.User, *model.ListOptions) ([]*model.Team, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Repo(context.Context, *model.User, model.ForgeRemoteID, string, string) (*model.Repo, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Repos(context.Context, *model.User, *model.ListOptions) ([]*model.Repo, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) File(context.Context, *model.User, *model.Repo, *model.Pipeline, string) ([]byte, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Dir(context.Context, *model.User, *model.Repo, *model.Pipeline, string) ([]*forge_types.FileMeta, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Status(context.Context, *model.User, *model.Repo, *model.Pipeline, *model.Workflow) error {
	return errOnlyByAsking
}

func (*storedForge) Activate(context.Context, *model.User, *model.Repo, string) error {
	return errOnlyByAsking
}

func (*storedForge) Deactivate(context.Context, *model.User, *model.Repo, string) error {
	return errOnlyByAsking
}

func (*storedForge) Branches(context.Context, *model.User, *model.Repo, *model.ListOptions) ([]string, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) BranchHead(context.Context, *model.User, *model.Repo, string) (*model.Commit, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) PullRequests(context.Context, *model.User, *model.Repo, *model.ListOptions) ([]*model.PullRequest, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Hook(context.Context, *http.Request) (*model.Repo, *model.Pipeline, error) {
	return nil, nil, errOnlyByAsking
}

func (*storedForge) OrgMembership(context.Context, *model.User, string) (*model.OrgPerm, error) {
	return nil, errOnlyByAsking
}

func (*storedForge) Org(context.Context, *model.User, string) (*model.Org, error) {
	return nil, errOnlyByAsking
}

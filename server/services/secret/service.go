// Copyright 2024 Woodpecker Authors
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

package secret

import (
	"context"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Service defines a service for managing secrets.
type Service interface {
	SecretListPipeline(context.Context, *model.Repo, *model.Pipeline, *model.Netrc) ([]*model.Secret, error)
	// SecretsHeld are the secrets that hold in the repo, without their values. No service
	// outside is asked.
	SecretsHeld(*model.Repo) (*model.SecretsHeld, error)
	// Repository secrets
	SecretFind(*model.Repo, string) (*model.Secret, error)
	SecretList(*model.Repo, *model.ListOptionsWithAll) ([]*model.Secret, error)
	SecretCreate(*model.Repo, *model.Secret, model.ChangedBy) error
	SecretUpdate(*model.Repo, *model.Secret, model.ChangedBy, func(*model.Secret) error) error
	SecretDelete(*model.Repo, string, model.ChangedBy) error
	// Organization secrets
	OrgSecretFind(int64, string) (*model.Secret, error)
	OrgSecretList(int64, *model.ListOptionsWithAll) ([]*model.Secret, error)
	OrgSecretCreate(int64, *model.Secret, model.ChangedBy) error
	OrgSecretUpdate(int64, *model.Secret, model.ChangedBy, func(*model.Secret) error) error
	OrgSecretDelete(int64, string, model.ChangedBy) error
	// Global secrets
	GlobalSecretFind(string) (*model.Secret, error)
	GlobalSecretList(*model.ListOptionsWithAll) ([]*model.Secret, error)
	GlobalSecretCreate(*model.Secret, model.ChangedBy) error
	GlobalSecretUpdate(*model.Secret, model.ChangedBy, func(*model.Secret) error) error
	GlobalSecretDelete(string, model.ChangedBy) error
}

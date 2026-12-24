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

package registry

import (
	"context"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Service defines a service for managing registries.
type Service interface {
	RegistryListPipeline(context.Context, *model.Repo, *model.Pipeline, *model.Netrc) ([]*model.Registry, error)
	// RegistriesHeld are the registries that hold in the repo, without their passwords. No
	// service outside is asked.
	RegistriesHeld(*model.Repo) (*model.RegistriesHeld, error)
	// Repository registries
	RegistryFind(*model.Repo, string) (*model.Registry, error)
	RegistryList(*model.Repo, *model.ListOptionsWithAll) ([]*model.Registry, error)
	RegistryCreate(*model.Repo, *model.Registry, model.ChangedBy) error
	RegistryUpdate(*model.Repo, *model.Registry, model.ChangedBy, func(*model.Registry) error) error
	RegistryDelete(*model.Repo, string, model.ChangedBy) error
	// Organization registries
	OrgRegistryFind(int64, string) (*model.Registry, error)
	OrgRegistryList(int64, *model.ListOptionsWithAll) ([]*model.Registry, error)
	OrgRegistryCreate(int64, *model.Registry, model.ChangedBy) error
	OrgRegistryUpdate(int64, *model.Registry, model.ChangedBy, func(*model.Registry) error) error
	OrgRegistryDelete(int64, string, model.ChangedBy) error
	// Global registries
	GlobalRegistryFind(string) (*model.Registry, error)
	GlobalRegistryList(*model.ListOptionsWithAll) ([]*model.Registry, error)
	GlobalRegistryCreate(*model.Registry, model.ChangedBy) error
	GlobalRegistryUpdate(*model.Registry, model.ChangedBy, func(*model.Registry) error) error
	GlobalRegistryDelete(string, model.ChangedBy) error
}

// ReadOnlyService defines a service for managing registries.
type ReadOnlyService interface {
	// Addresses are those of its registries: no credential is asked for.
	Addresses() ([]string, error)
	GlobalRegistryFind(string) (*model.Registry, error)
	GlobalRegistryList(*model.ListOptionsWithAll) ([]*model.Registry, error)
}

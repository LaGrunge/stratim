// Copyright 2024 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package services

import (
	"crypto"
	"strings"
	"sync"
	"time"

	"github.com/jellydator/ttlcache/v3"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/environment"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/registry"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/secret"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/utils"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const forgeCacheTTL = 10 * time.Minute

type SetupForge func(forge *model.Forge) (forge.Forge, error)

type Manager interface {
	SignaturePublicKey() crypto.PublicKey
	SecretServiceOf(is model.SettingsInForce) secret.Service
	SecretService() secret.Service
	RegistryServiceOf(is model.SettingsInForce) registry.Service
	RegistryService() registry.Service
	ConfigServiceOf(is model.SettingsInForce) config.Service
	EnvironmentService() environment.Service
	ForgeFromRepo(repo *model.Repo) (forge.Forge, error)
	ForgeFromUser(user *model.User) (forge.Forge, error)
	ForgeByID(forgeID int64) (forge.Forge, error)
	// ForgeAsSet is the forge with the settings it was set up with.
	ForgeAsSet(forgeID int64) (forge.Forge, *model.Forge, error)
	// ForgeChanged has the forge set up anew as it is stored, when it is asked for next.
	ForgeChanged(forgeID int64)
}

type manager struct {
	signaturePrivateKey crypto.PrivateKey
	signaturePublicKey  crypto.PublicKey
	store               store.Store
	secret              secret.Service
	registry            registry.Service
	config              config.Service
	environment         environment.Service
	forgeCache          *ttlcache.Cache[int64, setForge]
	// forgeMu is held while forgeCache or forgeChanges is written
	forgeMu sync.Mutex
	// forgeChanges counts the changes of each forge
	forgeChanges map[int64]uint64
	setupForge   SetupForge
	client       *utils.Client
}

func NewManager(c *cli.Command, store store.Store, setupForge SetupForge) (Manager, error) {
	signaturePrivateKey, signaturePublicKey, err := setupSignatureKeys(store)
	if err != nil {
		return nil, err
	}

	err = setupForgeService(c, store)
	if err != nil {
		return nil, err
	}

	client, err := utils.NewHTTPClient(signaturePrivateKey, c.String("extensions-allowed-hosts"))
	if err != nil {
		return nil, err
	}

	configService, err := setupConfigService(c, client)
	if err != nil {
		return nil, err
	}

	return &manager{
		signaturePrivateKey: signaturePrivateKey,
		signaturePublicKey:  signaturePublicKey,
		store:               store,
		secret:              setupSecretService(store, c.String("secret-extension-endpoint"), client, c.Bool("secret-extension-netrc")),
		registry:            setupRegistryService(store, c.String("docker-config"), c.String("registry-extension-endpoint"), c.Bool("registry-extension-netrc"), client),
		config:              configService,
		environment:         environment.Parse(c.StringSlice("environment")),
		forgeCache:          ttlcache.New(ttlcache.WithDisableTouchOnHit[int64, setForge]()),
		forgeChanges:        make(map[int64]uint64),
		setupForge:          setupForge,
		client:              client,
	}, nil
}

func (m *manager) SignaturePublicKey() crypto.PublicKey {
	return m.signaturePublicKey
}

func (m *manager) SecretServiceOf(is model.SettingsInForce) secret.Service {
	if url := model.SecretExtensionURL.In(is); url != "" {
		return secret.NewCombined(m.secret, secret.NewHTTP(strings.TrimRight(url, "/"), m.client, model.SecretExtensionNetrc.In(is)))
	}

	return m.SecretService()
}

func (m *manager) SecretService() secret.Service {
	return m.secret
}

func (m *manager) RegistryServiceOf(is model.SettingsInForce) registry.Service {
	if url := model.RegistryExtensionURL.In(is); url != "" {
		return registry.NewWithExtension(m.registry, registry.NewHTTP(strings.TrimRight(url, "/"), m.client, model.RegistryExtensionNetrc.In(is)))
	}
	return m.RegistryService()
}

func (m *manager) RegistryService() registry.Service {
	return m.registry
}

func (m *manager) ConfigServiceOf(is model.SettingsInForce) config.Service {
	if url := model.ConfigExtensionURL.In(is); url != "" {
		if model.ConfigExtensionOnly.In(is) {
			return config.NewHTTP(strings.TrimRight(url, "/"), m.client, model.ConfigExtensionNetrc.In(is))
		}
		return config.NewCombined(m.config, config.NewHTTP(strings.TrimRight(url, "/"), m.client, model.ConfigExtensionNetrc.In(is)))
	}

	return m.config
}

func (m *manager) EnvironmentService() environment.Service {
	return m.environment
}

func (m *manager) ForgeFromRepo(repo *model.Repo) (forge.Forge, error) {
	return m.ForgeByID(repo.ForgeID)
}

func (m *manager) ForgeFromUser(user *model.User) (forge.Forge, error) {
	return m.ForgeByID(user.ForgeID)
}

func (m *manager) ForgeByID(id int64) (forge.Forge, error) {
	is, _, err := m.ForgeAsSet(id)
	return is, err
}

// setForge is a forge, and the settings it was set up with.
type setForge struct {
	forge.Forge
	as *model.Forge
}

func (m *manager) ForgeAsSet(id int64) (forge.Forge, *model.Forge, error) {
	item := m.forgeCache.Get(id)
	if item != nil && !item.IsExpired() {
		return item.Value().Forge, item.Value().as, nil
	}

	m.forgeMu.Lock()
	change := m.forgeChanges[id]
	m.forgeMu.Unlock()

	forgeModel, err := m.store.ForgeGet(id)
	if err != nil {
		return nil, nil, err
	}

	forge, err := m.setupForge(forgeModel)
	if err != nil {
		return nil, nil, err
	}

	// one that was changed since it was read is for this caller only
	m.forgeMu.Lock()
	defer m.forgeMu.Unlock()
	if m.forgeChanges[id] == change {
		m.forgeCache.Set(id, setForge{forge, forgeModel}, forgeCacheTTL)
	}

	return forge, forgeModel, nil
}

func (m *manager) ForgeChanged(id int64) {
	m.forgeMu.Lock()
	defer m.forgeMu.Unlock()
	m.forgeChanges[id]++
	m.forgeCache.Delete(id)
}

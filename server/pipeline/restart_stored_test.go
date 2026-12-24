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
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

// A plan of what is stored calls no extension, be it of the server or of the repo.
func TestPlanOfWhatIsStoredAsksNoExtension(t *testing.T) {
	var calls atomic.Int32
	extension := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(extension.Close)
	was := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = was })
	plan := func(p *planned, stored bool, flags ...cli.Flag) error {
		github := forge_mocks.NewMockForge(t)
		github.On("Name").Return("github").Maybe()
		github.On("URL").Return("https://github.com").Maybe()
		if !stored {
			github.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil).Maybe()
		}
		manager, err := services.NewManager(&cli.Command{Flags: append(flags,
			&cli.BoolFlag{Name: "github", Value: true}, &cli.StringFlag{Name: "forge-url", Value: "https://github.com"},
			&cli.UintFlag{Name: "forge-retry", Value: 1}, &cli.StringFlag{Name: "extensions-allowed-hosts", Value: "loopback"},
		)}, p.store, func(*model.Forge) (forge.Forge, error) { return github, nil })
		require.NoError(t, err)
		server.Config.Services.Manager = manager
		_, err = PlanRestartFailed(t.Context(), p.store, p.pipeline, &model.User{ID: 1}, p.repo, FailedRestart{Stored: stored})
		return err
	}
	stored := func(t *testing.T) *planned {
		t.Helper()
		p := newPlanned(t)
		p.repo.ForgeID = 1
		return p
	}

	require.NoError(t, plan(stored(t), true), "there is none")
	for _, name := range []string{"config", "secret", "registry"} {
		p := stored(t)
		endpoint := &cli.StringFlag{Name: name + "-extension-endpoint", Value: extension.URL}
		assert.Equal(t, errOnlyByAsking, plan(p, true, endpoint), name)
		assert.Zero(t, calls.Load(), name)
		require.NoError(t, plan(p, false, endpoint), name)
		assert.Positive(t, calls.Swap(0), "%s: who may restart has it asked", name)
	}
	for _, url := range []model.Setting[string]{model.ConfigExtensionURL, model.SecretExtensionURL, model.RegistryExtensionURL} {
		p := stored(t)
		storetest.SetSettings(t, p.store, p.repo, url.Patch(extension.URL))
		assert.Equal(t, errOnlyByAsking, plan(p, true))
		assert.Zero(t, calls.Load())
	}
}

// Nothing is asked of the forge, whatever is called.
func TestStoredForgeAsksNothing(t *testing.T) {
	stored := reflect.ValueOf(&storedForge{forge: forge_mocks.NewMockForge(t)}) // fails on any call
	for m := range reflect.TypeFor[forge.Forge]().Methods() {
		name := m.Name
		if name == "Name" || name == "URL" { // known without asking
			continue
		}
		method := stored.MethodByName(name)
		var args []reflect.Value
		for in := range method.Type().Ins() {
			args = append(args, reflect.Zero(in))
		}
		out := method.Call(args)
		err, _ := reflect.TypeAssert[error](out[len(out)-1])
		if name == "Netrc" {
			require.NoError(t, err)
			assert.Equal(t, &model.Netrc{}, out[0].Interface())
			continue
		}
		assert.Equal(t, errOnlyByAsking, err, name)
	}
}

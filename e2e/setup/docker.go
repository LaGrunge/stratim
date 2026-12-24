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

//go:build test

package setup

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/docker"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// DockerBackend is the backend of docker, set up by the environment.
func DockerBackend(t *testing.T) backend_types.Backend {
	t.Helper()
	backend := docker.New()
	files, ok := backend.(snapshot.Backend)
	require.True(t, ok)
	places, ok := backend.(delivery.Backend)
	require.True(t, ok)
	return &dockerBackend{Backend: backend, files: files, placer: places}
}

type (
	files  = snapshot.Backend
	placer = delivery.Backend
)

// dockerBackend loads as if the agent was run without flags.
type dockerBackend struct {
	backend_types.Backend
	files
	placer
}

func (b *dockerBackend) Load(ctx context.Context) (info *backend_types.BackendInfo, err error) {
	err = (&cli.Command{Flags: docker.Flags, Action: func(_ context.Context, c *cli.Command) error {
		info, err = b.Backend.Load(context.WithValue(ctx, backend_types.CliCommand, c))
		return err
	}}).Run(ctx, []string{"agent"})
	return info, err
}

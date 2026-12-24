// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package docker

import (
	"archive/tar"
	"context"
	"io"
	"path"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/common"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// builtCommitTimeout bounds the reading of the commit a clone left.
const builtCommitTimeout = 5 * time.Second

// builtCommit is the commit a clone step that ended left checked out in the
// workspace, read out of its stopped container.
func (e *docker) builtCommit(ctx context.Context, step *backend_types.Step) string {
	workspace := step.Environment["CI_WORKSPACE"]
	if workspace == "" {
		return backend_types.BuiltCommitUnknown
	}
	readCtx, cancel := context.WithTimeout(ctx, builtCommitTimeout)
	defer cancel()
	commit := common.HeadCommit(func(name string) (string, bool) {
		content, err := e.readFile(readCtx, toContainerName(step), path.Join(workspace, ".git", name))
		if err != nil {
			log.WithLevel(readFailure(ctx, err)).Err(err).Str("stepUUID", step.UUID).Msgf("cannot read %s of the clone", name)
		}
		return content, err == nil
	})
	if commit == "" {
		return backend_types.BuiltCommitUnknown
	}
	return commit
}

// readFailure is the level to log a failed read of a container at: what is not
// there, as a clone may leave no repository, and a cancel that stops the read
// are told quietly; anything else is the daemon's.
func readFailure(ctx context.Context, err error) zerolog.Level {
	if errdefs.IsNotFound(err) || ctx.Err() != nil {
		return zerolog.DebugLevel
	}
	return zerolog.WarnLevel
}

// readFile reads the start of a regular file of a container.
func (e *docker) readFile(ctx context.Context, containerName, name string) (string, error) {
	res, err := e.client.CopyFromContainer(ctx, containerName, client.CopyFromContainerOptions{SourcePath: name})
	if err != nil {
		return "", err
	}
	defer res.Content.Close()
	archive := tar.NewReader(res.Content)
	if _, err := archive.Next(); err != nil {
		return "", err
	}
	// what is not a regular file has no content in the archive
	content, err := io.ReadAll(io.LimitReader(archive, common.MaxGitFile))
	return string(content), err
}

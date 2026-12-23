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
	"context"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/rs/zerolog/log"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// imageDigestTimeout bounds the reading of the digest of a step's image.
const imageDigestTimeout = 5 * time.Second

// imageStore is how the daemon keeps its images, and so what it knows of where
// one is from.
type imageStore int

const (
	// imageStoreUnknown is that of a daemon that is not Docker's, as Podman's:
	// it gives every image a digest in every repository it is tagged for.
	imageStoreUnknown imageStore = iota
	// imageStoreGraph is the one of the storage drivers: RepoDigests are those
	// the image was pulled or pushed by, and the manifest is not kept.
	imageStoreGraph
	// imageStoreContainerd gives an image built or tagged on the machine
	// RepoDigests too; where one is from is told by its Identity, from API
	// 1.53 on.
	imageStoreContainerd
)

func (e *docker) imageStore(ctx context.Context) imageStore {
	version, err := e.client.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		log.Warn().Err(err).Msg("cannot read the version of the docker daemon: the digests of the images of steps are not told")
		return imageStoreUnknown
	}
	if !slices.ContainsFunc(version.Components, func(c system.ComponentVersion) bool { return c.Name == "Engine" }) {
		return imageStoreUnknown
	}
	if slices.Contains(e.info.DriverStatus, [2]string{"driver-type", "io.containerd.snapshotter.v1"}) {
		return imageStoreContainerd
	}
	return imageStoreGraph
}

// ImageDigest implements backend_types.ImageDigester.
func (e *docker) ImageDigest(ctx context.Context, step *backend_types.Step, taskUUID string) string {
	if e.images == imageStoreUnknown {
		return ""
	}
	named, err := reference.ParseNormalizedNamed(step.Image)
	if err != nil {
		return "" // the id of an image
	}
	readCtx, cancel := context.WithTimeout(ctx, imageDigestTimeout)
	defer cancel()

	// the image by its id: the tag may have moved since the step started
	container, err := e.client.ContainerInspect(readCtx, toContainerName(step), client.ContainerInspectOptions{})
	var img client.ImageInspectResult
	if err == nil {
		img, err = e.client.ImageInspect(readCtx, container.Container.Image)
	}
	if err != nil {
		log.WithLevel(readFailure(ctx, err)).Err(err).Str("taskUUID", taskUUID).Str("stepUUID", step.UUID).
			Msg("cannot read the digest of the image of the step")
		return ""
	}

	if e.images == imageStoreContainerd {
		manifest := container.Container.ImageManifestDescriptor
		if manifest == nil || !pulledFrom(img.Identity, named) {
			return ""
		}
		return manifest.Digest.String()
	}
	if img.Os != e.info.OSType || img.Architecture != imageArch(e.info.Architecture) {
		// maybe one of several in an index, which gives another here
		return ""
	}
	return repoDigest(img.RepoDigests, named)
}

// pulledFrom reports whether the image was pulled from the repository of
// named, or pushed to it. The daemon keeps the host of a registry without its
// port.
func pulledFrom(identity *image.Identity, named reference.Named) bool {
	if identity == nil {
		return false
	}
	host := reference.Domain(named)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	repo, err := reference.ParseNormalizedNamed(host + "/" + reference.Path(named))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(identity.Pull, func(p image.PullIdentity) bool { return p.Repository == repo.Name() })
}

// repoDigest is the digest of the image in the repository of named: the one
// named has, or any, as each is of this image.
func repoDigest(repoDigests []string, named reference.Named) string {
	found := ""
	for _, r := range repoDigests {
		ref, err := reference.ParseNormalizedNamed(r)
		if err != nil || ref.Name() != named.Name() {
			continue
		}
		digested, ok := ref.(reference.Digested)
		if !ok {
			continue
		}
		found = digested.Digest().String()
		if want, ok := named.(reference.Digested); ok && want.Digest() == digested.Digest() {
			break
		}
	}
	return found
}

// imageArch is the architecture of images for a daemon of arch.
func imageArch(arch string) string {
	switch {
	case arch == "i386", arch == "i686":
		return "386"
	case strings.HasPrefix(arch, "armv"):
		return "arm"
	default:
		return normalizeArchType(arch)
	}
}

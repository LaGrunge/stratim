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
// one is from:
//
//   - unknown is that of a daemon that is not Docker's, as Podman's: it gives
//     every image a digest in every repository it is tagged for
//   - graph is the one of the storage drivers: RepoDigests are those the image
//     was pulled or pushed by, and the manifest is not kept
//   - containerd gives an image built or tagged on the machine RepoDigests too:
//     where one is from is told by its Identity, from API 1.53 on
type imageStore int

const (
	imageStoreUnknown imageStore = iota
	imageStoreGraph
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

	// only the containerd store tells the manifest: the daemon may have been
	// moved to it since the agent started
	manifest := container.Container.ImageManifestDescriptor
	if e.images == imageStoreContainerd || manifest != nil {
		if manifest == nil || !pulledFrom(img.InspectResponse, named) {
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
// port: of an image that is tagged for two ports of a host it is not known.
func pulledFrom(img image.InspectResponse, named reference.Named) bool {
	repo := withoutPort(named)
	if img.Identity == nil || !slices.ContainsFunc(img.Identity.Pull, func(p image.PullIdentity) bool { return p.Repository == repo }) {
		return false
	}
	return !slices.ContainsFunc(img.RepoDigests, func(r string) bool {
		other, err := reference.ParseNormalizedNamed(r)
		return err == nil && other.Name() != named.Name() && withoutPort(other) == repo
	})
}

// withoutPort is the name of the repository of named as an Identity has it,
// "" if it has none.
func withoutPort(named reference.Named) string {
	host := reference.Domain(named)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	repo, err := reference.ParseNormalizedNamed(host + "/" + reference.Path(named))
	if err != nil {
		return ""
	}
	return repo.Name()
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

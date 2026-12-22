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

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
)

// blobProbeTimeout is how long the start of the server waits for the blob
// store to answer.
const blobProbeTimeout = 30 * time.Second

// blobStoreFilePathDefault is beside the default database.
func blobStoreFilePathDefault() string {
	if _, found := os.LookupEnv("WOODPECKER_IN_CONTAINER"); found {
		return "/var/lib/woodpecker/blobs"
	}
	return "woodpecker-blobs"
}

// setupBlobStore is the store of the files of the server, tried out: one
// that is configured wrong is an error, one that is away now is not. Its
// metrics are registered into registerer.
func setupBlobStore(ctx context.Context, c *cli.Command, registerer prometheus.Registerer) (blob.Store, error) {
	ctx, cancel := context.WithTimeout(ctx, blobProbeTimeout)
	defer cancel()
	var (
		store blob.Store
		where string
		err   error
	)
	kind := c.String("blob-store")
	switch kind {
	case "file":
		where = c.String("blob-store-file-path")
		store, err = file.New(where)
	case "s3":
		where = c.String("blob-store-s3-bucket")
		store, err = s3.New(ctx, s3.Options{
			Bucket:    where,
			Prefix:    c.String("blob-store-s3-prefix"),
			Region:    c.String("blob-store-s3-region"),
			Endpoint:  c.String("blob-store-s3-endpoint"),
			PathStyle: c.Bool("blob-store-s3-path-style"),
		})
	default:
		return nil, fmt.Errorf("unknown blob store %q, want file or s3", kind)
	}
	if err != nil {
		return nil, err
	}
	err = blob.Probe(ctx, store)
	switch {
	case errors.Is(err, blob.ErrTemporary) || errors.Is(err, context.DeadlineExceeded):
		log.Error().Err(err).Str("store", kind).Str("at", where).Msg("the blob store does not work now; the server starts without waiting for it")
	case err != nil:
		return nil, fmt.Errorf("the blob store %s at %q does not work: %w", kind, where, err)
	default:
		log.Info().Str("store", kind).Str("at", where).Msg("blob store: ready")
	}
	return blob.Measure(store, registerer)
}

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

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
)

// blobStoreFilePathDefault is beside the default database.
func blobStoreFilePathDefault() string {
	if _, found := os.LookupEnv("WOODPECKER_IN_CONTAINER"); found {
		return "/var/lib/woodpecker/blobs"
	}
	return "woodpecker-blobs"
}

// openBlobStore opens the store that is configured, and tells where it is.
func openBlobStore(ctx context.Context, c *cli.Command) (store blob.Store, where string, err error) {
	switch kind := c.String("blob-store"); kind {
	case "file":
		where = c.String("blob-store-file-path")
		s, err := file.New(where)
		if err != nil {
			return nil, where, err
		}
		return s, where, nil
	case "s3":
		where = c.String("blob-store-s3-bucket")
		s, err := s3.New(ctx, s3.Options{
			Bucket:        where,
			Prefix:        c.String("blob-store-s3-prefix"),
			Region:        c.String("blob-store-s3-region"),
			Endpoint:      c.String("blob-store-s3-endpoint"),
			LinksEndpoint: c.String("blob-store-s3-links-endpoint"),
			NoLinks:       !c.Bool("blob-store-s3-links"),
			PathStyle:     c.Bool("blob-store-s3-path-style"),
		})
		if err != nil {
			return nil, where, err
		}
		return s, where, nil
	default:
		return nil, "", fmt.Errorf("unknown store %q, want file or s3", kind)
	}
}

// blobStoreConfigured tells whether somebody chose the store: the default is a
// directory that may go with the container.
func blobStoreConfigured(c *cli.Command) bool {
	return c.IsSet("blob-store") || c.IsSet("blob-store-file-path")
}

// setupBlobStore is the store of the files of the server, tried out. One that
// is configured and wrong is an error. One that is away now is not, and
// neither is a default directory that cannot be used, which nobody chose.
// Its metrics are registered into registerer.
func setupBlobStore(ctx context.Context, c *cli.Command, registerer prometheus.Registerer) (blob.Store, error) {
	store, where, err := openBlobStore(ctx, c)
	if err == nil {
		err = blob.Probe(ctx, store)
	}
	kind := c.String("blob-store")
	failed := func(msg string) { log.Error().Err(err).Str("store", kind).Str("at", where).Msg(msg) }
	switch {
	case err == nil:
		log.Info().Str("store", kind).Str("at", where).Msg("blob store: ready")
	case errors.Is(err, blob.ErrTemporary) || errors.Is(err, context.DeadlineExceeded):
		if store == nil {
			store = blob.Unusable(err)
			failed("the blob store could not be opened now; the server goes on without it until it is started again")
		} else {
			failed("the blob store does not work now; the server does not wait for it")
		}
	case !blobStoreConfigured(c):
		store = blob.Unusable(err)
		failed("the default directory of the blob store cannot be used; the server goes on without it: set WOODPECKER_BLOB_STORE_FILE_PATH")
	default:
		return nil, fmt.Errorf("the blob store %s at %q does not work: %w", kind, where, err)
	}
	return blob.Measure(store, registerer)
}

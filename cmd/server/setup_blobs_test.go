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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

// blobStoreOf sets the blob store up as the flags of the server say.
func blobStoreOf(t *testing.T, reg prometheus.Registerer, args ...string) (blob.Store, error) {
	t.Helper()
	for _, name := range []string{"", "_FILE_PATH", "_S3_BUCKET", "_S3_PREFIX", "_S3_REGION", "_S3_ENDPOINT", "_S3_PATH_STYLE"} {
		unsetEnvForTest(t, "WOODPECKER_BLOB_STORE"+name)
	}
	var store blob.Store
	var err error
	var used []cli.Flag
	for _, flag := range flags {
		if strings.HasPrefix(flag.Names()[0], "blob-store") {
			used = append(used, flag)
		}
	}
	cmd := &cli.Command{Flags: used, Action: func(ctx context.Context, c *cli.Command) error {
		store, err = setupBlobStore(ctx, c, reg)
		return nil
	}}
	require.NoError(t, cmd.Run(t.Context(), append([]string{"server"}, args...)))
	return store, err
}

func TestSetupBlobStoreFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blobs")
	reg := prometheus.NewRegistry()
	store, err := blobStoreOf(t, reg, "--blob-store-file-path", dir)
	require.NoError(t, err)
	_, err = store.Stat(t.Context(), "a")
	require.ErrorIs(t, err, blob.ErrNotFound)
	assert.DirExists(t, dir)
	families, err := reg.Gather()
	require.NoError(t, err)
	assert.NotEmpty(t, families, "its metrics go to the registerer given")

	taken := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(taken, nil, 0o600))
	_, err = blobStoreOf(t, prometheus.NewRegistry(), "--blob-store-file-path", taken)
	assert.ErrorContains(t, err, taken)

	_, err = blobStoreOf(t, prometheus.NewRegistry(), "--blob-store", "ftp")
	assert.ErrorContains(t, err, `"ftp"`)
}

func TestSetupBlobStoreS3(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	_, err := blobStoreOf(t, prometheus.NewRegistry(), "--blob-store", "s3")
	require.ErrorContains(t, err, "bucket")

	status := http.StatusForbidden
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/some-bucket/ci/probe/")
		w.WriteHeader(status)
	}))
	args := []string{
		"--blob-store", "s3", "--blob-store-s3-bucket", "some-bucket", "--blob-store-s3-prefix", "ci",
		"--blob-store-s3-endpoint", service.URL, "--blob-store-s3-path-style",
	}
	_, err = blobStoreOf(t, prometheus.NewRegistry(), args...)
	require.ErrorContains(t, err, "403", "it is told at the start")

	service.Close()
	store, err := blobStoreOf(t, prometheus.NewRegistry(), args...)
	require.NoError(t, err, "one that is away does not stop the server")
	assert.NotNil(t, store)
}

func TestBlobStoreFilePathDefault(t *testing.T) {
	unsetEnvForTest(t, "WOODPECKER_IN_CONTAINER")
	assert.Equal(t, "woodpecker-blobs", blobStoreFilePathDefault())
	t.Setenv("WOODPECKER_IN_CONTAINER", "true")
	assert.Equal(t, "/var/lib/woodpecker/blobs", blobStoreFilePathDefault())
}

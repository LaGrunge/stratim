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
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

// withBlobFlags calls f with the flags of the blob store as args set them.
func withBlobFlags(t *testing.T, args []string, f func(context.Context, *cli.Command)) {
	t.Helper()
	var used []cli.Flag
	for _, flag := range flags {
		if !strings.HasPrefix(flag.Names()[0], "blob-store") {
			continue
		}
		// a flag of its own: one remembers that it was set
		switch flag := flag.(type) {
		case *cli.StringFlag:
			unsetEnvForTest(t, flag.Sources.EnvKeys()[0])
			used = append(used, &cli.StringFlag{Name: flag.Name, Value: flag.Value})
		case *cli.BoolFlag:
			unsetEnvForTest(t, flag.Sources.EnvKeys()[0])
			used = append(used, &cli.BoolFlag{Name: flag.Name, Value: flag.Value})
		default:
			t.Fatalf("flag %s is a %T", flag.Names()[0], flag)
		}
	}
	cmd := &cli.Command{Flags: used, Action: func(ctx context.Context, c *cli.Command) error {
		f(ctx, c)
		return nil
	}}
	require.NoError(t, cmd.Run(t.Context(), append([]string{"server"}, args...)))
}

// blobStoreOf sets the blob store up as the flags of the server say.
func blobStoreOf(t *testing.T, reg prometheus.Registerer, args ...string) (store blob.Store, err error) {
	t.Helper()
	withBlobFlags(t, args, func(ctx context.Context, c *cli.Command) { store, err = setupBlobStore(ctx, c, reg) })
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

func TestSetupBlobStoreNotConfigured(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("woodpecker-blobs", nil, 0o600)) // where the directory would be
	store, err := blobStoreOf(t, prometheus.NewRegistry())
	require.NoError(t, err, "the server starts")
	_, err = store.Stat(t.Context(), "a")
	require.ErrorContains(t, err, "woodpecker-blobs", "it tells why it does not work")

	_, err = blobStoreOf(t, prometheus.NewRegistry(), "--blob-store", "file")
	require.Error(t, err, "what is asked for has to work")
	_, err = blobStoreOf(t, prometheus.NewRegistry(), "--blob-store-file-path", "woodpecker-blobs")
	require.Error(t, err)
}

func TestSetupBlobStoreLinks(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	args := []string{
		"--blob-store", "s3", "--blob-store-s3-bucket", "b", "--blob-store-s3-path-style",
		"--blob-store-s3-endpoint", "http://127.0.0.1:1", "--blob-store-s3-links-endpoint", "https://files.example",
	}
	sign := func(args []string) (link blob.SignedURL, err error) {
		withBlobFlags(t, args, func(ctx context.Context, c *cli.Command) {
			store, _, openErr := openBlobStore(ctx, c)
			require.NoError(t, openErr)
			link, err = store.SignGet(ctx, "a", blob.SignGetOptions{Expires: time.Minute})
		})
		return link, err
	}
	link, err := sign(args)
	require.NoError(t, err)
	assert.Contains(t, link.URL, "https://files.example/b/")
	_, err = sign(append(args, "--blob-store-s3-links=false"))
	require.ErrorIs(t, err, blob.ErrUnsupported)
}

func TestSetupBlobStoreS3(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	_, err := blobStoreOf(t, prometheus.NewRegistry(), "--blob-store", "s3")
	require.ErrorContains(t, err, "bucket")

	status := http.StatusForbidden
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/some-bucket/ci/objects/probe/")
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

func TestBlobStoreConfigured(t *testing.T) {
	for _, args := range [][]string{nil, {"--blob-store-s3-bucket", "b"}, {"--blob-store", "file"}, {"--blob-store-file-path", "b"}} {
		withBlobFlags(t, args, func(_ context.Context, c *cli.Command) {
			want := len(args) > 0 && args[0] != "--blob-store-s3-bucket"
			assert.Equal(t, want, blobStoreConfigured(c), "%v", args)
		})
	}
}

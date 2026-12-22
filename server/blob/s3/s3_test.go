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

package s3

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/blobtest"
)

// endpoint is the service the tests run on, given by STRATIM_TEST_S3_ENDPOINT
// with its credentials in the variables of AWS.
func endpoint(t *testing.T) string {
	t.Helper()
	url := os.Getenv("STRATIM_TEST_S3_ENDPOINT")
	if url == "" {
		t.Skip("STRATIM_TEST_S3_ENDPOINT is not set")
	}
	return url
}

// newStore makes a store of its own in the one bucket of the tests: some
// services set much aside for each bucket.
func newStore(t *testing.T) *Store {
	t.Helper()
	bucket := "stratim-test"
	s, err := New(t.Context(), Options{
		Bucket: bucket, Prefix: "/ci/" + strings.ToLower(rand.Text()) + "/", Endpoint: endpoint(t), PathStyle: true,
	})
	require.NoError(t, err)
	_, err = s.client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &bucket})
	var owned *types.BucketAlreadyOwnedByYou
	var exists *types.BucketAlreadyExists
	if !errors.As(err, &owned) && !errors.As(err, &exists) {
		require.NoError(t, err)
	}
	return s
}

func TestStore(t *testing.T) {
	blobtest.Run(t, func(t *testing.T) blob.Store { return newStore(t) })
}

func TestPrefix(t *testing.T) {
	s := newStore(t)
	require.Regexp(t, "^ci/[a-z0-9]+/objects/$", s.prefix)
	content := []byte("x")
	other := []string{s.prefix + "README", s.prefix + "a b", strings.TrimSuffix(s.prefix, "/") + "a", "z"}
	for _, key := range other {
		_, err := s.client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: &s.bucket, Key: aws.String(key), Body: bytes.NewReader(content)})
		require.NoError(t, err)
	}
	for _, key := range []string{"b", "c"} {
		_, err := s.Put(t.Context(), key, bytes.NewReader(content), 1, blob.PutOptions{})
		require.NoError(t, err)
		_, err = s.client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &s.bucket, Key: aws.String(s.prefix + key)})
		require.NoError(t, err)
	}
	// a page may have fewer than asked for, and others after it
	var keys []string
	after := ""
	for {
		page, err := s.List(t.Context(), "", after, 1)
		require.NoError(t, err)
		for _, object := range page.Objects {
			keys = append(keys, object.Key)
		}
		if after = page.Next; after == "" {
			break
		}
	}
	assert.Equal(t, []string{"b", "c"}, keys)
}

func TestSweep(t *testing.T) {
	s := newStore(t)
	others := strings.TrimSuffix(s.prefix, "objects/")
	for _, key := range []string{s.prefix + "a", s.prefix + "b/c", s.prefix + "Not One", others + "a", "other"} {
		_, err := s.client.CreateMultipartUpload(t.Context(), &s3.CreateMultipartUploadInput{Bucket: &s.bucket, Key: aws.String(key)})
		require.NoError(t, err)
	}
	n, err := s.Sweep(t.Context(), time.Hour)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = s.Sweep(t.Context(), -time.Minute)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "that of others is left to them")
}

// failPart fails the requests of one part.
type failPart struct {
	http.RoundTripper
	number string
	failed atomic.Int32
}

func (f *failPart) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Query().Get("partNumber") == f.number {
		f.failed.Add(1)
		return nil, &net.OpError{Op: "write", Err: errors.New("the connection broke")}
	}
	return f.RoundTripper.RoundTrip(r)
}

func TestPartFails(t *testing.T) {
	s := newStore(t)
	broken := &failPart{RoundTripper: http.DefaultTransport, number: "2"}
	working := s.client
	s.client = s3.New(working.Options(), func(o *s3.Options) {
		o.HTTPClient = &http.Client{Transport: broken}
	})
	const size = 60 << 20
	_, err := s.Put(t.Context(), "a", bytes.NewReader(make([]byte, size)), size, blob.PutOptions{})
	require.ErrorIs(t, err, blob.ErrTemporary)
	assert.Greater(t, broken.failed.Load(), int32(1), "it was tried again")
	s.client = working
	_, err = s.Stat(t.Context(), "a")
	require.ErrorIs(t, err, blob.ErrNotFound)
	n, err := s.Sweep(t.Context(), -time.Minute)
	require.NoError(t, err)
	assert.Zero(t, n, "the upload was aborted")
	assert.True(t, s.parts.TryAcquire(maxPartsMemory), "all the memory is free again")
}

func TestProbeOfAWrongBucket(t *testing.T) {
	s, err := New(t.Context(), Options{Bucket: "there-is-none", Endpoint: endpoint(t), PathStyle: true})
	require.NoError(t, err)
	err = blob.Probe(t.Context(), s)
	require.ErrorContains(t, err, "NoSuchBucket")
	require.NotErrorIs(t, err, blob.ErrTemporary)
}

// setCredentials sets those of a service that is not asked for them.
func setCredentials(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

func TestNew(t *testing.T) {
	setCredentials(t)
	for name, test := range map[string]struct {
		opts Options
		want string
	}{
		"no bucket":        {Options{Region: "eu-west-1"}, "bucket"},
		"no region":        {Options{Bucket: "b"}, "region"},
		"a wrong endpoint": {Options{Bucket: "b", Endpoint: "minio:9000"}, "endpoint"},
		"a wrong link":     {Options{Bucket: "b", Region: "eu-west-1", LinksEndpoint: "minio:9000"}, "endpoint"},
		"a wrong prefix":   {Options{Bucket: "b", Region: "eu-west-1", Prefix: "../a"}, "prefix"},
	} {
		_, err := New(t.Context(), test.opts)
		assert.ErrorContains(t, err, test.want, name)
	}
	_, err := New(t.Context(), Options{Bucket: "b", Region: "eu-west-1"})
	assert.NoError(t, err)

	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	s, err := New(t.Context(), Options{Bucket: "b", Region: "eu-west-1"})
	require.NoError(t, err)
	err = blob.Probe(t.Context(), s)
	require.ErrorContains(t, err, "no AWS credentials")
	assert.NotErrorIs(t, err, blob.ErrTemporary)
}

func TestLinksOfAWS(t *testing.T) {
	setCredentials(t)
	s, err := New(t.Context(), Options{Bucket: "some-bucket", Region: "eu-west-1", Prefix: "ci"})
	require.NoError(t, err)
	link, err := s.SignGet(t.Context(), "a/b", blob.SignGetOptions{Expires: time.Minute})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(link.URL, "https://some-bucket.s3.eu-west-1.amazonaws.com/ci/objects/a/b?"), link.URL)
	assert.Empty(t, link.Header, "a browser can follow it")
	upload, err := s.SignPut(t.Context(), "a/b", blob.SignPutOptions{Expires: time.Minute, Size: 5, SHA256: blobtest.Sum([]byte("hello"))})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"Content-Length": "5", "X-Amz-Checksum-Sha256": "LPJNul+wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ=",
	}, upload.Header)
	assert.Contains(t, upload.URL, "X-Amz-SignedHeaders=content-length%3Bhost%3Bx-amz-checksum-sha256")
}

func TestErrors(t *testing.T) {
	setCredentials(t)
	answer := func(status int, code string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
		}
	}
	other := errors.New("another")
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   error
	}{
		"none":            {answer(404, "NoSuchKey"), blob.ErrNotFound},
		"no bucket":       {answer(404, "NoSuchBucket"), other},
		"swept":           {answer(404, "NoSuchUpload"), blob.ErrTemporary},
		"there":           {answer(412, "PreconditionFailed"), blob.ErrExists},
		"two at once":     {answer(409, "ConditionalRequestConflict"), blob.ErrTemporary},
		"not allowed":     {answer(403, "AccessDenied"), other},
		"too many":        {answer(503, "SlowDown"), blob.ErrTemporary},
		"broken":          {answer(500, "InternalError"), blob.ErrTemporary},
		"full":            {answer(507, "InsufficientStorage"), blob.ErrTemporary},
		"does not know":   {answer(501, "NotImplemented"), other},
		"damaged":         {answer(400, "BadDigest"), blob.ErrTemporary},
		"no answer":       {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, blob.ErrTemporary}, //nolint:forbidigo // breaks the connection
		"a wrong request": {answer(400, "InvalidArgument"), other},
	} {
		t.Run(name, func(t *testing.T) {
			service := httptest.NewServer(test.answer)
			defer service.Close()
			s, err := New(t.Context(), Options{Bucket: "b", Endpoint: service.URL, PathStyle: true})
			require.NoError(t, err)
			s.client = s3.New(s.client.Options(), func(o *s3.Options) { o.Retryer = aws.NopRetryer{} })
			_, err = s.Put(t.Context(), "a", strings.NewReader("x"), 1, blob.PutOptions{})
			require.Error(t, err)
			for _, kind := range []error{blob.ErrNotFound, blob.ErrExists, blob.ErrTemporary} {
				assert.Equal(t, errors.Is(test.want, kind), errors.Is(err, kind), "%v: %v", kind, err)
			}
		})
	}
}

func TestAway(t *testing.T) {
	setCredentials(t)
	service := httptest.NewServer(http.NotFoundHandler())
	service.Close()
	s, err := New(t.Context(), Options{Bucket: "b", Endpoint: service.URL, PathStyle: true})
	require.NoError(t, err)
	_, err = s.Stat(t.Context(), "a")
	require.ErrorIs(t, err, blob.ErrTemporary)
}

func TestCutWhileRead(t *testing.T) {
	setCredentials(t)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("only this"))
	}))
	defer service.Close()
	s, err := New(t.Context(), Options{Bucket: "b", Endpoint: service.URL, PathStyle: true})
	require.NoError(t, err)
	r, info, err := s.Get(t.Context(), "a", blob.Range{})
	require.NoError(t, err)
	defer r.Close()
	assert.EqualValues(t, 100, info.Size)
	_, err = io.ReadAll(r)
	require.ErrorIs(t, err, blob.ErrTemporary)

	// a service that answers all of it, not the range
	_, _, err = s.Get(t.Context(), "a", blob.Range{Offset: 10})
	require.ErrorContains(t, err, "ranges")
	start, info, err := s.Get(t.Context(), "a", blob.Range{Length: 4})
	require.NoError(t, err)
	defer start.Close()
	assert.EqualValues(t, 100, info.Size)
	got, err := io.ReadAll(start)
	require.NoError(t, err)
	assert.Equal(t, "only", string(got))
}

func TestStuckServiceIsLeft(t *testing.T) {
	setCredentials(t)
	release := make(chan struct{})
	service := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer service.Close()
	defer close(release)
	s, err := New(t.Context(), Options{Bucket: "b", Endpoint: service.URL, PathStyle: true})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = s.Put(ctx, "a", strings.NewReader("x"), 1, blob.PutOptions{})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, blob.ErrTemporary)
}

func TestPartSize(t *testing.T) {
	for _, size := range []int64{blob.SizeUnknown, 0, partSize * maxParts} {
		part, err := partSizeFor(size)
		require.NoError(t, err)
		assert.EqualValues(t, partSize, part)
	}
	for _, size := range []int64{partSize*maxParts + 1, 200 << 30, 600 << 30} {
		part, err := partSizeFor(size)
		require.NoError(t, err)
		assert.LessOrEqual(t, (size+part-1)/part, int64(maxParts), "%d bytes", size)
	}
	_, err := partSizeFor(1 << 40)
	assert.ErrorIs(t, err, blob.ErrInvalid)
}

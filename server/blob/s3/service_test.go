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
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	std_log "log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	aws_http "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithy_http "github.com/aws/smithy-go/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

// service is as much of S3 as a write needs, to misbehave as told.
type service struct {
	mu      sync.Mutex
	objects map[string][]byte
	parts   int
	// replacesParts ignores the condition of an object written in parts.
	replacesParts bool
	// onPart is called with each part.
	onPart func()
	// signed is the SHA-256 the last write was signed with.
	signed string
}

func (f *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	query := r.URL.Query()
	if query.Has("partNumber") && f.onPart != nil {
		f.onPart()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	content, exists := f.objects[r.URL.Path]
	refused := exists && r.Header.Get("If-None-Match") == "*"
	switch {
	case query.Has("uploads"):
		fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>1</UploadId></InitiateMultipartUploadResult>")
	case query.Has("partNumber"):
		f.parts++
		w.Header().Set("ETag", "1")
	case r.Method == http.MethodPost: // the last request of an upload
		if refused && !f.replacesParts {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		f.objects[r.URL.Path] = nil
		fmt.Fprint(w, "<CompleteMultipartUploadResult></CompleteMultipartUploadResult>")
	case r.Method == http.MethodPut:
		if refused {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		f.signed = r.Header.Get("X-Amz-Content-Sha256")
		f.objects[r.URL.Path] = body
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case query.Has("list-type"):
		fmt.Fprint(w, "<ListBucketResult></ListBucketResult>")
	case r.Method == http.MethodHead && r.URL.Path == "/b": // the bucket
	case !exists:
		w.WriteHeader(http.StatusNotFound)
	default:
		_, _ = w.Write(content)
	}
}

// storeAt is a store on a service of the tests.
func storeAt(t *testing.T, handler http.Handler, opts Options) *Store {
	t.Helper()
	setCredentials(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	opts.Bucket, opts.Endpoint, opts.PathStyle = "b", server.URL, true
	s, err := New(t.Context(), opts)
	require.NoError(t, err)
	return s
}

func TestProbeKnowsBothConditions(t *testing.T) {
	f := &service{objects: make(map[string][]byte)}
	require.NoError(t, blob.Probe(t.Context(), storeAt(t, f, Options{})))
	assert.Equal(t, 1, f.parts)
	f.replacesParts = true
	assert.ErrorContains(t, blob.Probe(t.Context(), storeAt(t, f, Options{})), "If-None-Match")
}

func TestContentIsHashedOnce(t *testing.T) {
	f := &service{objects: make(map[string][]byte)}
	s := storeAt(t, f, Options{})
	_, err := s.Put(t.Context(), "a", strings.NewReader("x"), 1, blob.PutOptions{})
	require.NoError(t, err)
	assert.Equal(t, "UNSIGNED-PAYLOAD", f.signed, "the checksum is in a header that is signed")
}

// silentReader gives nothing until it is ended.
type silentReader struct {
	started func()
	end     chan struct{}
}

func (r silentReader) Read([]byte) (int, error) {
	r.started()
	<-r.end
	return 0, errors.New("the client left")
}

func TestSilentSourcesHoldNobodyUp(t *testing.T) {
	const silent = 40 // times a part, more than all the memory
	s := storeAt(t, &service{objects: make(map[string][]byte)}, Options{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	end := make(chan struct{})
	var started, ended sync.WaitGroup
	started.Add(silent)
	for i := range silent {
		ended.Go(func() {
			_, err := s.Put(ctx, fmt.Sprintf("silent/%d", i), silentReader{sync.OnceFunc(started.Done), end}, 20<<20, blob.PutOptions{})
			assert.ErrorIs(t, err, blob.ErrSource)
		})
	}
	all := make(chan struct{})
	go func() { started.Wait(); close(all) }()
	select {
	case <-all:
	case <-ctx.Done():
		t.Error("not all of them are read")
	}
	for _, size := range []int64{10, 20 << 20} {
		_, err := s.Put(ctx, "a", bytes.NewReader(make([]byte, size)), size, blob.PutOptions{})
		assert.NoError(t, err)
	}
	close(end)
	ended.Wait()
}

func TestSmallObjectsDoNotWaitForParts(t *testing.T) {
	const sent = maxPartsMemory / partSize
	var stuck sync.WaitGroup
	stuck.Add(sent)
	release := make(chan struct{})
	f := &service{objects: make(map[string][]byte), onPart: func() { stuck.Done(); <-release }}
	s := storeAt(t, f, Options{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var large errgroup.Group
	for i := range sent / parallelParts {
		large.Go(func() error {
			_, err := s.Put(ctx, fmt.Sprintf("large/%d", i), bytes.NewReader(make([]byte, parallelParts*partSize)),
				parallelParts*partSize, blob.PutOptions{})
			return err
		})
	}
	stuck.Wait()
	assert.False(t, s.parts.TryAcquire(1), "the parts take all of theirs")
	_, err := s.Put(ctx, "small", strings.NewReader("x"), 1, blob.PutOptions{})
	assert.NoError(t, err)
	close(release)
	assert.NoError(t, large.Wait())
	assert.True(t, s.parts.TryAcquire(maxPartsMemory))
	assert.True(t, s.wholes.TryAcquire(maxWholesMemory))
}

func TestGetOfWhatWasEmpty(t *testing.T) {
	asked := 0
	s := storeAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if asked == 1 {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		assert.Empty(t, r.Header.Get("Range"))
		fmt.Fprint(w, "replaced meanwhile")
	}), Options{})
	r, info, err := s.Get(t.Context(), "a", blob.Range{Length: 8})
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, "replaced", string(got))
	assert.EqualValues(t, len("replaced meanwhile"), info.Size)
}

func TestStatWithoutTheBucket(t *testing.T) {
	s := storeAt(t, http.NotFoundHandler(), Options{})
	_, err := s.Stat(t.Context(), "a")
	require.ErrorContains(t, err, "no bucket b")
	require.NotErrorIs(t, err, blob.ErrNotFound)
	require.NotErrorIs(t, err, blob.ErrTemporary)

	s = storeAt(t, &service{}, Options{})
	_, err = s.Stat(t.Context(), "a")
	require.ErrorIs(t, err, blob.ErrNotFound)
}

func TestKindOfNoAnswer(t *testing.T) {
	sent := func(err error) error { return &url.Error{Op: "Put", URL: "https://some.example", Err: err} }
	answered := func(status int) error {
		return &aws_http.ResponseError{ResponseError: &smithy_http.ResponseError{
			Response: &smithy_http.Response{Response: &http.Response{StatusCode: status}}, Err: errors.New("an answer"),
		}}
	}
	name := sent(&net.OpError{Op: "dial", Err: &net.DNSError{Name: "minio", Err: "no such host", IsNotFound: true}})
	for _, err := range []error{
		name,
		sent(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}),
		sent(&net.OpError{Op: "read", Err: syscall.ECONNRESET}),
		sent(io.EOF),
		sent(context.DeadlineExceeded),
		fmt.Errorf("%w: %w", errCredentials, sent(&net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH})),
		fmt.Errorf("%w: %w", errCredentials, answered(500)),
	} {
		assert.Equal(t, blob.ErrTemporary, kindOf(err), "%v", err)
	}
	assert.ErrorContains(t, fail(t.Context(), "stat", "a", name), "minio", "the name is told")
	for _, err := range []error{
		sent(x509.UnknownAuthorityError{}),
		sent(errors.New("http: server gave HTTP response to HTTPS client")),
		sent(&net.OpError{Op: "remote error", Err: errors.New("tls: handshake failure")}),
		fmt.Errorf("%w: %w", errCredentials, errors.New("none")),
		fmt.Errorf("%w: %w", errCredentials, answered(404)),
	} {
		assert.NoError(t, kindOf(err), "%v", err)
	}
}

func TestEndpointThatIsNotUnderstood(t *testing.T) {
	setCredentials(t)
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	secure := httptest.NewUnstartedServer(http.NotFoundHandler())
	secure.Config.ErrorLog = std_log.New(io.Discard, "", 0)
	secure.StartTLS()
	defer secure.Close()
	for _, endpoint := range []string{secure.URL, strings.Replace(plain.URL, "http:", "https:", 1)} {
		s, err := New(t.Context(), Options{Bucket: "b", Endpoint: endpoint, PathStyle: true})
		require.NoError(t, err)
		_, err = s.Stat(t.Context(), "a")
		require.Error(t, err)
		assert.NotErrorIs(t, err, blob.ErrTemporary)
	}
}

func TestLinksForOthers(t *testing.T) {
	get := blob.SignGetOptions{Expires: time.Hour}
	put := blob.SignPutOptions{Expires: time.Hour, Size: 1, SHA256: strings.Repeat("0", 64)}
	s := storeAt(t, http.NotFoundHandler(), Options{LinksEndpoint: "https://files.example"})
	link, err := s.SignGet(t.Context(), "a", get)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(link.URL, "https://files.example/b/objects/a?"), link.URL)
	link, err = s.SignPut(t.Context(), "a", put)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(link.URL, "https://files.example/b/objects/a?"), link.URL)
	assert.WithinDuration(t, time.Now().Add(time.Hour), link.Expires, time.Minute)

	// they work no longer than what they are signed with
	ends := time.Now().Add(10 * time.Minute)
	s.client = s3.New(s.client.Options(), func(o *s3.Options) {
		o.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "a", SecretAccessKey: "b", CanExpire: true, Expires: ends}, nil
		})
	})
	link, err = s.SignGet(t.Context(), "a", get)
	require.NoError(t, err)
	assert.WithinDuration(t, ends, link.Expires, 0)
	link, err = s.SignPut(t.Context(), "a", put)
	require.NoError(t, err)
	assert.WithinDuration(t, ends, link.Expires, 0)

	s = storeAt(t, http.NotFoundHandler(), Options{NoLinks: true})
	_, err = s.SignGet(t.Context(), "a", get)
	require.ErrorIs(t, err, blob.ErrUnsupported)
	_, err = s.SignPut(t.Context(), "a", put)
	require.ErrorIs(t, err, blob.ErrUnsupported)
}

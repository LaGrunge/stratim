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

package blob_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
)

// linked is a store whose links to write lead to url.
type linked struct {
	blob.Store
	url string
}

func (l linked) SignPut(_ context.Context, _ string, opts blob.SignPutOptions) (blob.SignedURL, error) {
	return blob.SignedURL{Method: http.MethodPut, URL: l.url, Header: map[string]string{"X-Sum": opts.SHA256}, Expires: time.Now().Add(opts.Expires)}, nil
}

func TestCheckPutLinks(t *testing.T) {
	s, err := file.New(t.TempDir())
	require.NoError(t, err)
	defer s.Close()
	require.ErrorIs(t, blob.CheckPutLinks(t.Context(), s), blob.ErrUnsupported)

	serve := func(answer func(right bool) int) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			sum := sha256.Sum256(body)
			w.WriteHeader(answer(hex.EncodeToString(sum[:]) == r.Header.Get("X-Sum")))
		}))
		defer srv.Close()
		return blob.CheckPutLinks(t.Context(), linked{s, srv.URL})
	}
	require.NoError(t, serve(func(right bool) int {
		if right {
			return http.StatusOK
		}
		return http.StatusBadRequest
	}))
	err = serve(func(bool) int { return http.StatusOK })
	require.ErrorContains(t, err, "another content")
	require.NotErrorIs(t, err, blob.ErrTemporary)
	require.ErrorContains(t, serve(func(bool) int { return http.StatusForbidden }), "does not take")
	require.ErrorIs(t, serve(func(bool) int { return http.StatusServiceUnavailable }), blob.ErrTemporary)

	err = blob.CheckPutLinks(t.Context(), linked{s, "http://127.0.0.1:1/?signature=s"})
	require.ErrorIs(t, err, blob.ErrTemporary)
	assert.NotContains(t, err.Error(), "signature")
}

func TestID(t *testing.T) {
	dir := t.TempDir()
	open := func(dir string) blob.Store {
		s, err := file.New(dir)
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	ids := make(chan string, 8)
	for range cap(ids) { // servers that start at once
		s := open(dir)
		go func() {
			id, err := blob.ID(t.Context(), s)
			assert.NoError(t, err)
			ids <- id
		}()
	}
	id := <-ids
	assert.Len(t, id, 26)
	for range cap(ids) - 1 {
		assert.Equal(t, id, <-ids)
	}
	other, err := blob.ID(t.Context(), open(t.TempDir()))
	require.NoError(t, err)
	assert.NotEqual(t, id, other)
	_, err = blob.ID(t.Context(), blob.Unusable(io.ErrUnexpectedEOF))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	_, err = open(dir).Put(t.Context(), "store-id", strings.NewReader("Not One"), 7, blob.PutOptions{})
	require.NoError(t, err)
	_, err = blob.ID(t.Context(), open(dir))
	require.ErrorContains(t, err, "does not have its ID")
}

func TestFree(t *testing.T) {
	s, err := file.New(t.TempDir())
	require.NoError(t, err)
	defer s.Close()
	measured, err := blob.Measure(s, prometheus.NewRegistry())
	require.NoError(t, err)
	free, err := blob.Free(measured)
	require.NoError(t, err)
	assert.Positive(t, free)
	_, err = blob.Free(linked{})
	require.ErrorIs(t, err, blob.ErrUnsupported)
	_, err = blob.Free(blob.Unusable(io.ErrUnexpectedEOF))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

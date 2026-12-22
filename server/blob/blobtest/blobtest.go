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

// Package blobtest has the tests every blob.Store passes.
package blobtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
)

// large is more than any store writes at once.
const large = 20 << 20

// Content is size bytes, others for each seed.
func Content(seed uint64, size int) []byte {
	b := make([]byte, size)
	_, _ = rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8)}).Read(b)
	return b
}

// Sum is the SHA-256 of b in hex.
func Sum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// put writes an object and has it succeed.
func put(t *testing.T, s blob.Store, key string, content []byte) {
	t.Helper()
	_, err := s.Put(t.Context(), key, bytes.NewReader(content), int64(len(content)), blob.PutOptions{})
	require.NoError(t, err)
}

// read reads a range of an object.
func read(t *testing.T, s blob.Store, key string, rng blob.Range) ([]byte, blob.Info) {
	t.Helper()
	r, info, err := s.Get(t.Context(), key, rng)
	require.NoError(t, err)
	defer r.Close()
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	return b, info
}

// same compares contents without printing them.
func same(t *testing.T, want, got []byte) {
	t.Helper()
	assert.True(t, bytes.Equal(want, got), "%d bytes read, want %d, or others", len(got), len(want))
}

// none has the store have no object with the key, by any method.
func none(t *testing.T, s blob.Store, key string) {
	t.Helper()
	_, err := s.Stat(t.Context(), key)
	require.ErrorIs(t, err, blob.ErrNotFound)
	_, _, err = s.Get(t.Context(), key, blob.Range{})
	require.ErrorIs(t, err, blob.ErrNotFound)
	page, err := s.List(t.Context(), key, "", 1)
	require.NoError(t, err)
	for _, object := range page.Objects { // the first one, if it is there
		require.NotEqual(t, key, object.Key)
	}
}

// noneLeft has the store have nothing left of writes that failed.
func noneLeft(t *testing.T, s blob.Store) {
	t.Helper()
	// into the future: what was begun this second is old too
	n, err := s.Sweep(t.Context(), -time.Minute)
	require.NoError(t, err)
	assert.Zero(t, n, "unfinished writes were left")
}

// Run runs the tests in parallel, each on an empty store of its own that
// open gives.
func Run(t *testing.T, open func(t *testing.T) blob.Store) {
	for _, test := range []struct {
		name string
		run  func(*testing.T, blob.Store)
	}{
		{"what is written is read", testRoundTrip},
		{"a write replaces", testReplace},
		{"other than announced", testMismatch},
		{"only if absent", testIfAbsent},
		{"one of many writers", testOneWriter},
		{"readers while it is replaced", testReadersWhileReplaced},
		{"not seen before its end", testNotSeenBeforeEnd},
		{"the source fails", testSourceFails},
		{"canceled", testCanceled},
		{"ranges", testRanges},
		{"none", testNone},
		{"delete while written", testDeleteWhileWritten},
		{"list", testList},
		{"list more than a page", testListPages},
		{"arguments", testArguments},
		{"links", testLinks},
		{"probe", testProbe},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.run(t, open(t))
		})
	}
}

func testRoundTrip(t *testing.T, s blob.Store) {
	const part = 8 << 20 // that of S3
	for _, size := range []int{0, 1, 1000, part - 1, part, part + 1, large} {
		content := Content(uint64(size), size)
		for _, announced := range []int64{int64(size), blob.SizeUnknown} {
			for _, sum := range []string{"", Sum(content)} {
				key := fmt.Sprintf("size/%d", size)
				start := time.Now()
				written, err := s.Put(t.Context(), key, bytes.NewReader(content), announced, blob.PutOptions{SHA256: sum})
				require.NoError(t, err)
				assert.Equal(t, blob.Written{Size: int64(size), SHA256: Sum(content)}, written)

				got, info := read(t, s, key, blob.Range{})
				same(t, content, got)
				assert.Equal(t, key, info.Key)
				assert.EqualValues(t, size, info.Size)
				assert.WithinDuration(t, start, info.ModTime, time.Minute)
				stat, err := s.Stat(t.Context(), key)
				require.NoError(t, err)
				assert.EqualValues(t, size, stat.Size)
				assert.WithinDuration(t, info.ModTime, stat.ModTime, time.Second)
			}
		}
	}
	noneLeft(t, s)
}

func testReplace(t *testing.T, s blob.Store) {
	for _, size := range []int{large, 0, 10} {
		content := Content(1, size)
		put(t, s, "a", content)
		got, _ := read(t, s, "a", blob.Range{})
		same(t, content, got)
	}
}

func testMismatch(t *testing.T, s blob.Store) {
	put(t, s, "kept", []byte("before"))
	for _, size := range []int{0, 100, large} {
		content := Content(2, size)
		for name, try := range map[string]struct {
			size int64
			sum  string
		}{
			"shorter":              {int64(size) + 1, ""},
			"another sum":          {int64(size), Sum([]byte("another"))},
			"another sum, no size": {blob.SizeUnknown, Sum([]byte("another"))},
			"longer":               {int64(size) - 1, ""},
		} {
			if try.size < 0 && try.sum == "" {
				continue // nothing is shorter than nothing
			}
			for _, key := range []string{"new", "kept"} {
				_, err := s.Put(t.Context(), key, bytes.NewReader(content), try.size, blob.PutOptions{SHA256: try.sum})
				require.ErrorIs(t, err, blob.ErrMismatch, "%s, %d bytes", name, size)
			}
			none(t, s, "new")
		}
	}
	got, _ := read(t, s, "kept", blob.Range{})
	assert.Equal(t, "before", string(got))
	noneLeft(t, s)
}

func testIfAbsent(t *testing.T, s blob.Store) {
	for _, size := range []int{5, large} {
		key := fmt.Sprintf("a/%d", size)
		first, second := Content(1, size), Content(2, size)
		_, err := s.Put(t.Context(), key, bytes.NewReader(first), int64(size), blob.PutOptions{IfAbsent: true})
		require.NoError(t, err)
		for _, announced := range []int64{int64(size), blob.SizeUnknown} {
			_, err = s.Put(t.Context(), key, bytes.NewReader(second), announced, blob.PutOptions{IfAbsent: true})
			require.ErrorIs(t, err, blob.ErrExists)
		}
		got, _ := read(t, s, key, blob.Range{})
		same(t, first, got)
		// once deleted it is absent
		require.NoError(t, s.Delete(t.Context(), key))
		_, err = s.Put(t.Context(), key, bytes.NewReader(second), int64(size), blob.PutOptions{IfAbsent: true})
		require.NoError(t, err)
	}
	noneLeft(t, s)
}

func testOneWriter(t *testing.T, s blob.Store) {
	const writers = 8
	for _, size := range []int{1000, 9 << 20} {
		key := fmt.Sprintf("race/%d", size)
		errs := make([]error, writers)
		// all of them are past any early look before the first one ends
		var ready, wg sync.WaitGroup
		ready.Add(writers)
		for i := range writers {
			wg.Go(func() {
				content := Content(uint64(i), size)
				last := &hookReader{r: bytes.NewReader(content[size-1:]), before: func() { ready.Done(); ready.Wait() }}
				_, errs[i] = s.Put(t.Context(), key, io.MultiReader(bytes.NewReader(content[:size-1]), last),
					int64(size), blob.PutOptions{IfAbsent: true})
			})
		}
		wg.Wait()
		winner := slices.Index(errs, nil)
		require.NotEqual(t, -1, winner, "%v", errs)
		for i, err := range errs {
			if i != winner {
				assert.Truef(t, errors.Is(err, blob.ErrExists) || errors.Is(err, blob.ErrTemporary), "writer %d: %v", i, err)
			}
		}
		got, _ := read(t, s, key, blob.Range{})
		same(t, Content(uint64(winner), size), got)
	}
	noneLeft(t, s)
}

// hookReader calls before ahead of its first read.
type hookReader struct {
	r      io.Reader
	before func()
}

func (r *hookReader) Read(p []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.r.Read(p)
}

func testReadersWhileReplaced(t *testing.T, s blob.Store) {
	const size, rounds = 300_000, 15
	versions := make(map[string]bool)
	contents := make([][]byte, 2)
	for i := range contents {
		contents[i] = Content(uint64(i), size+i)
		versions[Sum(contents[i])] = true
	}
	put(t, s, "a", contents[0])
	stop := make(chan struct{})
	var readers errgroup.Group
	for range 3 {
		readers.Go(func() error {
			for {
				select {
				case <-stop:
					return nil
				default:
				}
				r, info, err := s.Get(t.Context(), "a", blob.Range{})
				if err != nil {
					return err
				}
				b, err := io.ReadAll(r)
				r.Close()
				if err != nil {
					return err
				}
				if !versions[Sum(b)] || int64(len(b)) != info.Size {
					return fmt.Errorf("read %d bytes of %d that were not written so", len(b), info.Size)
				}
			}
		})
	}
	var writers errgroup.Group
	for _, content := range contents {
		writers.Go(func() error {
			for range rounds {
				if _, err := s.Put(t.Context(), "a", bytes.NewReader(content), blob.SizeUnknown, blob.PutOptions{}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	assert.NoError(t, writers.Wait())
	close(stop)
	assert.NoError(t, readers.Wait())
}

func testNotSeenBeforeEnd(t *testing.T, s blob.Store) {
	for _, size := range []int{1000, large} {
		content := Content(3, size)
		key := fmt.Sprintf("slow/%d", size)
		looked := false
		last := &hookReader{r: bytes.NewReader(content[size-1:]), before: func() {
			none(t, s, key)
			looked = true
		}}
		_, err := s.Put(t.Context(), key, io.MultiReader(bytes.NewReader(content[:size-1]), last), int64(size), blob.PutOptions{})
		require.NoError(t, err)
		assert.True(t, looked)
		got, _ := read(t, s, key, blob.Range{})
		same(t, content, got)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func testSourceFails(t *testing.T, s blob.Store) {
	broken := errors.New("the connection broke")
	for _, size := range []int{0, 1000, large} {
		for _, announced := range []int64{int64(size) + 10, blob.SizeUnknown} {
			r := io.MultiReader(bytes.NewReader(Content(4, size)), failingReader{broken})
			_, err := s.Put(t.Context(), "a", r, announced, blob.PutOptions{})
			require.ErrorIs(t, err, broken)
			require.ErrorIs(t, err, blob.ErrSource)
			require.NotErrorIs(t, err, blob.ErrTemporary)
			none(t, s, "a")
		}
	}
	noneLeft(t, s)
}

func testCanceled(t *testing.T, s blob.Store) {
	stopped := errors.New("stopped")
	for _, size := range []int{1000, large} {
		ctx, cancel := context.WithCancelCause(t.Context())
		content := Content(5, size)
		r := io.MultiReader(bytes.NewReader(content[:size/2]),
			&hookReader{r: bytes.NewReader(content[size/2:]), before: func() { cancel(stopped) }})
		_, err := s.Put(ctx, "a", r, int64(size), blob.PutOptions{})
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, blob.ErrTemporary)
		none(t, s, "a")

		put(t, s, "b", content)
		_, _, err = s.Get(ctx, "b", blob.Range{})
		require.ErrorIs(t, err, context.Canceled)
		_, err = s.Stat(ctx, "b")
		require.ErrorIs(t, err, context.Canceled)
		_, err = s.List(ctx, "", "", 1)
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, s.Delete(ctx, "b"), context.Canceled)

		// a read that began ends
		ctx, cancel = context.WithCancelCause(t.Context())
		body, _, err := s.Get(ctx, "b", blob.Range{})
		require.NoError(t, err)
		_, err = io.ReadFull(body, make([]byte, 10))
		require.NoError(t, err)
		cancel(stopped)
		if size == large { // of a small one the rest may be here already
			_, err = io.Copy(io.Discard, body)
			require.ErrorIs(t, err, context.Canceled)
		}
		body.Close()
	}
	noneLeft(t, s)
}

func testRanges(t *testing.T, s blob.Store) {
	const size = 1000
	content := Content(6, size)
	put(t, s, "a", content)
	put(t, s, "empty", nil)
	for _, r := range []struct{ offset, length, from, to int64 }{
		{0, 0, 0, size},
		{0, 1, 0, 1},
		{0, size, 0, size},
		{0, size + 1, 0, size},
		{1, 0, 1, size},
		{10, 20, 10, 30},
		{size - 1, 0, size - 1, size},
		{size - 1, 1, size - 1, size},
		{size - 1, 100, size - 1, size},
		{size - 10, 1<<63 - 1, size - 10, size},
	} {
		got, info := read(t, s, "a", blob.Range{Offset: r.offset, Length: r.length})
		assert.Truef(t, bytes.Equal(content[r.from:r.to], got), "%+v: %d bytes", r, len(got))
		assert.EqualValues(t, size, info.Size, "%+v: the size is that of the object", r)
		assert.False(t, info.ModTime.IsZero())
	}
	for _, rng := range []blob.Range{{Offset: size}, {Offset: size, Length: 1}, {Offset: size + 5}} {
		_, _, err := s.Get(t.Context(), "a", rng)
		assert.ErrorIs(t, err, blob.ErrRange, "%+v", rng)
	}
	for _, rng := range []blob.Range{{}, {Length: 5}} {
		got, info := read(t, s, "empty", rng)
		assert.Empty(t, got)
		assert.Zero(t, info.Size)
	}
	_, _, err := s.Get(t.Context(), "empty", blob.Range{Offset: 1})
	assert.ErrorIs(t, err, blob.ErrRange)
	_, _, err = s.Get(t.Context(), "none", blob.Range{Offset: 1})
	assert.ErrorIs(t, err, blob.ErrNotFound)
}

func testNone(t *testing.T, s blob.Store) {
	none(t, s, "a")
	none(t, s, "a/b/c")
	assert.NoError(t, s.Delete(t.Context(), "a/b"))
	put(t, s, "a/b", []byte("x"))
	none(t, s, "a")
	none(t, s, "a/b/c")
	assert.NoError(t, s.Delete(t.Context(), "a"))
	require.NoError(t, s.Delete(t.Context(), "a/b"))
	none(t, s, "a/b")
	assert.NoError(t, s.Delete(t.Context(), "a/b"))
}

func testDeleteWhileWritten(t *testing.T, s blob.Store) {
	var group errgroup.Group
	for i := range 4 {
		group.Go(func() error {
			key := fmt.Sprintf("shared/dir/%d", i)
			for range 25 {
				if _, err := s.Put(t.Context(), key, strings.NewReader("x"), 1, blob.PutOptions{}); err != nil {
					return err
				}
				if _, err := s.Stat(t.Context(), key); err != nil {
					return err
				}
				if err := s.Delete(t.Context(), key); err != nil {
					return err
				}
			}
			return nil
		})
	}
	assert.NoError(t, group.Wait())
}

// keysOf are the keys of all pages of limit objects.
func keysOf(t *testing.T, s blob.Store, prefix, after string, limit int) []string {
	t.Helper()
	keys := []string{}
	for {
		page, err := s.List(t.Context(), prefix, after, limit)
		require.NoError(t, err)
		require.LessOrEqual(t, len(page.Objects), limit)
		for _, object := range page.Objects {
			keys = append(keys, object.Key)
			assert.EqualValues(t, len(object.Key), object.Size)
			assert.WithinDuration(t, time.Now(), object.ModTime, time.Hour)
		}
		if page.Next == "" {
			return keys
		}
		require.Greater(t, page.Next, after, "the pages go on")
		after = page.Next
	}
}

func testList(t *testing.T, s blob.Store) {
	assert.Empty(t, keysOf(t, s, "", "", 10))
	// in the order of their bytes: "-" and "." come before "/", 0 after it
	keys := []string{"a-b", "a.b", "a/b-c", "a/b/c", "a/b/d", "a/b0", "a0", "b/a", "b/b/b/b", "c"}
	for _, key := range keys {
		put(t, s, key, []byte(key))
	}
	for limit := 1; limit <= len(keys)+1; limit++ {
		assert.Equal(t, keys, keysOf(t, s, "", "", limit), "pages of %d", limit)
	}
	for _, prefix := range []string{"a", "a/", "a/b", "a/b/", "b", "b/b/b/", "c", "d", "d/e", "a/b/c/", "a-"} {
		for _, after := range []string{"", "a", "a/", "a/b", "a/bb", "b", "zz"} {
			want := slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
				return !strings.HasPrefix(key, prefix) || key <= after
			})
			for _, limit := range []int{1, 2, 100} {
				assert.Equal(t, want, append([]string{}, keysOf(t, s, prefix, after, limit)...), "prefix %q after %q", prefix, after)
			}
		}
	}
	page, err := s.List(t.Context(), "", "", len(keys))
	require.NoError(t, err)
	assert.Empty(t, page.Next, "a page that has the last one is the last")
}

func testListPages(t *testing.T, s blob.Store) {
	const n = blob.MaxListLimit + 50
	want := make([]string, n)
	var group errgroup.Group
	group.SetLimit(16)
	for i := range n {
		want[i] = fmt.Sprintf("sha256/%02x/%05d", i/20, i)
		group.Go(func() error {
			_, err := s.Put(t.Context(), want[i], strings.NewReader(want[i]), int64(len(want[i])), blob.PutOptions{})
			return err
		})
	}
	require.NoError(t, group.Wait())
	page, err := s.List(t.Context(), "", "", blob.MaxListLimit)
	require.NoError(t, err)
	assert.Len(t, page.Objects, blob.MaxListLimit)
	assert.NotEmpty(t, page.Next)
	assert.Equal(t, want, keysOf(t, s, "", "", blob.MaxListLimit))
	assert.Equal(t, want, keysOf(t, s, "sha256/", "", 333))
}

func testArguments(t *testing.T, s blob.Store) {
	for _, key := range []string{
		"", "/", "/a", "a/", "a//b", ".", "..", "../a", "a/../../b", "a/./b", ".hidden", "a/.b", `a\b`, `..\a`, "A", "a b",
		"a\x00", "a~", "a:b", "ä", "%2e%2e/a", strings.Repeat("a", 201), strings.Repeat("a/", 300) + "a",
	} {
		_, err := s.Put(t.Context(), key, strings.NewReader("x"), 1, blob.PutOptions{})
		assert.ErrorIs(t, err, blob.ErrInvalid, "put %q", key)
		_, _, err = s.Get(t.Context(), key, blob.Range{})
		assert.ErrorIs(t, err, blob.ErrInvalid, "get %q", key)
		_, err = s.Stat(t.Context(), key)
		assert.ErrorIs(t, err, blob.ErrInvalid, "stat %q", key)
		assert.ErrorIs(t, s.Delete(t.Context(), key), blob.ErrInvalid, "delete %q", key)
		_, err = s.SignGet(t.Context(), key, blob.SignGetOptions{Expires: time.Minute})
		assert.ErrorIs(t, err, blob.ErrInvalid, "sign %q", key)
		_, err = s.SignPut(t.Context(), key, blob.SignPutOptions{Expires: time.Minute, SHA256: Sum(nil)})
		assert.ErrorIs(t, err, blob.ErrInvalid, "sign %q", key)
	}
	for _, prefix := range []string{"/", "/a", "../", "..", "a/../b", "a//", "a//b", "A", "a/."} {
		_, err := s.List(t.Context(), prefix, "", 1)
		assert.ErrorIs(t, err, blob.ErrInvalid, "list %q", prefix)
	}
	for _, limit := range []int{-1, 0, blob.MaxListLimit + 1} {
		_, err := s.List(t.Context(), "", "", limit)
		assert.ErrorIs(t, err, blob.ErrInvalid, "limit %d", limit)
	}
	_, err := s.Put(t.Context(), "a", strings.NewReader("x"), -2, blob.PutOptions{})
	assert.ErrorIs(t, err, blob.ErrInvalid)
	for _, sum := range []string{"abc", strings.ToUpper(Sum([]byte("x"))), strings.Repeat("g", 64)} {
		_, err := s.Put(t.Context(), "a", strings.NewReader("x"), 1, blob.PutOptions{SHA256: sum})
		assert.ErrorIs(t, err, blob.ErrInvalid)
	}
	for _, rng := range []blob.Range{{Offset: -1}, {Length: -1}} {
		_, _, err := s.Get(t.Context(), "a", rng)
		assert.ErrorIs(t, err, blob.ErrInvalid)
	}
	for _, expires := range []time.Duration{0, -time.Second, blob.MaxLinkExpiry + time.Second} {
		_, err := s.SignGet(t.Context(), "a", blob.SignGetOptions{Expires: expires})
		assert.ErrorIs(t, err, blob.ErrInvalid)
	}
	_, err = s.SignPut(t.Context(), "a", blob.SignPutOptions{Expires: time.Minute, Size: 1})
	assert.ErrorIs(t, err, blob.ErrInvalid, "no link writes just anything")
	assert.Empty(t, keysOf(t, s, "", "", 10))
}

// follow makes the request of a link, with body instead of what it is for.
func follow(t *testing.T, signed blob.SignedURL, body []byte, change func(*http.Request)) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), signed.Method, signed.URL, bytes.NewReader(body))
	require.NoError(t, err)
	for name, value := range signed.Header {
		if name != "Content-Length" { // that of the body
			req.Header.Set(name, value)
		}
	}
	if change != nil {
		change(req)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, b
}

func testLinks(t *testing.T, s blob.Store) {
	content := Content(7, 5000)
	get := blob.SignGetOptions{
		Expires: time.Minute, ContentType: "text/plain; charset=utf-8", ContentDisposition: `attachment; filename="the log.txt"`,
	}
	link, err := s.SignGet(t.Context(), "a/b", get)
	if errors.Is(err, blob.ErrUnsupported) {
		_, err = s.SignPut(t.Context(), "a/b", blob.SignPutOptions{Expires: time.Minute, SHA256: Sum(nil)})
		require.ErrorIs(t, err, blob.ErrUnsupported)
		return
	}
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(time.Minute), link.Expires, 10*time.Second)
	status, _, _ := follow(t, link, nil, nil)
	assert.Equal(t, http.StatusNotFound, status)

	upload, err := s.SignPut(t.Context(), "a/b", blob.SignPutOptions{
		Expires: time.Minute, Size: int64(len(content)), SHA256: Sum(content), IfAbsent: true,
	})
	require.NoError(t, err)
	assert.Equal(t, http.MethodPut, upload.Method)
	assert.Equal(t, "5000", upload.Header["Content-Length"])

	// only what it was made for
	other := Content(8, len(content))
	for name, try := range map[string]struct {
		body   []byte
		change func(*http.Request)
	}{
		"another content": {body: other},
		"another content with its sum": {body: other, change: func(r *http.Request) {
			r.Header.Set("X-Amz-Checksum-Sha256", "ypeBEsobvcr6wjGzmiPcTaeG7/gUfE5yuYB3ha/uSLs=")
		}},
		"another size": {body: content[:100]},
		"no condition": {body: content, change: func(r *http.Request) { r.Header.Del("If-None-Match") }},
		"another object": {body: content, change: func(r *http.Request) {
			r.URL.Path = strings.Replace(r.URL.Path, "a/b", "a/c", 1)
		}},
	} {
		status, _, _ := follow(t, upload, try.body, try.change)
		assert.GreaterOrEqual(t, status, http.StatusBadRequest, name)
		none(t, s, "a/b")
		none(t, s, "a/c")
	}

	status, _, body := follow(t, upload, content, nil)
	require.Equal(t, http.StatusOK, status, "%s", body)
	stat, err := s.Stat(t.Context(), "a/b")
	require.NoError(t, err)
	assert.EqualValues(t, len(content), stat.Size)
	status, _, _ = follow(t, upload, content, nil)
	assert.Equal(t, http.StatusPreconditionFailed, status, "it is there")

	status, header, body := follow(t, link, nil, nil)
	require.Equal(t, http.StatusOK, status)
	same(t, content, body)
	assert.Equal(t, get.ContentType, header.Get("Content-Type"))
	assert.Equal(t, get.ContentDisposition, header.Get("Content-Disposition"))
	status, _, body = follow(t, link, nil, func(r *http.Request) { r.Header.Set("Range", "bytes=10-19") })
	assert.Equal(t, http.StatusPartialContent, status)
	same(t, content[10:20], body)

	short, err := s.SignGet(t.Context(), "a/b", blob.SignGetOptions{Expires: time.Second})
	require.NoError(t, err)
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		resp, err := http.Get(short.URL) //nolint:noctx // of the test only
		if !assert.NoError(c, err) {
			return
		}
		resp.Body.Close()
		assert.Equal(c, http.StatusForbidden, resp.StatusCode)
	}, 5*time.Second, 300*time.Millisecond, "the link expires")

	_, err = s.SignPut(t.Context(), "big", blob.SignPutOptions{Expires: time.Minute, Size: 6 << 30, SHA256: Sum(content)})
	assert.ErrorIs(t, err, blob.ErrUnsupported, "S3 takes 5 GiB in one request")
}

func testProbe(t *testing.T, s blob.Store) {
	require.NoError(t, blob.Probe(t.Context(), s))
	assert.Empty(t, keysOf(t, s, "", "", 10), "it leaves nothing")
	noneLeft(t, s)
}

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

// Package blob keeps the files of the server: opaque objects under keys, in
// a directory (blob/file) or in a bucket (blob/s3).
//
// What an object is called, whose it is and what refers to it is kept in the
// database: an object is written first and referred to after, so a reader
// that finds the reference finds the object.
//
// Every write has a key of its own, as a random one, that is never used
// again, also not after the object is deleted; which key has the content of
// a SHA-256 the database tells. So the content need not be known before it
// is written, and an object can be deleted: in a transaction its row is
// marked dead, if nothing refers to it, and from then on nothing new may;
// then the object is deleted, and the row last. Whoever writes the same
// content meanwhile writes another object. The age of an object, as its
// ModTime, does not tell that it can be deleted.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	// ErrNotFound: there is no object with the key.
	ErrNotFound = errors.New("no such object")
	// ErrExists: PutOptions.IfAbsent was asked for and there is an object
	// with the key. It may be one's own, if a store was asked again after
	// its answer was lost.
	ErrExists = errors.New("the object exists")
	// ErrMismatch: what was to be written is not of the size or the SHA-256
	// told. Nothing was written.
	ErrMismatch = errors.New("the content is not what was announced")
	// ErrRange: the range starts after the end of the object.
	ErrRange = errors.New("the range is not within the object")
	// ErrInvalid: a key, a size or an option no store takes.
	ErrInvalid = errors.New("invalid argument")
	// ErrSource: the reader given to Put failed, not the store.
	ErrSource = errors.New("could not read what to write")
	// ErrTemporary: the store could not do it now, and may later: it is
	// full, overloaded or away.
	ErrTemporary = errors.New("the store is not able to now")
	// ErrUnsupported: the store has no direct links, or none for an object
	// this large. The server moves the bytes itself.
	ErrUnsupported = errors.ErrUnsupported
)

// SizeUnknown is the size to give to Put when it is not known.
const SizeUnknown int64 = -1

// Store keeps objects under keys, see CheckKey. An object is seen whole or
// not at all, by any method and in any process, and once Put returned it
// stays through a crash. Its errors are those above, those of the context,
// or, for what no retry mends, others.
type Store interface {
	// Put writes an object of size bytes, or of as many as r has with
	// SizeUnknown. It replaces the one with the key, unless
	// PutOptions.IfAbsent is set. It never holds the object in memory, but may
	// hold some MiB of it while it waits for r: the caller bounds how many
	// writes there are at a time. Once ctx is done it stops between two reads
	// of r: a read that blocks has to end by itself. Not all of r is read if
	// it fails.
	Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) (Written, error)
	// Get reads an object, or the range of it. The Info is of the whole
	// object. The reads fail once ctx is done. The caller closes the reader.
	Get(ctx context.Context, key string, rng Range) (io.ReadCloser, Info, error)
	Stat(ctx context.Context, key string) (Info, error)
	// Delete deletes an object; that there is none is no error.
	Delete(ctx context.Context, key string) error
	// List gives the objects whose keys start with prefix, "" for all, and
	// come after the key after, "" for the first page: in the order of the
	// bytes of their keys, limit at most, which is 1 to MaxListLimit.
	List(ctx context.Context, prefix, after string, limit int) (Page, error)
	// SignGet makes a link that reads an object, for who has no other access
	// to the store. It does not look whether there is one.
	SignGet(ctx context.Context, key string, opts SignGetOptions) (SignedURL, error)
	// SignPut makes a link that writes one object, whose size and SHA-256
	// the store checks: nothing else can be written with it. Stat tells
	// whether it was.
	SignPut(ctx context.Context, key string, opts SignPutOptions) (SignedURL, error)
	// Sweep deletes what is left of writes that did not end, as those of a
	// server killed, and were started before olderThan ago. It gives how
	// many it deleted.
	Sweep(ctx context.Context, olderThan time.Duration) (int, error)
}

// PutOptions are those of Put.
type PutOptions struct {
	// SHA256 is what the content must have, in lower case hex; "" if it is
	// not known.
	SHA256 string
	// IfAbsent writes only if there is no object with the key: of many
	// writers at once one succeeds, the others get ErrExists.
	IfAbsent bool
}

// Written is what Put wrote.
type Written struct {
	Size int64
	// SHA256 is that of the content, in lower case hex.
	SHA256 string
}

// Info tells of an object.
type Info struct {
	Key  string
	Size int64
	// ModTime is about when it was written: of one S3 got in parts it is
	// when that began.
	ModTime time.Time
}

// Range is a part of an object; the zero one is all of it.
type Range struct {
	Offset int64
	// Length may go past the end, which cuts it; 0 is to the end.
	Length int64
}

// Page is a page of a list.
type Page struct {
	Objects []Info
	// Next is what to give as after for the next page; "" on the last one.
	Next string
}

// SignGetOptions are those of SignGet.
type SignGetOptions struct {
	// Expires is for how long the link works: 1s to MaxLinkExpiry.
	Expires time.Duration
	// ContentType and ContentDisposition are what the answer has in these
	// headers; left to the store if empty.
	ContentType        string
	ContentDisposition string
}

// SignPutOptions are those of SignPut; Size, SHA256 and Expires are needed.
type SignPutOptions struct {
	Expires  time.Duration
	Size     int64
	SHA256   string
	IfAbsent bool
}

// SignedURL is a request anybody can make until it expires.
type SignedURL struct {
	Method string
	URL    string
	// Header has the headers the request must be sent with, Content-Length
	// among them.
	Header map[string]string
	// Expires is when it stops to work; earlier if the credentials it was
	// signed with do.
	Expires time.Time
}

const (
	// MaxKeyLen is how long a key may be.
	MaxKeyLen = 512
	// How long a part of a key between slashes may be: a
	// file name of 255 bytes with room for what a store adds.
	maxSegmentLen = 200
	// MaxListLimit is how many objects a page may have.
	MaxListLimit = 1000
	// MaxLinkExpiry is for how long a link may work.
	MaxLinkExpiry = 7 * 24 * time.Hour

	sha256HexLen = 64
)

// CheckKey tells whether a store takes a key: parts of a-z, 0-9, "-", "_"
// and ".", with a slash between two, none starting with a ".". That is less
// than either store could take, so that a key means the same in both, also
// on a disk that takes upper and lower case for the same. The names that
// people give belong in the database. No key should be another one with a
// slash and more after it: not every service that speaks S3 has a and a/b.
func CheckKey(key string) error {
	if key == "" || len(key) > MaxKeyLen {
		return fmt.Errorf("%w: a key of %d bytes, want 1 to %d", ErrInvalid, len(key), MaxKeyLen)
	}
	for segment := range strings.SplitSeq(key, "/") {
		if segment == "" || !validSegment(segment) {
			return fmt.Errorf("%w: key %q", ErrInvalid, key)
		}
	}
	return nil
}

// validSegment tells whether s can be, or start, a part of a key.
func validSegment(s string) bool {
	if len(s) > maxSegmentLen || strings.HasPrefix(s, ".") {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

// CheckPut tells whether the arguments of a Put are valid.
func CheckPut(key string, size int64, opts PutOptions) error {
	if err := CheckKey(key); err != nil {
		return err
	}
	if size < SizeUnknown {
		return fmt.Errorf("%w: size %d", ErrInvalid, size)
	}
	if opts.SHA256 != "" {
		return checkSHA256(opts.SHA256)
	}
	return nil
}

func checkSHA256(sum string) error {
	if len(sum) != sha256HexLen || strings.Trim(sum, "0123456789abcdef") != "" {
		return fmt.Errorf("%w: SHA-256 %q, want %d lower case hex digits", ErrInvalid, sum, sha256HexLen)
	}
	return nil
}

// CheckGet tells whether the arguments of a Get are valid.
func CheckGet(key string, rng Range) error {
	if rng.Offset < 0 || rng.Length < 0 {
		return fmt.Errorf("%w: range %d+%d", ErrInvalid, rng.Offset, rng.Length)
	}
	return CheckKey(key)
}

// CheckList tells whether the arguments of a List are valid.
func CheckList(prefix string, limit int) error {
	if limit < 1 || limit > MaxListLimit {
		return fmt.Errorf("%w: limit %d, want 1 to %d", ErrInvalid, limit, MaxListLimit)
	}
	if prefix == "" {
		return nil
	}
	dir, last, found := strings.CutLast(prefix, "/")
	if !found {
		dir, last = "", prefix
	}
	if (dir != "" && CheckKey(dir) != nil) || !validSegment(last) || prefix[0] == '/' {
		return fmt.Errorf("%w: prefix %q", ErrInvalid, prefix)
	}
	return nil
}

// CheckSignPut tells whether the arguments of a SignPut are valid.
func CheckSignPut(key string, opts SignPutOptions) error {
	if opts.Size < 0 {
		return fmt.Errorf("%w: size %d", ErrInvalid, opts.Size)
	}
	if err := checkSHA256(opts.SHA256); err != nil {
		return err
	}
	return CheckSign(key, opts.Expires)
}

// CheckSign tells whether the key and the expiry of a link are valid.
func CheckSign(key string, expires time.Duration) error {
	if expires < time.Second || expires > MaxLinkExpiry {
		return fmt.Errorf("%w: a link for %s, want 1s to %s", ErrInvalid, expires, MaxLinkExpiry)
	}
	return CheckKey(key)
}

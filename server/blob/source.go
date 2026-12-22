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

package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
)

// Source reads what a Put is to write, for the stores: it checks it against
// what was told of it, and gives ErrMismatch in place of the end if it is
// not that. So a store that writes nothing it got an error for has checked.
type Source struct {
	ctx  context.Context //nolint:containedctx // of the one Put it is made for
	r    io.Reader
	size int64
	want string

	sum  hash.Hash
	n    int64
	done bool
}

// NewSource is what a Put reads r through. The arguments are valid.
func NewSource(ctx context.Context, r io.Reader, size int64, opts PutOptions) *Source {
	return &Source{ctx: ctx, r: r, size: size, want: opts.SHA256, sum: sha256.New()}
}

// Read implements io.Reader.
func (s *Source) Read(p []byte) (int, error) {
	if s.done {
		return 0, io.EOF
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	n, err := s.r.Read(p)
	s.n += int64(n)
	s.sum.Write(p[:n])
	if s.size != SizeUnknown && s.n > s.size {
		return 0, fmt.Errorf("%w: more than %d bytes", ErrMismatch, s.size)
	}
	switch {
	case err == nil:
		return n, nil
	case !errors.Is(err, io.EOF):
		if ctxErr := s.ctx.Err(); ctxErr != nil {
			return n, ctxErr
		}
		return n, fmt.Errorf("%w: %w", ErrSource, err)
	case s.size != SizeUnknown && s.n != s.size:
		return n, fmt.Errorf("%w: %d bytes of %d", ErrMismatch, s.n, s.size)
	case s.want != "" && s.want != s.Written().SHA256:
		return n, fmt.Errorf("%w: SHA-256 %s, want %s", ErrMismatch, s.Written().SHA256, s.want)
	}
	s.done = true
	return n, io.EOF
}

// Fill reads until p is full or the end, and tells how much that was. It
// has found the end, done, also when the size told fits p exactly.
func (s *Source) Fill(p []byte) (n int, done bool, err error) {
	for n < len(p) && !s.done {
		m, err := s.Read(p[n:])
		n += m
		if err != nil && !errors.Is(err, io.EOF) {
			return n, false, err
		}
	}
	for !s.done && s.n == s.size {
		var more [1]byte
		if _, err := s.Read(more[:]); err != nil && !errors.Is(err, io.EOF) {
			return n, false, err
		}
	}
	return n, s.done, nil
}

// Written is what was read so far, all of it after the end.
func (s *Source) Written() Written {
	return Written{Size: s.n, SHA256: hex.EncodeToString(s.sum.Sum(nil))}
}

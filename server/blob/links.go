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
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// linkTimeout is for how long the store is waited for that a link of
// CheckPutLinks leads to.
const linkTimeout = 10 * time.Second

// linkAnswer is how much is read of what the store answers there.
const linkAnswer = 1 << 20

// Free is how many bytes the disk of a store has left. A store that fills no
// disk of the server gives ErrUnsupported.
func Free(s Store) (int64, error) {
	if s, ok := s.(interface{ Free() (int64, error) }); ok {
		return s.Free()
	}
	return 0, ErrUnsupported
}

// Free implements Free for the store measured.
func (m *measured) Free() (int64, error) { return Free(m.store) }

// CheckPutLinks tells whether the links of SignPut do as it promises: one
// refuses another content of the same size, and takes its own. It is nil if
// so, and ErrUnsupported of a store without links.
func CheckPutLinks(ctx context.Context, s Store) error {
	ctx, cancel := context.WithTimeout(ctx, linkTimeout)
	defer cancel()
	key := "probe/" + strings.ToLower(rand.Text())
	content := []byte(key)
	sum := sha256.Sum256(content)
	link, err := s.SignPut(ctx, key, SignPutOptions{
		Expires: time.Minute, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]), IfAbsent: true,
	})
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := Cleanup(ctx)
		defer cancel()
		_ = s.Delete(ctx, key)
	}()
	taken, err := putByLink(ctx, link, bytes.ToUpper(content))
	if err != nil {
		return err
	}
	if taken {
		return errors.New("the store takes another content than a link is for: it does not check x-amz-checksum-sha256")
	}
	if taken, err = putByLink(ctx, link, content); err != nil {
		return err
	}
	if !taken {
		return errors.New("the store does not take the content a link is for")
	}
	return nil
}

// putByLink tells whether the store took content.
func putByLink(ctx context.Context, link SignedURL, content []byte) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, link.Method, link.URL, bytes.NewReader(content))
	if err != nil {
		return false, err
	}
	for name, value := range link.Header {
		if name != "Content-Length" { // that of the body
			req.Header.Set(name, value)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// without the URL, which has the signature
		return false, fmt.Errorf("%w: a link of the store cannot be reached: %w", ErrTemporary, errors.Unwrap(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, linkAnswer))
	if resp.StatusCode >= http.StatusInternalServerError {
		return false, fmt.Errorf("%w: a link of the store answers %s", ErrTemporary, resp.Status)
	}
	return resp.StatusCode < http.StatusMultipleChoices, nil
}

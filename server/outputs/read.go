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

package outputs

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"sync"
	"sync/atomic"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// ContentType is what every file is served as: what is in it is up to the
// step.
const ContentType = "application/octet-stream"

// Disposition has a file saved under the last part of its path.
func Disposition(file *model.StoredFile) string {
	if d := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(file.Path)}); d != "" {
		return d
	}
	return "attachment"
}

// ErrLost is a file that is not where it was written.
var ErrLost = errors.New("the file is not in the blob store any more")

// ReadLink gives a link that reads the file for a while, or
// blob.ErrUnsupported if the store has none.
func (s *Service) ReadLink(ctx context.Context, file *model.StoredFile) (string, error) {
	link, err := s.blobs.SignGet(ctx, file.Key, blob.SignGetOptions{
		Expires: readExpiry, ContentType: ContentType, ContentDisposition: Disposition(file),
	})
	if err != nil {
		return "", err
	}
	id, err := s.id(ctx)
	if err != nil {
		return "", err
	}
	if id != file.StoreID {
		// the server has another store now: maybe with the same objects
		if _, err := s.blobs.Stat(ctx, file.Key); err != nil {
			return "", lost(err)
		}
	}
	return link.URL, nil
}

func lost(err error) error {
	if errors.Is(err, blob.ErrNotFound) {
		return ErrLost
	}
	return err
}

// ReadRange reads length bytes of the file from the offset on, all to its end if
// length is 0. It gives ErrLost if there is no such object.
func (s *Service) ReadRange(ctx context.Context, file *model.StoredFile, offset, length int64) (io.ReadCloser, error) {
	r, _, err := s.blobs.Get(ctx, file.Key, blob.Range{Offset: offset, Length: length})
	return r, lost(err)
}

// File reads a file, from where it is sought to. It may be closed while it is
// read: http.ServeContent reads several ranges in a goroutine that can outlive
// it.
type File struct {
	ctx   context.Context //nolint:containedctx // of the request that reads it
	end   context.CancelCauseFunc
	blobs blob.Store
	file  *model.StoredFile
	// failed is why a Read failed: not under mu, which a Read holds for long.
	failed atomic.Pointer[error]

	mu     sync.Mutex
	at     int64
	closed bool
	// open is read from openAt on.
	open   io.ReadCloser
	openAt int64
}

// Open opens the file for as long as ctx: so that what is wrong with the store
// is known before anything is sent. It gives ErrLost if there is no such object.
func (s *Service) Open(ctx context.Context, file *model.StoredFile) (*File, error) {
	return s.openAt(ctx, file, 0)
}

func (s *Service) openAt(ctx context.Context, file *model.StoredFile, offset int64) (*File, error) {
	ctx, end := context.WithCancelCause(ctx)
	c := &File{ctx: ctx, end: end, blobs: s.blobs, file: file, at: offset}
	if err := c.reopen(); err != nil {
		end(err)
		return nil, err
	}
	return c, nil
}

// Err is why a Read failed, if one did.
func (c *File) Err() error {
	if err := c.failed.Load(); err != nil {
		return *err
	}
	return nil
}

// reopen opens the file where it is to be read; mu is locked, or nobody has it.
func (c *File) reopen() error {
	c.shut()
	r, _, err := c.blobs.Get(c.ctx, c.file.Key, blob.Range{Offset: c.at})
	if err != nil {
		return lost(err)
	}
	c.open, c.openAt = r, c.at
	return nil
}

func (c *File) shut() {
	if c.open != nil {
		_ = c.open.Close()
		c.open = nil
	}
}

// Read implements io.Reader.
func (c *File) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, os.ErrClosed
	}
	if c.at >= c.file.Size {
		return 0, io.EOF
	}
	if c.open == nil || c.openAt != c.at {
		if err := c.reopen(); err != nil {
			c.failed.Store(&err)
			return 0, err
		}
	}
	n, err := c.open.Read(p)
	c.at += int64(n)
	c.openAt = c.at
	if errors.Is(err, io.EOF) && c.at < c.file.Size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && !errors.Is(err, io.EOF) {
		c.failed.Store(&err)
	}
	return n, err
}

// Seek implements io.Seeker.
func (c *File) Seek(offset int64, whence int) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch whence {
	case io.SeekCurrent:
		offset += c.at
	case io.SeekEnd:
		offset += c.file.Size
	}
	if offset < 0 {
		return 0, errors.New("sought to before the file")
	}
	c.at = offset
	return offset, nil
}

// Close implements io.Closer. A Read that waits for the store ends.
func (c *File) Close() error {
	c.end(os.ErrClosed)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.shut()
	return nil
}

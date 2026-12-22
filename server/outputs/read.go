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
	"path"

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

// ReadLink is a link to the file that works for a while; blob.ErrUnsupported
// if there is none, Content then reads it.
func (s *Service) ReadLink(ctx context.Context, file *model.StoredFile) (string, error) {
	link, err := s.blobs.SignGet(ctx, file.Key, blob.SignGetOptions{
		Expires: readExpiry, ContentType: ContentType, ContentDisposition: Disposition(file),
	})
	return link.URL, err
}

// Content reads the file, from where it is sought to: nothing is asked of the
// store before the first Read.
func (s *Service) Content(ctx context.Context, file *model.StoredFile) io.ReadSeekCloser {
	return &content{ctx: ctx, blobs: s.blobs, file: file}
}

type content struct {
	ctx   context.Context //nolint:containedctx // of the request that reads it
	blobs blob.Store
	file  *model.StoredFile
	at    int64
	open  io.ReadCloser
}

func (c *content) Read(p []byte) (int, error) {
	if c.at >= c.file.Size {
		return 0, io.EOF
	}
	if c.open == nil {
		r, _, err := c.blobs.Get(c.ctx, c.file.Key, blob.Range{Offset: c.at})
		if err != nil {
			return 0, err
		}
		c.open = r
	}
	n, err := c.open.Read(p)
	c.at += int64(n)
	return n, err
}

func (c *content) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += c.at
	case io.SeekEnd:
		offset += c.file.Size
	}
	if offset < 0 {
		return 0, errors.New("sought to before the file")
	}
	if offset != c.at {
		_ = c.Close()
		c.at = offset
	}
	return offset, nil
}

func (c *content) Close() error {
	if c.open == nil {
		return nil
	}
	err := c.open.Close()
	c.open = nil
	return err
}

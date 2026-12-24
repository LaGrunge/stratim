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

package api

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// downloadBufferSize is how much of a downloaded log is buffered before it goes to the client.
const downloadBufferSize = 64 * 1024

// downloadTruncated ends a download that lost its log store midway and could
// not be cut off.
const downloadTruncated = "--- log truncated: the log could not be read to the end\n"

// appendDownloadLine appends a log entry to dst as a line of a downloaded log:
// with its number as the UI shows it if lineNumbers, as stored if raw and as
// a terminal shows it otherwise.
func appendDownloadLine(dst []byte, entry *model.LogEntry, lineNumbers, raw bool) []byte {
	if lineNumbers {
		dst = fmt.Appendf(dst, "%6d\t", entry.Line+1)
	}
	if raw {
		dst = append(dst, entry.Data...)
	} else {
		dst = ansi.StripLine(dst, entry.Data)
	}
	return append(dst, '\n')
}

// errLogGone is of a log that was deleted; its text tells by whom or when.
var errLogGone = errors.New("the log was deleted")

type logGone struct{ explain.Gone }

func (e logGone) Error() string      { return e.String() }
func (logGone) Is(target error) bool { return target == errLogGone }

// streamStepLog answers with the log of a step as a file with the name, line by line: it
// is never in memory as a whole. With an error nothing was answered yet.
func streamStepLog(c *gin.Context, step *model.Step, name string, lineNumbers, raw bool) error {
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": sanitizeDownloadFilename(name)}))
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("X-Content-Type-Options", "nosniff")

	ctx := c.Request.Context()
	w := bufio.NewWriterSize(c.Writer, downloadBufferSize)
	var line []byte
	empty := true
	err := server.Config.Services.LogStore.LogStream(ctx, step, func(entry *model.LogEntry) error {
		empty = false
		line = appendDownloadLine(line[:0], entry, lineNumbers, raw)
		if _, err := w.Write(line); err != nil {
			return clientError{err}
		}
		return nil
	})
	if gone := explain.GoneOf(step); err == nil && empty && gone.Deleted {
		err = logGone{gone}
	}
	if err == nil {
		if err = w.Flush(); err != nil {
			err = clientError{err}
		}
	}

	var clientErr clientError
	switch {
	case err == nil:
		c.Status(http.StatusOK)
	case errors.As(err, &clientErr) || ctx.Err() != nil:
		// the client went away, nothing to answer
		log.Debug().Err(err).Int64("step_id", step.ID).Msg("log download ended by the client")
	case !c.Writer.Written():
		// nothing reached the client yet, so the error can still be its answer
		for _, name := range []string{"Content-Disposition", "Content-Type", "X-Content-Type-Options"} {
			c.Writer.Header().Del(name)
		}
		return err
	default:
		log.Error().Err(err).Int64("step_id", step.ID).Msg("could not stream the step log")
		abortDownload(c, w)
	}
	return nil
}

// downloadNameMaxLen is how long, in bytes, the name of a downloaded file may be: what
// the file systems take.
const downloadNameMaxLen = 200

// sanitizeDownloadFilename makes a name one that every system can store a file under, in
// the folder of the downloads: no separators, no control or invisible characters.
func sanitizeDownloadFilename(filename string) string {
	filename = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) || r == unicode.ReplacementChar || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, filename)
	if len(filename) > downloadNameMaxLen {
		// the extension stays
		ext := path.Ext(filename)
		if len(ext) > len(".json") {
			ext = ""
		}
		cut := downloadNameMaxLen - len(ext)
		for !utf8.RuneStart(filename[cut]) {
			cut--
		}
		filename = filename[:cut] + ext
	}
	return strings.TrimSpace(strings.TrimRight(filename, ". "))
}

// clientError is a failed write to the client.
type clientError struct{ error }

func (e clientError) Unwrap() error { return e.error }

// queryBool reads an optional boolean query parameter.
func queryBool(c *gin.Context, name string) (bool, error) {
	v := c.Query(name)
	if v == "" {
		return false, nil
	}
	return strconv.ParseBool(v)
}

// abortDownload ends a download whose log store failed after part of the log
// was sent. The client must not take the part for the whole log, so the
// connection is closed before the chunked body ends; where the connection
// cannot be taken over (HTTP/2), or closing it is how an HTTP/1.0 body ends
// anyway, a last line says the log is truncated.
func abortDownload(c *gin.Context, w *bufio.Writer) {
	if !c.Request.ProtoAtLeast(1, 1) {
		// the body ends where the connection does
		_, _ = w.WriteString(downloadTruncated)
		_ = w.Flush()
		return
	}
	if w.Flush() != nil {
		return
	}
	c.Writer.Flush()

	// gin refuses to give up a connection it wrote a body to, net/http does not
	var rw http.ResponseWriter = c.Writer
	if u, ok := rw.(interface{ Unwrap() http.ResponseWriter }); ok {
		rw = u.Unwrap()
	}
	if conn, _, err := http.NewResponseController(rw).Hijack(); err == nil {
		if err := conn.Close(); err != nil {
			log.Debug().Err(err).Msg("could not close the connection of a truncated log download")
		}
		return
	}
	_, _ = io.WriteString(c.Writer, downloadTruncated)
}

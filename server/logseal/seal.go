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

package logseal

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"reflect"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/logchunk"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// ErrChanged is a log with lines missing in its middle that were there, or that
// others were missing of, when it was read again.
var ErrChanged = errors.New("the log does not read twice as the same")

// ErrMismatch is an object that is not, read back, the log written into it.
var ErrMismatch = errors.New("the object does not read as the log written")

var (
	errStopped = errors.New("the log was not read to its end")
	errWritten = errors.New("the object is written")
)

// Stream gives the lines of a log in order, as log.Service.LogStream does.
type Stream func(ctx context.Context, fn func(*model.LogEntry) error) error

// Sealed is what Seal wrote.
type Sealed struct {
	logchunk.Summary
	// First is the number of the first line, and LastTime the time of the last.
	First    int
	LastTime int64
}

// Seal writes a log as the object key of the store, reads it back whole and
// compares it, ErrMismatch if it differs. Neither is ever in memory whole. A log
// without lines is an object too.
func Seal(ctx context.Context, store blob.Store, key string, stream Stream) (Sealed, error) {
	sum, wrote, err := write(ctx, store, key, stream)
	if err != nil {
		return Sealed{}, err
	}
	if sum.Lines != sum.LastLine+1 {
		// lines an agent lost, as it tells in the next one: made sure of, as they
		// are lost for good once the log is erased
		again := newDigest()
		if err := stream(ctx, func(entry *model.LogEntry) error {
			if entry.Line <= sum.LastLine { // not those that came since
				again.add(entry)
			}
			return nil
		}); err != nil {
			return Sealed{}, fmt.Errorf("read the log again: %w", err)
		}
		if again.sum() != wrote.sum() {
			return Sealed{}, ErrChanged
		}
	}
	back, read, err := readObject(ctx, store, key, sum.Size)
	if err != nil {
		return Sealed{}, err
	}
	if !reflect.DeepEqual(back, sum) {
		return Sealed{}, fmt.Errorf("%w: its summary is another", ErrMismatch)
	}
	if read.sum() != wrote.sum() {
		return Sealed{}, fmt.Errorf("%w: its lines are others", ErrMismatch)
	}
	return Sealed{Summary: sum, First: wrote.first, LastTime: wrote.lastTime}, nil
}

// readObject reads all lines of the object, ErrMismatch if it is not whole.
func readObject(ctx context.Context, store blob.Store, key string, size int64) (logchunk.Summary, *digest, error) {
	r, err := logchunk.Open(ctx, logchunk.FromBlob(store, key), size)
	if err != nil {
		return logchunk.Summary{}, nil, readBack(err)
	}
	read := newDigest()
	if err := r.Lines(ctx, 0, math.MaxInt, func(entry *model.LogEntry) error {
		read.add(entry)
		return nil
	}); err != nil {
		return logchunk.Summary{}, nil, readBack(err)
	}
	return r.Summary(), read, nil
}

// read tells what is in an object of which nothing is known.
func read(ctx context.Context, store blob.Store, key string) (Sealed, error) {
	info, err := store.Stat(ctx, key)
	if err != nil {
		return Sealed{}, err
	}
	sum, lines, err := readObject(ctx, store, key, info.Size)
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{Summary: sum, First: lines.first, LastTime: lines.lastTime}, nil
}

func readBack(err error) error {
	if errors.Is(err, logchunk.ErrCorrupt) || errors.Is(err, logchunk.ErrVersion) {
		return fmt.Errorf("%w: %w", ErrMismatch, err)
	}
	return fmt.Errorf("read the object back: %w", err)
}

// write streams the log into the object. Whichever of the two sides fails, the
// other one is told, and none is left waiting.
func write(ctx context.Context, store blob.Store, key string, stream Stream) (logchunk.Summary, *digest, error) {
	pr, pw := io.Pipe()
	// also if the stream panics
	defer pw.CloseWithError(errStopped)
	put := make(chan error, 1)
	go func() {
		_, err := store.Put(ctx, key, pr, blob.SizeUnknown, blob.PutOptions{})
		if err != nil {
			pr.CloseWithError(err)
		} else {
			pr.CloseWithError(errWritten)
		}
		put <- err
	}()

	wrote := newDigest()
	w := logchunk.NewWriter(pw)
	err := stream(ctx, func(entry *model.LogEntry) error {
		wrote.add(entry)
		return w.Add(entry)
	})
	var sum logchunk.Summary
	if err == nil {
		sum, err = w.Close()
	}
	pw.CloseWithError(err) // of nil, the end
	putErr := <-put
	switch {
	case err != nil && (putErr == nil || !errors.Is(err, putErr)):
		return sum, nil, fmt.Errorf("read the log: %w", err)
	case putErr != nil:
		return sum, nil, fmt.Errorf("write the object: %w", putErr)
	}
	return sum, wrote, nil
}

// digest tells whether two logs have the same lines.
type digest struct {
	hash     hash.Hash
	head     []byte
	first    int
	lastTime int64
}

func newDigest() *digest { return &digest{hash: sha256.New(), first: -1} }

func (d *digest) add(entry *model.LogEntry) {
	d.head = binary.AppendVarint(d.head[:0], int64(entry.Line))
	d.head = binary.AppendVarint(d.head, entry.Time)
	d.head = binary.AppendVarint(d.head, int64(entry.Type))
	d.head = binary.AppendVarint(d.head, int64(len(entry.Data)))
	d.hash.Write(d.head)
	d.hash.Write(entry.Data)
	if d.first < 0 {
		d.first = entry.Line
	}
	d.lastTime = entry.Time
}

func (d *digest) sum() [sha256.Size]byte { return [sha256.Size]byte(d.hash.Sum(nil)) }

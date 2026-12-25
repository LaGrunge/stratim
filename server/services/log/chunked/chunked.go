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

// Package chunked reads the logs that are objects of the store of blobs, in
// the format of logchunk, and all others from the log store it wraps.
//
// A log goes on as it began, in the store it wraps, until an object of it is
// sealed. From then on it is what the object has, and what that store has of
// lines after the last one of the object. What the store still has of those
// before does not matter, so they may be deleted at any time.
package chunked

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/logchunk"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ErrLost is a log whose object is not where it was written.
var ErrLost = errors.New("the log is not in the blob store any more")

// errNewer stops a read of the wrapped store whose lines an object has by now.
var errNewer = errors.New("the lines are in an object")

// Objects tells which logs are objects, as store.LogObjectStore does.
type Objects interface {
	LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error)
	LogObjectsDelete(ctx context.Context, stepID int64, attempt int) error
}

// Store is the log store New makes.
type Store struct {
	service_log.Service
	objects Objects
	blobs   blob.Store
}

// New wraps a log store.
func New(logs service_log.Service, objects Objects, blobs blob.Store) *Store {
	return &Store{Service: logs, objects: objects, blobs: blobs}
}

// ReadsWhole is that of the store it wraps.
func (l *Store) ReadsWhole() bool { return service_log.ReadsWhole(l.Service) }

func (l *Store) LogFind(ctx context.Context, step *model.Step) ([]*model.LogEntry, error) {
	var entries []*model.LogEntry
	err := l.LogStream(ctx, step, func(entry *model.LogEntry) error {
		kept := *entry
		kept.Data = bytes.Clone(entry.Data)
		entries = append(entries, &kept)
		return nil
	})
	return entries, err
}

// LogStream, as all that reads a log here, gives no line of one that was deleted, though
// some may be left: those of a deletion that did not end, or that came during it.
func (l *Store) LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error {
	return l.stream(ctx, step, 0, fn, func(from int, fn func(*model.LogEntry) error) error {
		if from == 0 {
			return l.Service.LogStream(ctx, step, fn)
		}
		return l.Service.LogStreamFrom(ctx, step, from, fn)
	})
}

func (l *Store) LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error {
	return l.stream(ctx, step, from, fn, func(from int, fn func(*model.LogEntry) error) error {
		return l.Service.LogStreamFrom(ctx, step, from, fn)
	})
}

// stream gives the lines of the object, if there is one, and then what rest
// has after them. While it reads, an object may be sealed, and the lines it has
// be deleted where rest reads them, or the object before it be deleted: so where
// rest leaves lines out, and in the end, it looks whether there is another one,
// and goes on with that.
func (l *Store) stream(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error,
	rest func(from int, fn func(*model.LogEntry) error) error,
) error {
	if step.LogGone(step.Attempt) {
		return nil
	}
	object, err := l.objects.LogObjectFind(ctx, step.ID, step.Attempt, true)
	if err != nil {
		return err
	}
	from = max(from, 0)
	count := func(entry *model.LogEntry) error {
		from = max(from, entry.Line+1)
		return fn(entry)
	}
	var newer *model.LogObject
	next := func(entry *model.LogEntry) error {
		if entry.Line > from {
			var err error
			if newer, _, err = l.newer(ctx, step, object, from); err != nil {
				return err
			}
			if newer != nil {
				return errNewer
			}
		}
		return count(entry)
	}
	for {
		var lost error
		if object != nil {
			err := l.sealed(ctx, step, object, from, count)
			if err != nil && !errors.Is(err, ErrLost) {
				return err
			}
			if lost = err; lost == nil {
				from = max(from, object.LastLine+1)
			}
		}
		if lost == nil {
			switch err := rest(from, next); {
			case errors.Is(err, errNewer):
				object = newer
				continue
			case err != nil:
				return err
			}
		}
		latest, deleted, err := l.newer(ctx, step, object, from)
		switch {
		case err != nil:
			return err
		case latest != nil:
			object = latest
		case lost != nil && deleted:
			return fmt.Errorf("step %d, attempt %d: %w", step.ID, max(step.Attempt, 1), types.ErrLogDeleted)
		default:
			return lost
		}
	}
}

// newer gives the object of the log now, if it is another one than object and
// has lines from the line from on. If there is none at all any more, though there
// was object, the log is deleted.
func (l *Store) newer(ctx context.Context, step *model.Step, object *model.LogObject, from int) (_ *model.LogObject, deleted bool, _ error) {
	is := func(latest *model.LogObject) bool {
		return latest != nil && (object == nil || latest.ID != object.ID) && latest.LastLine >= from
	}
	// most often it is the same one: its catalog is not asked for
	latest, err := l.objects.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err == nil && is(latest) {
		latest, err = l.objects.LogObjectFind(ctx, step.ID, step.Attempt, true)
	}
	if err != nil {
		return nil, false, err
	}
	if is(latest) {
		return latest, false, nil
	}
	return nil, latest == nil && object != nil, nil
}

// sealed gives the lines of the object from the line from on.
func (l *Store) sealed(ctx context.Context, step *model.Step, object *model.LogObject, from int, fn func(*model.LogEntry) error) error {
	if from > object.LastLine {
		return nil
	}
	fail := func(err error) error {
		return fmt.Errorf("the log of step %d, attempt %d, in %s of the blob store %s: %w", step.ID, max(step.Attempt, 1), object.Key, object.StoreID, err)
	}
	r, err := logchunk.OpenCatalog(logchunk.FromBlob(l.blobs, object.Key), object.Size, object.Catalog)
	if err != nil {
		return fail(err)
	}
	var stopped error // by fn: not to be told as of the object
	err = r.Lines(ctx, from, math.MaxInt, func(entry *model.LogEntry) error {
		entry.StepID = step.ID
		if len(entry.Data) == 0 {
			entry.Data = nil // as it is of a line an agent sends
		}
		stopped = fn(entry)
		return stopped
	})
	switch {
	case err == nil, stopped != nil:
		return stopped
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, blob.ErrNotFound):
		return fail(ErrLost)
	}
	return fail(err)
}

// LogLastLine looks at the store it wraps first: what is deleted there by then
// is in an object already.
func (l *Store) LogLastLine(ctx context.Context, step *model.Step) (int, error) {
	if step.LogGone(step.Attempt) {
		return -1, nil
	}
	last, err := l.Service.LogLastLine(ctx, step)
	if err != nil {
		return 0, err
	}
	object, err := l.objects.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil {
		return 0, err
	}
	if object != nil {
		last = max(last, object.LastLine)
	}
	return last, nil
}

// LogMeta looks at the store it wraps first, as LogLastLine does. The bytes of
// an object are those of its text: they are the most that it has.
func (l *Store) LogMeta(ctx context.Context, step *model.Step) (service_log.Meta, error) {
	if step.LogGone(step.Attempt) {
		return service_log.Meta{}, nil
	}
	meta, err := service_log.ReadMeta(ctx, l.Service, step)
	if err != nil {
		return service_log.Meta{}, err
	}
	object, err := l.objects.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil || object == nil {
		return meta, err
	}
	if meta.Lines <= object.LastLine+1 {
		return service_log.Meta{Lines: object.LastLine + 1, Bytes: object.RawSize, Time: object.LastTime}, nil
	}
	meta.Bytes += object.RawSize
	return meta, nil
}

// LogAppend leaves out the lines the object of a step that ended has: those an
// agent sends again, as it was not told that they were kept. It is only to save
// their room, nobody would read them.
func (l *Store) LogAppend(ctx context.Context, step *model.Step, entries []*model.LogEntry) error {
	if !step.State.IsDone() {
		return l.Service.LogAppend(ctx, step, entries)
	}
	object, err := l.objects.LogObjectFind(ctx, step.ID, step.Attempt, false)
	if err != nil {
		log.Warn().Err(err).Int64("step", step.ID).Msg("cannot tell which lines the sealed log has, all are kept")
	}
	if object != nil {
		entries = slices.DeleteFunc(slices.Clone(entries), func(e *model.LogEntry) bool { return e.Line <= object.LastLine })
		if len(entries) == 0 {
			return nil
		}
	}
	return l.Service.LogAppend(ctx, step, entries)
}

// errNoEraser is a store that cannot erase a log safely.
var errNoEraser = fmt.Errorf("the log store cannot erase a log that is kept elsewhere: %w", errors.ErrUnsupported)

// CanErase tells whether the store it wraps can erase a log safely.
func (l *Store) CanErase() bool {
	if s, ok := l.Service.(interface{ CanErase() bool }); ok && !s.CanErase() {
		return false
	}
	_, ok := l.Service.(service_log.Eraser)
	return ok
}

// LogKept tells what the store it wraps has of the log, errors.ErrUnsupported if
// it cannot erase it.
func (l *Store) LogKept(ctx context.Context, step *model.Step) (service_log.Kept, error) {
	eraser, ok := l.Service.(service_log.Eraser)
	if !ok {
		return service_log.Kept{}, errNoEraser
	}
	return eraser.LogKept(ctx, step)
}

// LogErase erases what the store it wraps has of the log.
func (l *Store) LogErase(ctx context.Context, step *model.Step, kept service_log.Kept) (bool, error) {
	eraser, ok := l.Service.(service_log.Eraser)
	if !ok {
		return false, errNoEraser
	}
	return eraser.LogErase(ctx, step, kept)
}

// LogKeptLast is the last line that the store it wraps has, -1 of none.
func (l *Store) LogKeptLast(ctx context.Context, step *model.Step) (int, error) {
	return l.Service.LogLastLine(ctx, step)
}

// LogDelete deletes both. The rows of the objects are last: as long as they are
// there, the server knows of a log that is to be deleted by its age, and one whose
// deletion failed halfway is deleted again.
func (l *Store) LogDelete(ctx context.Context, step *model.Step) error {
	if err := l.Service.LogDelete(ctx, step); err != nil {
		return err
	}
	return l.objects.LogObjectsDelete(ctx, step.ID, step.Attempt)
}

// Copyright 2024 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package log

import (
	"context"
	"errors"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Service is the log store the server uses.
type Service interface {
	AddonService
	// LogStream calls fn on each log entry of the step in LogFind's order and
	// stops at the first error fn returns, so a long log never has to sit in
	// memory whole. fn must not retain the entry.
	LogStream(ctx context.Context, step *model.Step, fn func(*model.LogEntry) error) error
	// LogStreamFrom is LogStream from the entry with the line from on: it
	// reads only those, so the end of a long log is read without its start.
	LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error
	// LogLastLine gives the line of the step's last entry, -1 when it has
	// none, without reading the log.
	LogLastLine(ctx context.Context, step *model.Step) (int, error)
}

// AddonService is what a log store addon implements; the server streams what
// its LogFind returns.
type AddonService interface {
	LogFind(ctx context.Context, step *model.Step) ([]*model.LogEntry, error)
	LogAppend(ctx context.Context, step *model.Step, logEntries []*model.LogEntry) error
	LogDelete(ctx context.Context, step *model.Step) error
	StepFinished(ctx context.Context, step *model.Step) error
}

// WholeReader is a store that can only read a log whole, as the addon
// protocol does: its LogLastLine and LogStreamFrom each read all of it, so
// a reader reads it once and does not ask for the last line to check what
// it found.
type WholeReader interface {
	ReadsWhole() bool
}

// ReadsWhole tells whether the store can only read a log whole.
func ReadsWhole(s any) bool {
	w, ok := s.(WholeReader)
	return ok && w.ReadsWhole()
}

// LateFor is how long after its pipeline ended a step may still log: agents send
// what they held back.
const LateFor = 5 * time.Minute

// Believed gives the time of an end, 0 if it cannot be right. Ends are told by the
// clock of the agent, which may be wrong by years: one before the pipeline was
// created, by the clock of the server, or after now is not to be counted from.
func Believed(end, created, now int64) int64 {
	if end < created || end > now {
		return 0
	}
	return end
}

// Over tells that a step that ended logs no line any more, with a margin. The end of
// its pipeline is taken from when its row was last written, by the clock of the server.
func Over(pipeline *model.Pipeline, step *model.Step, now time.Time, margin time.Duration) bool {
	ended := time.Unix(max(pipeline.Updated, Believed(step.Finished, pipeline.Created, now.Unix())), 0)
	return pipeline.Status != model.StatusRunning && ended.Add(LateFor+margin).Before(now)
}

// Kept tells which lines of a log a store has: how many, the first and the last,
// -1 of none.
type Kept struct {
	First, Last, Count int
}

// Eraser is a store that can erase a log that is kept elsewhere by then.
type Eraser interface {
	LogKept(ctx context.Context, step *model.Step) (Kept, error)
	// LogErase erases the lines kept, if these are the ones the store has up to
	// the last of them. It gives false if they are not, or if it has, or may have,
	// lines after them: those are never erased.
	LogErase(ctx context.Context, step *model.Step, kept Kept) (bool, error)
}

// Meta is what a store tells of a step's log without reading its lines.
type Meta struct {
	// Lines are the lines of the log: its last line + 1, 0 when it has none.
	Lines int
	// Bytes are the bytes the log takes in the store; its text takes at
	// most as many.
	Bytes int64
	// Time is the time of its last line, in seconds since the step started.
	Time int64
}

// MetaReader is a store that tells what Meta has of a log without reading
// its lines.
type MetaReader interface {
	LogMeta(ctx context.Context, step *model.Step) (Meta, error)
}

// FromStreamer streams a log from a line on, as Service does.
type FromStreamer interface {
	LogStreamFrom(ctx context.Context, step *model.Step, from int, fn func(*model.LogEntry) error) error
}

// ReadMeta gives the meta of a step's log: from the store if it tells it,
// else read from the log's lines, whose data are the bytes.
func ReadMeta(ctx context.Context, s FromStreamer, step *model.Step) (Meta, error) {
	if m, ok := s.(MetaReader); ok {
		return m.LogMeta(ctx, step)
	}
	var meta Meta
	err := s.LogStreamFrom(ctx, step, 0, func(entry *model.LogEntry) error {
		if entry.Line+1 >= meta.Lines {
			meta.Lines, meta.Time = entry.Line+1, entry.Time
		}
		meta.Bytes += int64(len(entry.Data))
		return nil
	})
	return meta, err
}

// StreamFoundFrom implements LogStreamFrom for a store that can only find a
// log whole: it calls fn on each entry find returns from the line from on.
func StreamFoundFrom(ctx context.Context, find func(context.Context, *model.Step) ([]*model.LogEntry, error),
	step *model.Step, from int, fn func(*model.LogEntry) error,
) error {
	return StreamFound(ctx, find, step, func(entry *model.LogEntry) error {
		if entry.Line < from {
			return nil
		}
		return fn(entry)
	})
}

// LastLineFound implements LogLastLine for a store that can only find a log
// whole.
func LastLineFound(ctx context.Context, find func(context.Context, *model.Step) ([]*model.LogEntry, error),
	step *model.Step,
) (int, error) {
	entries, err := find(ctx, step)
	if err != nil {
		return 0, err
	}
	last := -1
	for _, entry := range entries {
		last = max(last, entry.Line)
	}
	return last, nil
}

// StreamFound implements LogStream for a store that can only find a log
// whole: it calls fn on each entry find returns.
func StreamFound(ctx context.Context, find func(context.Context, *model.Step) ([]*model.LogEntry, error),
	step *model.Step, fn func(*model.LogEntry) error,
) error {
	entries, err := find(ctx, step)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := fn(entry); err != nil {
			return err
		}
	}
	return nil
}

// DeleteAll deletes the logs of all the attempts of the step.
func DeleteAll(ctx context.Context, s Service, step *model.Step) error {
	var errs error
	for attempt := 1; attempt <= max(step.Attempt, 1); attempt++ {
		past := *step
		past.Attempt = attempt
		errs = errors.Join(errs, s.LogDelete(ctx, &past))
	}
	return errs
}

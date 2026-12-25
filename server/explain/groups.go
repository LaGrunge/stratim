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

package explain

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/loggroup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

const (
	// The logs whose groups are kept, the least recently asked for dropped first.
	maxGroupLogs = 64
	// The logs that are looked through at once.
	groupScans = 4
	// How long looking through a log takes at most: the next one goes on from there.
	groupsTime = time.Minute
)

// GroupStore has the groups of the logs of the steps that ended.
type GroupStore interface {
	StepGroupsFind(ctx context.Context, stepID int64) (*model.StepGroups, error)
	GetPipeline(id int64) (*model.Pipeline, error)
}

// Groups gives the groups of the lines of logs: those kept of a step that ended, and of one
// that runs those of the lines looked through in the background. Nobody waits for that.
type Groups struct {
	life    context.Context //nolint:containedctx // of the server, not of a request
	logs    Logs
	kept    GroupStore
	scans   chan struct{} // has room for those under way
	running sync.WaitGroup

	mu   sync.Mutex
	seen map[groupKey]*groupLog
}

type groupKey struct {
	step    int64
	attempt int
}

// groupLog is a log that is looked through, under the lock of Groups but for scan, which is
// of the one that scans.
type groupLog struct {
	scan     *loggroup.Scanner
	scanning bool
	// table has the groups of the lines before next, nil until the lines there were when the
	// log was first asked for are looked through.
	table *loggroup.Table
	next  int
	used  time.Time
}

// NewGroups gives the groups of the logs, which it looks through until ctx is done.
func NewGroups(ctx context.Context, logs Logs, kept GroupStore) *Groups {
	return &Groups{life: ctx, logs: logs, kept: kept, scans: make(chan struct{}, groupScans), seen: make(map[groupKey]*groupLog)}
}

// Wait waits for what looks through a log, once the context of Groups is done.
func (g *Groups) Wait() { g.running.Wait() }

// Of gives the groups of the log of the step, which has so many lines. Pending tells that
// they are not known yet, or that those of the last lines of a step that ended are not.
func (g *Groups) Of(ctx context.Context, step *model.Step, lines int) (table loggroup.Table, pending bool, _ error) {
	if step.State.IsDone() {
		kept, err := g.kept.StepGroupsFind(ctx, step.ID)
		if err != nil {
			return loggroup.Table{}, false, err
		}
		if kept != nil && kept.LineCount >= lines {
			table, err := loggroup.Decode(kept.Lines)
			return table, false, err
		}
		pipeline, err := g.kept.GetPipeline(step.PipelineID)
		if err != nil {
			return loggroup.Table{}, false, err
		}
		over := service_log.Over(pipeline, step, time.Now(), 0)
		if kept != nil {
			// lines came late: they are read again soon
			table, err := loggroup.Decode(kept.Lines)
			return table, !over, err
		}
		if over { // of before they were kept, or they could not be
			return g.known(step), false, nil
		}
	}
	if service_log.ReadsWhole(g.logs) {
		return loggroup.Table{}, step.State.IsDone(), nil // they are kept soon
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	l := g.of(groupKey{step: step.ID, attempt: step.Attempt})
	if !l.scanning && l.scan != nil && !l.scan.Goes(step) {
		l.scan, l.next = nil, 0 // the table stays until there is another
	}
	if !l.scanning && l.next < lines {
		g.start(l, step, lines) //nolint:contextcheck // it goes on after the request
	}
	if l.table == nil {
		return loggroup.Table{}, true, nil
	}
	return *l.table, step.State.IsDone() && l.next < lines, nil
}

// known gives the groups found while the step ran.
func (g *Groups) known(step *model.Step) loggroup.Table {
	g.mu.Lock()
	defer g.mu.Unlock()
	if l := g.seen[groupKey{step: step.ID, attempt: step.Attempt}]; l != nil && l.table != nil {
		return *l.table
	}
	return loggroup.Table{}
}

// of gives the log, a new one for one that was not asked for.
func (g *Groups) of(key groupKey) *groupLog {
	l := g.seen[key]
	if l == nil {
		if len(g.seen) >= maxGroupLogs {
			var oldest groupKey
			at := time.Now()
			for k, l := range g.seen {
				if !l.used.After(at) {
					oldest, at = k, l.used
				}
			}
			delete(g.seen, oldest)
		}
		l = new(groupLog)
		g.seen[key] = l
	}
	l.used = time.Now()
	return l
}

// start looks through the lines that came, unless enough logs are: the next request asks
// again.
func (g *Groups) start(l *groupLog, step *model.Step, lines int) {
	select {
	case g.scans <- struct{}{}:
	default:
		return
	}
	if l.scan == nil {
		l.scan = loggroup.NewScanner(step)
	}
	l.scanning = true
	of := *step // the request goes on with its own
	g.running.Go(func() {
		defer func() { <-g.scans }()
		ctx, cancel := context.WithTimeout(g.life, groupsTime)
		defer cancel()
		err := g.logs.LogStreamFrom(ctx, &of, l.scan.Next(), func(entry *model.LogEntry) error {
			if ctx.Err() != nil {
				return errLogTooSlow
			}
			if entry.Line >= lines {
				return errWindowFull // what came since is for the next time
			}
			l.scan.Add(entry)
			return nil
		})
		ok := err == nil || errors.Is(err, errWindowFull)
		if !ok && g.life.Err() == nil {
			log.Debug().Err(err).Int64("step", of.ID).Msg("cannot look through the log for its groups, the next request goes on")
		}
		table := l.scan.Table()
		g.mu.Lock()
		defer g.mu.Unlock()
		l.scanning = false
		if ok {
			l.table, l.next = &table, lines
		}
	})
}

// Forget forgets the groups of the logs of the step: a scan under way is for nobody then.
func (g *Groups) Forget(stepID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key := range g.seen {
		if key.step == stepID {
			delete(g.seen, key)
		}
	}
}

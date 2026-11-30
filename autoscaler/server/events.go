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

package server

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	// How long the watcher waits before it follows the events again, once a
	// follower gave up or the server ended the stream for good.
	followAgainAfter = time.Minute
	// When a pipeline made is kicked for a second time: the server tells of
	// it before its workflows are queued, and the first reconciliation may
	// come before they are.
	kickAgainAfter = 3 * time.Second
)

// QueueWatcher tells when the server's queue may have work it had not: it
// follows the server's events, and kicks on each that puts work in the
// queue, a pipeline made by a webhook, a cron, a restart or by hand, and
// again a little later. It also kicks each time a stream starts, and when
// the server tells events were missed. Events are a hint: the caller still
// looks at the queue, and on a timer too, for the ones that never come.
type QueueWatcher struct {
	client woodpecker.Client
	kick   func()
	// opt tunes the follower; tests make it quicker.
	opt woodpecker.EventsFollowOptions
	// again is the wait before following again; kickAgain before kicking a
	// pipeline made a second time.
	again, kickAgain time.Duration
}

// NewQueueWatcher returns a watcher of the server client talks to, which
// calls kick.
func NewQueueWatcher(client woodpecker.Client, kick func()) *QueueWatcher {
	// pipeline.created is told at the severity info, below the default
	info := woodpecker.SeverityInfo
	return &QueueWatcher{
		client: client,
		kick:   kick,
		opt: woodpecker.EventsFollowOptions{PipelineEventsOptions: woodpecker.PipelineEventsOptions{
			Types:       []woodpecker.PipelineEventType{woodpecker.PipelineCreated},
			MinSeverity: &info,
		}},
		again:     followAgainAfter,
		kickAgain: kickAgainAfter,
	}
}

// Run follows the events until ctx is done.
func (w *QueueWatcher) Run(ctx context.Context) {
	for {
		err := w.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		log.Warn().Err(err).Dur("again-in", w.again).Msg("queue events: not followed, the timer still reconciles")
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.again):
		}
	}
}

// follow follows the events with one follower until it ends: it reconnects
// on its own, from the last event, and takes a silent stream for dead.
func (w *QueueWatcher) follow(ctx context.Context) error {
	f := woodpecker.NewEventsFollower(w.client, w.opt)
	defer f.Close()
	for {
		frame, err := f.Next(ctx)
		if err != nil {
			return err
		}
		switch frame.Kind {
		case woodpecker.FollowedHello, woodpecker.FollowedReset, woodpecker.FollowedUndecodable:
			// a stream started, or events were missed
			w.kick()
		case woodpecker.FollowedEvent:
			if frame.Event != nil && frame.Event.Type == woodpecker.PipelineCreated {
				w.kick()
				time.AfterFunc(w.kickAgain, w.kick)
			}
		}
	}
}

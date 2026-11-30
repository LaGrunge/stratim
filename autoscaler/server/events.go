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
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// The events that put work in the queue: a pipeline made, by a webhook,
	// a cron, a restart or by hand.
	queueEventTypes = "pipeline.created"

	// How long the watcher waits before it subscribes again, at first and
	// at most.
	firstResubscribeWait = time.Second
	maxResubscribeWait   = time.Minute

	// A stream that lasted this long was a working one: the wait before the
	// next starts over.
	healthyStream = time.Minute

	// The longest line of the stream read: an event's data is far less.
	maxLine = 1 << 20
)

// QueueWatcher tells when the server's queue may have work it had not: it
// follows the server's events, and kicks on each that puts work in the
// queue. It also kicks each time it subscribes again, for what it may have
// missed meanwhile. Events are a hint: the caller still looks at the queue,
// and on a timer too, for the ones that never come.
type QueueWatcher struct {
	client    *http.Client
	serverURL string
	kick      func()
}

// NewQueueWatcher returns a watcher of the server at serverURL, which
// calls kick; client carries the server's token.
func NewQueueWatcher(client *http.Client, serverURL string, kick func()) *QueueWatcher {
	return &QueueWatcher{client: client, serverURL: strings.TrimRight(serverURL, "/"), kick: kick}
}

// Run follows the events until ctx is done, subscribing again whenever a
// stream ends.
func (w *QueueWatcher) Run(ctx context.Context) {
	wait := firstResubscribeWait
	for ctx.Err() == nil {
		started := time.Now()
		err := w.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= healthyStream {
			wait = firstResubscribeWait
		}
		log.Warn().Err(err).Dur("again-in", wait).Msg("queue events: the stream ended, the timer still reconciles")
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxResubscribeWait) //nolint:mnd
	}
}

// errStreamEnded: the server ended the stream, as it does when it stops.
var errStreamEnded = errors.New("the server ended the stream")

// follow reads one stream until it ends, kicking once it is open and on
// each event of work.
func (w *QueueWatcher) follow(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.serverURL+"/api/v2/events?types="+queueEventTypes, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("subscribe: %s", resp.Status)
	}

	// what came while it was not subscribed
	w.kick()
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 0, maxLine), maxLine)
	for lines.Scan() {
		name, value, _ := strings.Cut(lines.Text(), ": ")
		if name == "event" && value == queueEventTypes {
			w.kick()
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return errStreamEnded
}

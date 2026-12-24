// Copyright 2022 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// How many batches of logs to keep for each client before starting to
	// drop them if the client is not consuming them faster than they arrive.
	maxQueuedBatchesPerClient int = 30

	// Is the time till we send a ping to keep the connection alive.
	idlePingTime = time.Second * 30
)

// eventWriteTimeout is how long writing one event to a client may take before
// the stream is given up. A variable for tests.
var eventWriteTimeout = time.Second * 30

// droppedEventStreams counts the event streams ended because their client
// did not keep up with the events.
var droppedEventStreams = promauto.NewCounter(prometheus.CounterOpts{
	Namespace: "woodpecker",
	Name:      "event_streams_dropped_total",
	Help:      "Event streams ended because the client did not keep up with the events.",
})

// extendWriteDeadline gives the next write to the client eventWriteTimeout, so
// a client that stopped reading ends its stream. Writers that can't set a
// deadline (e.g. in tests) are left as they are.
func extendWriteDeadline(rc *http.ResponseController) {
	if err := rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Debug().Err(err).Msg("user feed: cannot set write deadline")
	}
}

// EventStreamSSE
//
//	@Summary		Stream events like pipeline updates
//	@Description	With quic and http2 support
//	@Router			/stream/events [get]
//	@Produce		plain
//	@Success		200
//	@Tags			Events
func EventStreamSSE(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	rw := c.Writer

	if _, ok := rw.(http.Flusher); !ok {
		c.String(http.StatusInternalServerError, "Streaming not supported")
		return
	}
	rc := http.NewResponseController(rw)

	// ping the client
	if err := writeEvent(rc, rw, ": ping\n\n"); err != nil {
		log.Debug().Err(err).Msg("user feed: cannot write to the client")
		return
	}

	log.Debug().Msg("user feed: connection opened")

	user := session.User(c)
	subTopics := make(map[string]struct{})
	// subscribe to all public state changes
	subTopics[pubsub.PublicTopic] = struct{}{}
	// subscribe to all private state changes or repos the user owns
	if user != nil {
		repos, err := readRepos(store.FromContext(c), user)
		if err != nil {
			log.Error().Err(err).Str("user", user.Login).Msg("user feed: cannot read the repos of the user")
		}
		for _, r := range repos {
			subTopics[pubsub.GetRepoTopic(r)] = struct{}{}
		}
	}

	eventChan := make(chan []byte, 10)
	ctx, cancel := context.WithCancelCause(
		context.Background(),
	)
	requestCtx := c.Request.Context()

	// Resolve the service on the handler goroutine and wait for the subscribe
	// goroutine before returning, so nothing started by this handler reads
	// server.Config after the handler has returned.
	_scheduler := server.Config.Services.Scheduler
	var subDone sync.WaitGroup

	defer func() {
		cancel(nil)
		subDone.Wait()
		log.Debug().Msg("user feed: connection closed")
	}()

	subDone.Go(func() {
		err := _scheduler.Subscribe(ctx, subTopics,
			func(m pubsub.Message) {
				select {
				case <-ctx.Done():
				case eventChan <- m.Data:
				}
			})
		if errors.Is(err, pubsub.ErrSubscriberTooSlow) {
			droppedEventStreams.Inc()
			ev := log.Warn().Strs("topics", slices.Sorted(maps.Keys(subTopics)))
			if user != nil {
				ev = ev.Str("user", user.Login)
			}
			ev.Msg("user feed: dropped a client that does not keep up with the events")
		}
		cancel(err)
	})

	stopping := middleware.StoppingOf(c)
	for {
		var err error
		select {
		case <-requestCtx.Done():
			return
		case <-stopping: // the server stops; the client reconnects
			return
		case <-ctx.Done():
			return
		case <-time.After(idlePingTime):
			err = writeEvent(rc, rw, ": ping\n\n")
		case buf := <-eventChan:
			err = writeEvent(rc, rw, "data: ", string(buf), "\n\n")
		}
		if err != nil {
			// the client stopped reading, or is gone
			log.Debug().Err(err).Msg("user feed: cannot write to the client")
			return
		}
	}
}

// writeEvent writes the parts of one event to the client within
// eventWriteTimeout and flushes it.
func writeEvent(rc *http.ResponseController, w io.Writer, parts ...string) error {
	extendWriteDeadline(rc)
	for _, part := range parts {
		if _, err := io.WriteString(w, part); err != nil {
			return err
		}
	}
	return rc.Flush()
}

// readRepos are the active repos of the user that they may read.
func readRepos(s store.Store, user *model.User) ([]*model.Repo, error) {
	repos, err := s.RepoList(user, false, true, nil)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(repos))
	for i, repo := range repos {
		ids[i] = repo.ID
	}
	stored, err := s.PermFindMany(user, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(repos, func(repo *model.Repo) bool { return !session.CanRead(user, repo, stored[repo.ID]) }), nil
}

// LogStreamSSE
//
//	@Summary	Stream logs of a pipeline step
//	@Router		/stream/logs/{repo_id}/{pipeline}/{step_id} [get]
//	@Produce	plain
//	@Success	200
//	@Tags		Pipeline logs
//	@Param		repo_id		path	int	true	"the repository id"
//	@Param		pipeline	path	int	true	"the number of the pipeline"
//	@Param		step_id		path	int	true	"the step id"
func LogStreamSSE(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	rw := c.Writer

	flusher, ok := rw.(http.Flusher)
	if !ok {
		c.String(http.StatusInternalServerError, "Streaming not supported")
		return
	}

	logWriteStringErr(io.WriteString(rw, ": ping\n\n"))
	flusher.Flush()

	_store := store.FromContext(c)
	repo := session.Repo(c)

	pipeline, err := strconv.ParseInt(c.Param("pipeline"), 10, 64)
	if err != nil {
		log.Debug().Err(err).Msg("pipeline number invalid")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: pipeline number invalid\n\n"))
		return
	}
	pl, err := _store.GetPipelineNumber(repo, pipeline)
	if err != nil {
		log.Debug().Err(err).Msg("stream cannot get pipeline number")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: pipeline not found\n\n"))
		return
	}

	stepID, err := strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil {
		log.Debug().Err(err).Msg("step id invalid")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: step id invalid\n\n"))
		return
	}
	step, err := _store.StepLoad(pl.ID, stepID)
	if err != nil {
		log.Debug().Err(err).Msg("stream cannot get step number")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: process not found\n\n"))
		return
	}

	if step.State != model.StatusPending && step.State != model.StatusRunning {
		log.Debug().Msg("step not running (anymore).")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: step not running (anymore)\n\n"))
		return
	}

	logChan := make(chan []byte, 10)
	ctx, cancel := context.WithCancelCause(
		context.Background(),
	)
	requestCtx := c.Request.Context()

	log.Debug().Msg("log stream: connection opened")

	// Same as in EventStreamSSE: resolve the service here and wait for the tail
	// goroutine before returning.
	_logs := server.Config.Services.Logs
	var tailDone sync.WaitGroup

	defer func() {
		cancel(nil)
		tailDone.Wait()
		log.Debug().Msg("log stream: connection closed")
	}()

	err = _logs.Open(ctx, step.ID)
	if err != nil {
		log.Error().Err(err).Msg("log stream: open failed")
		logWriteStringErr(io.WriteString(rw, "event: error\ndata: can't open stream\n\n"))
		return
	}

	tailDone.Go(func() {
		batches := make(logging.LogChan, maxQueuedBatchesPerClient)

		var innerDone sync.WaitGroup
		innerDone.Go(func() {
			for entries := range batches {
				for _, entry := range entries {
					if entry.Attempt != 0 && entry.Attempt != step.Attempt {
						continue // the client asks for the log of a new attempt anew
					}
					if ee, err := json.Marshal(entry); err == nil {
						select {
						case <-ctx.Done():
							return
						case logChan <- ee:
						}
					} else {
						log.Error().Err(err).Msg("unable to serialize log entry")
					}
				}
			}
		})

		err := _logs.Tail(ctx, step.ID, batches)
		if err != nil {
			log.Error().Err(err).Msg("tail of logs failed")
		}

		close(batches)
		innerDone.Wait()
		cancel(err)
	})

	stopping := middleware.StoppingOf(c)
	id := 1
	last := lastLogLine(step.Attempt, c.Request.Header.Get("Last-Event-ID"))
	if last != 0 {
		log.Debug().Msgf("log stream: reconnect: last-event-id: %d", last)
	}

	for {
		select {
		case <-ctx.Done(): // Monitor if the "tail" context is canceled.
			if err := context.Cause(ctx); errors.Is(err, context.Canceled) {
				log.Debug().Msg("log stream: eof")
				logWriteStringErr(io.WriteString(rw, "event: eof\ndata: eof\n\n"))
				flusher.Flush()
				return
			}
		case <-requestCtx.Done(): // Monitor the request context for cancellation when the client has gone away.
			log.Debug().Msg("log stream: closed, client has gone away")
			return
		case <-stopping: // the server stops; the client reconnects, without an eof
			log.Debug().Msg("log stream: closed, the server stops")
			return
		case <-time.After(idlePingTime):
			logWriteStringErr(io.WriteString(rw, ": ping\n\n"))
			flusher.Flush()
		case buf, ok := <-logChan:
			if ok {
				if id > last {
					logWriteStringErr(io.WriteString(rw, "id: "+logEventID(step.Attempt, id)))
					logWriteStringErr(io.WriteString(rw, "\n"))
					logWriteStringErr(io.WriteString(rw, "data: "))
					logWriteStringErr(rw.Write(buf))
					logWriteStringErr(io.WriteString(rw, "\n\n"))
					flusher.Flush()
				}
				id++
			}
		}
	}
}

// logEventID is the id of the line'th line sent of the log of the attempt of a
// step: from the second attempt on it names the attempt.
func logEventID(attempt, line int) string {
	if attempt > 1 {
		return fmt.Sprintf("%d-%d", attempt, line)
	}
	return strconv.Itoa(line)
}

// lastLogLine is the line the id is of, 0 if it is of another attempt than the
// one asked for: its lines are all new to the client.
func lastLogLine(attempt int, id string) int {
	of := "1"
	line := id
	if a, l, ok := strings.Cut(id, "-"); ok {
		of, line = a, l
	}
	if of != strconv.Itoa(max(attempt, 1)) {
		return 0
	}
	last, _ := strconv.Atoi(line)
	return last
}

func logWriteStringErr(_ int, err error) {
	if err != nil {
		log.Error().Err(err).Caller(1).Msg("fail to write string")
	}
}

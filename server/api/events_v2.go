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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

const (
	// A client is told to reconnect after eventsRetryMillis.
	eventsRetryMillis = 3000
)

// An idle event stream is pinged every eventsPingInterval.
var eventsPingInterval = 15 * time.Second

// droppedEventsV2Streams counts the /api/v2/events streams ended because
// their client did not keep up with the events.
var droppedEventsV2Streams = promauto.NewCounter(prometheus.CounterOpts{
	Namespace: "woodpecker",
	Name:      "events_v2_streams_dropped_total",
	Help:      "Streams of /api/v2/events ended because the client did not keep up with the events.",
})

// EventStreamV2Data documents the data of the frames of /api/v2/events: an
// event, named by its type, or a frame about the stream, named hello, reset
// or end.
type EventStreamV2Data struct {
	Event events.Event `json:"event"`
	Hello events.Hello `json:"hello"`
	Reset events.Reset `json:"reset"`
	End   events.End   `json:"end"`
} //	@name	EventStreamData

// EventStreamV2 serves the events of the hub.
//
//	@Summary		Stream typed pipeline events
//	@Description	Server-sent events, one per change of a pipeline, workflow or step, of the repos the user can read.
//	@Description	Each has an id; a client that reconnects with the last one in Last-Event-ID is replayed what it missed,
//	@Description	or told by a reset frame that it has to load the current state. The name of an event has a dot, that of
//	@Description	a frame about the stream (hello, reset, end) never: a client ignores names it does not know. Events are
//	@Description	delivered at least once while the cursor is within the events kept; dedup them by id. See the
//	@Description	documentation of /api/v2/events.
//	@Router			/v2/events [get]
//	@Produce		text/event-stream
//	@Success		200	{object}	EventStreamV2Data	"the data of each frame, by its name"
//	@Failure		400	{object}	apiv2.Error
//	@Failure		401	{object}	apiv2.Error
//	@Failure		404	{object}	apiv2.Error
//	@Failure		503	{object}	apiv2.Error
//	@Tags			Events
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
//	@Param			Last-Event-ID	header	string	false	"the id of the last event got: replay the ones after it; oldest replays every event kept"
//	@Param			since			query	string	false	"as Last-Event-ID"
//	@Param			repo			query	string	false	"only of these repos, by id or full name; may repeat or be separated by commas"
//	@Param			branch			query	string	false	"only of pipelines of this branch"
//	@Param			pipeline_id		query	int		false	"only of the pipeline with this id"
//	@Param			pipeline_number	query	int		false	"only of the pipeline with this number, of the one repo given"
//	@Param			min_severity	query	string	false	"the least severity: debug, info, notice, warning or error"	default(notice)
//	@Param			focus_pipeline	query	int		false	"the id of a pipeline whose events come whatever their severity, the others by min_severity"
//	@Param			type			query	string	false	"only of these types, e.g. step.failed; may repeat or be separated by commas"
func EventStreamV2(hub *events.Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		if hub == nil {
			abortV2f(c, view.Unavailable, "events are not available")
			return
		}
		streamEvents(c, hub)
	}
}

func streamEvents(c *gin.Context, hub *events.Hub) {
	principal := session.PrincipalOf(c)
	user := principal.User
	access := view.NewAccess(store.FromContext(c), view.Principal{User: principal.User, Bot: principal.Bot})

	filter, err := parseEventsFilter(c, access)
	if err != nil {
		writeV2Error(c, err)
		return
	}
	cursor, err := parseEventsCursor(c)
	if err != nil {
		writeV2Error(c, err)
		return
	}

	rw := c.Writer
	if _, ok := rw.(http.Flusher); !ok {
		abortV2f(c, view.Internal, "Streaming not supported")
		return
	}
	rc := http.NewResponseController(rw)

	sub, start := hub.Subscribe(filter, cursor)
	defer sub.Close()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	if err := writeEvent(rc, rw, "retry: ", strconv.Itoa(eventsRetryMillis), "\n\n"); err != nil {
		log.Debug().Err(err).Msg("events v2: cannot write to the client")
		return
	}
	hello := events.Hello{
		V:      events.SchemaVersion,
		Server: server.Config.Server.Host,
		Epoch:  start.Epoch,
		Head:   start.Head,
		Oldest: start.Oldest,
	}
	if err := writeStreamEvent(rc, rw, strconv.FormatInt(start.Resume, 10), events.FrameHello, hello); err != nil {
		return
	}
	if start.Reset != "" {
		reset := events.Reset{
			V: events.SchemaVersion, Reason: start.Reset, Epoch: start.Epoch, Head: start.Head, Oldest: start.Oldest,
		}
		if err := writeStreamEvent(rc, rw, "", events.FrameReset, reset); err != nil {
			return
		}
	}

	// end ends the stream with an end frame.
	end := func(code string) {
		_ = writeStreamEvent(rc, rw, "", events.FrameEnd, events.EndOf(code))
	}
	// position is the id the client's cursor is at: the last event written
	// to it, or where it went on from.
	position := start.Resume
	// write writes an event; one that is live, not replayed, is timed
	write := func(rec *events.Record, live bool) bool {
		wrote, err := writeRecord(rc, rw, access, rec)
		if errors.Is(err, errUserGone) {
			end(events.EndUnauthorized)
		}
		if wrote {
			position = rec.Event.ID
			if live {
				rec.Delivered(time.Now())
			}
		}
		return err == nil
	}

	for i := range start.Replay {
		if !write(&start.Replay[i], false) {
			return
		}
	}

	requestCtx := c.Request.Context()
	stopping := middleware.StoppingOf(c)
	ping := time.NewTicker(eventsPingInterval)
	defer ping.Stop()
	for {
		select {
		case <-requestCtx.Done():
			return
		case <-stopping:
			// the client reconnects with the last id, to another server or
			// this one once it is back
			return
		case <-ping.C:
			if errors.Is(access.Refresh(), errUserGone) {
				end(events.EndUnauthorized)
				return
			}
			// the ping moves the cursor past the events the buffer dropped,
			// so that a quiet stream reconnects without a reset
			position = sub.Position(position)
			if err := writeEvent(rc, rw, "id: ", strconv.FormatInt(position, 10), "\n: ping\n\n"); err != nil {
				return
			}
		case <-sub.Wake():
			for {
				rec, ok, err := sub.TryNext()
				if errors.Is(err, events.ErrTooSlow) {
					droppedEventsV2Streams.Inc()
					log.Warn().Str("user", user.Login).Msg("events v2: dropped a client that does not keep up with the events")
					end(events.EndTooSlow)
					return
				}
				if !ok {
					break
				}
				if !write(&rec, true) {
					return
				}
			}
		}
	}
}

// eventWriteTimeout is how long writing one event to a client may take before
// the stream is given up. A variable for tests.
var eventWriteTimeout = time.Second * 30

// extendWriteDeadline gives the next write to the client eventWriteTimeout, so
// a client that stopped reading ends its stream. Writers that can't set a
// deadline (e.g. in tests) are left as they are.
func extendWriteDeadline(rc *http.ResponseController) {
	if err := rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Debug().Err(err).Msg("cannot set write deadline")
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

// writeStreamEvent writes an event about the stream itself, with the id
// given if any.
func writeStreamEvent(rc *http.ResponseController, w io.Writer, id, name string, data any) error {
	encoded, err := json.Marshal(data)
	if err == nil {
		var idLine string
		if id != "" {
			idLine = "id: " + id + "\n"
		}
		err = writeEvent(rc, w, idLine, "event: ", name, "\ndata: ", string(encoded), "\n\n")
	}
	if err != nil {
		log.Debug().Err(err).Msg("events v2: cannot write to the client")
	}
	return err
}

// writeRecord writes an event if the user may read it, telling whether it
// did. It returns errUserGone once the user is.
func writeRecord(rc *http.ResponseController, w io.Writer, access *view.Access, rec *events.Record) (bool, error) {
	allowed, err := access.Allowed(rec.Event.RepoID)
	if err != nil || !allowed {
		return false, err
	}
	err = writeEvent(rc, w, "id: ", strconv.FormatInt(rec.Event.ID, 10), "\nevent: ", string(rec.Event.Type), "\ndata: ", string(rec.Data), "\n\n")
	if err != nil {
		log.Debug().Err(err).Msg("events v2: cannot write to the client")
		return false, err
	}
	return true, nil
}

// parseEventsFilter reads the filter of the query. A repo or pipeline that
// does not exist or the user cannot read is not found.
func parseEventsFilter(c *gin.Context, access *view.Access) (events.Filter, error) {
	filter := events.Filter{MinSeverity: events.Notice, Branch: c.Query("branch")}
	if err := refuseRenamed(c, map[string]string{"pipeline": "pipeline_id", "number": "pipeline_number", "types": "type"}); err != nil {
		return filter, err
	}
	for _, name := range []string{"repo", "type"} {
		if _, given := c.GetQuery(name); given && len(queryList(c, name)) == 0 {
			return filter, badRequest("%s: want at least one", name)
		}
	}

	if s := c.Query("min_severity"); s != "" {
		severity, err := events.ParseSeverity(s)
		if err != nil {
			return filter, badRequest("min_severity: %v", err)
		}
		filter.MinSeverity = severity
	}
	for _, name := range queryList(c, "type") {
		t, err := events.ParseType(name)
		if err != nil {
			return filter, badRequest("type: %v", err)
		}
		filter.Types = append(filter.Types, t)
	}

	var repos []*model.Repo
	for _, ref := range queryList(c, "repo") {
		repo, err := access.FindRepo(ref)
		if err != nil {
			return filter, err
		}
		repos = append(repos, repo)
		filter.RepoIDs = append(filter.RepoIDs, repo.ID)
	}

	pipelineParam, numberParam := c.Query("pipeline_id"), c.Query("pipeline_number")
	switch {
	case pipelineParam != "" && numberParam != "":
		return filter, badRequest("pipeline_number: give pipeline_id or pipeline_number, not both")
	case pipelineParam != "":
		id, err := strconv.ParseInt(pipelineParam, 10, 64)
		if err != nil || id <= 0 {
			return filter, badRequest("pipeline_id: want a pipeline id")
		}
		pipeline, err := findPipeline(access, id)
		if err != nil {
			return filter, err
		}
		filter.PipelineID = pipeline.ID
	case numberParam != "":
		number, err := strconv.ParseInt(numberParam, 10, 64)
		if err != nil || number <= 0 {
			return filter, badRequest("pipeline_number: want a pipeline number")
		}
		if len(repos) != 1 {
			return filter, badRequest("pipeline_number: give the one repo it is of")
		}
		pipeline, err := access.Store().GetPipelineNumber(repos[0], number)
		if err != nil {
			return filter, notFoundOr(err)
		}
		filter.PipelineID = pipeline.ID
	}

	if focusParam := c.Query("focus_pipeline"); focusParam != "" {
		id, err := strconv.ParseInt(focusParam, 10, 64)
		if err != nil || id <= 0 {
			return filter, badRequest("focus_pipeline: want a pipeline id")
		}
		pipeline, err := findPipeline(access, id)
		if err != nil {
			return filter, err
		}
		filter.FocusPipelineID = pipeline.ID
	}
	return filter, nil
}

// findPipeline finds a pipeline the user may read by its id.
func findPipeline(access *view.Access, id int64) (*model.Pipeline, error) {
	pipeline, err := access.Store().GetPipeline(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	allowed, err := access.Allowed(pipeline.RepoID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errNotFound
	}
	return pipeline, nil
}

// CursorOldest is the cursor of the oldest event kept: a stream from it
// replays every event kept.
const CursorOldest = "oldest"

// parseEventsCursor reads the cursor: the Last-Event-ID header, else the
// since query parameter.
func parseEventsCursor(c *gin.Context) (events.Cursor, error) {
	value, name := c.GetHeader("Last-Event-ID"), "Last-Event-ID"
	if value == "" {
		value, name = c.Query("since"), "since"
	}
	switch value {
	case "":
		return events.Cursor{}, nil
	case CursorOldest:
		return events.Cursor{Set: true, Oldest: true}, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return events.Cursor{}, badRequest("%s: want an event id, or oldest", name)
	}
	return events.Cursor{ID: id, Set: true}, nil
}

// refuseRenamed refuses a request with a parameter of the names before API
// v2 was frozen: it would be ignored, and the request answered as if it was
// not given.
func refuseRenamed(c *gin.Context, renamed map[string]string) error {
	for old, name := range renamed {
		if _, given := c.GetQuery(old); given {
			return badRequest("%s: renamed %s", old, name)
		}
	}
	return nil
}

// queryList is the values of a query parameter that may repeat, each a list
// separated by commas, without the empty ones.
func queryList(c *gin.Context, name string) []string {
	var list []string
	for _, value := range c.QueryArray(name) {
		for item := range strings.SplitSeq(value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				list = append(list, item)
			}
		}
	}
	return list
}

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

// Package events turns the pipeline snapshots the server publishes into few,
// small, typed events: a step that started, a workflow that finished, a
// pipeline that failed. It keeps the latest of them in a ring buffer, so a
// subscriber that reconnects with the id of the last event it got is replayed
// what it missed.
package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// The events and the frames of a stream have the JSON of their twins in
// woodpecker-go, the types clients use; e2e checks they stay alike.

// SchemaVersion is the "v" of every event and frame. Fields may be
// added without changing it; it changes when an existing field changes its
// meaning.
const SchemaVersion = 1

// Type names what an event is about.
type Type string

const (
	PipelineCreated Type = "pipeline.created"
	PipelineBlocked Type = "pipeline.blocked"
	// PipelineApproved is a blocked pipeline that somebody approved: it is to run.
	PipelineApproved Type = "pipeline.approved"
	PipelineStarted  Type = "pipeline.started"
	PipelineFinished Type = "pipeline.finished"
	WorkflowStarted  Type = "workflow.started"
	WorkflowFinished Type = "workflow.finished"
	// WorkflowRequeued is a workflow put back to the queue to run again from
	// its start, as its agent was lost: the states of it and its steps before
	// no longer count.
	WorkflowRequeued Type = "workflow.requeued"
	StepStarted      Type = "step.started"
	// StepAfterBegan is a running step whose commands ended, however they did, and whose
	// after began.
	StepAfterBegan Type = "step.after"
	StepFinished   Type = "step.finished"
	StepFailed     Type = "step.failed"
	// StepExplained follows a step.failed with the cause of the failure,
	// once it was found in the step's log.
	StepExplained Type = "step.explained"
	// StepStalled is a running step that wrote nothing to its log for
	// longer than its stall_after.
	StepStalled Type = "step.stalled"
	// StepResumed is a stalled step that wrote to its log again.
	StepResumed Type = "step.resumed"
	// StepLogDeleted is a step that ended whose log somebody deleted: its status is what it
	// was, and the log tells by whom and when.
	StepLogDeleted Type = "step.log_deleted"
	// PullUpdated is a pull request that changed: it was opened, pushed to,
	// renamed, closed or merged, or its CI, its review or what it waits for
	// changed. It is of no pipeline.
	PullUpdated Type = "pr.updated"
)

// Types are all event types, in the order they are documented.
var Types = []Type{
	PipelineCreated, PipelineBlocked, PipelineApproved, PipelineStarted, PipelineFinished,
	WorkflowStarted, WorkflowFinished, WorkflowRequeued,
	StepStarted, StepAfterBegan, StepFinished, StepFailed, StepExplained,
	StepStalled, StepResumed, StepLogDeleted,
	PullUpdated,
}

// ParseType parses the name of an event type.
func ParseType(s string) (Type, error) {
	for _, t := range Types {
		if string(t) == s {
			return t, nil
		}
	}
	return "", fmt.Errorf("unknown event type %q", s)
}

// Severity tells how much an event matters to whoever watches the CI.
type Severity int

const (
	// Debug is progress nobody waits for: a step started.
	Debug Severity = iota
	// Info is progress that is worth a look: a step or workflow that
	// succeeded, a pipeline created.
	Info
	// Notice is what one watching a pipeline waits for: it started,
	// a workflow or the pipeline finished well, a failure that is ignored.
	Notice
	// Warning needs a human, or a human stopped it: a pipeline
	// waiting for approval, one canceled or declined, a step killed.
	Warning
	// Error is a failure: a step, workflow or pipeline that failed,
	// timed out or ran into an error.
	Error
)

var severityNames = []string{"debug", "info", "notice", "warning", "error"}

// SeverityNames are the names of the severities, the least first.
func SeverityNames() []string { return append([]string(nil), severityNames...) }

func (s Severity) String() string {
	if s < Debug || s > Error {
		return fmt.Sprintf("severity(%d)", int(s))
	}
	return severityNames[s]
}

// ParseSeverity parses the name of a severity.
func ParseSeverity(s string) (Severity, error) {
	for i, name := range severityNames {
		if strings.EqualFold(name, s) {
			return Severity(i), nil
		}
	}
	return 0, fmt.Errorf("unknown severity %q, want one of %s", s, strings.Join(severityNames, ", "))
}

func (s Severity) MarshalText() ([]byte, error) {
	if s < Debug || s > Error {
		return nil, fmt.Errorf("invalid severity %d", int(s))
	}
	return []byte(severityNames[s]), nil
}

func (s *Severity) UnmarshalText(text []byte) error {
	parsed, err := ParseSeverity(string(text))
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// Event is one change of a pipeline, a workflow, a step or a pull request. Its JSON is flat
// and within MaxBytes of its type.
type Event struct {
	V int `json:"v"`
	// ID is the event's id, the same as the stream's; the ids of one server
	// grow by one across all repos.
	ID int64 `json:"id"`
	// Type is the type of the event; the types are open, see /api/v2/meta.
	Type Type `json:"type" swaggertype:"string"`
	// Severity is debug, info, notice, warning or error; the severities
	// are open.
	Severity Severity `json:"severity" swaggertype:"string"`
	// TS is when it happened, RFC 3339 in UTC.
	TS string `json:"ts"`

	RepoID int64  `json:"repo_id"`
	Repo   string `json:"repo"`
	// PipelineID is 0 on pr.updated.
	PipelineID int64 `json:"pipeline_id"`
	// PipelineNumber is the number of the pipeline in its repo.
	PipelineNumber int64  `json:"pipeline_number"`
	Branch         string `json:"branch,omitempty"`

	Workflow   string `json:"workflow,omitempty"`
	WorkflowID int64  `json:"workflow_id,omitempty"`
	Step       string `json:"step,omitempty"`
	StepID     int64  `json:"step_id,omitempty"`
	// Pull is the number of the pull request, of pr.updated and of a pipeline
	// that runs on the commits of one.
	Pull int64 `json:"pull,omitempty"`
	// Group is what an open pull request waits for after pr.updated, MoverRole
	// who has the move, as /api/v2/pulls tells them; the values are open.
	Group     string `json:"group,omitempty"`
	MoverRole string `json:"mover_role,omitempty"`
	// Attempt is which run of the step it is, on a step event, or of the
	// workflow, from 2 on: left out for the first. The two are counted apart,
	// and may differ: a step event is of its workflow by WorkflowID.
	Attempt int `json:"attempt,omitempty"`

	// Status is the status of what the event is about after it: of a pull
	// request open, closed or merged, unknown when its forge no longer tells of
	// it.
	Status string `json:"status"`
	// ExitCode is set on the end of a step that started.
	ExitCode *int `json:"exit_code,omitempty"`
	// Ignored marks a failed step whose failure does not fail its workflow.
	Ignored bool `json:"ignored,omitempty"`
	// DurationS is how long it ran, on the end of what started.
	DurationS *int64 `json:"duration_s,omitempty"`
	// SilentS is how long the step wrote nothing to its log, in seconds:
	// so far on step.stalled, in all on step.resumed.
	SilentS *int64 `json:"silent_s,omitempty"`

	// Reason is why, on workflow.requeued: agent_lost; the reasons are open.
	Reason string `json:"reason,omitempty"`

	// Summary is one line for a human, made from the fields above and never
	// from a log.
	Summary string `json:"summary"`
	// Truncated marks an event whose repo, branch, workflow or step name
	// was cut to fit it: the names of an event are for display, its ids
	// are exact.
	Truncated bool `json:"truncated,omitempty"`

	// Cause is what made a step fail, on step.explained.
	Cause *Cause `json:"cause,omitempty"`

	// EndedAt is, of pipeline.finished, when the server wrote the end, on
	// its clock, if the writer told it; not sent.
	EndedAt time.Time `json:"-"`
} //	@name	Event

// Cause is the first cause a step failed for, as found in its log. Its title
// and excerpt may quote the log, text of whoever wrote the step, so it is
// marked untrusted.
type Cause struct {
	// Kind names what found it: oom, timeout, error, mtr, gotest,
	// playwright, panic, gtest, crash, ctest, cmake, ninja, compile,
	// dh_install, debhelper or exit.
	Kind string `json:"kind"`
	// Title is one line about it, at most 160 characters.
	Title string `json:"title"`
	// Line is the number of the log line it is at, as the UI shows it, if
	// it is at one.
	Line int `json:"line,omitempty"`
	// Confidence is high, medium or low.
	Confidence string `json:"confidence"`
	// Part is the part of the step it is of, commands or after, if the step has an after.
	Part string `json:"part,omitempty"`
	// Excerpt are the lines of the log that show it, shortened to fit the
	// event.
	Excerpt []Line `json:"excerpt,omitempty"`
	// Untrusted is always true: the title and the excerpt are text of the
	// log.
	Untrusted bool `json:"untrusted"`
} //	@name	EventCause

// Line is a line of a log, without its escape sequences.
type Line struct {
	// N is its number as the UI shows it, from 1.
	N    int    `json:"n"`
	Text string `json:"text"`
} //	@name	EventLine

// ResetReason tells why a cursor could not be replayed from.
type ResetReason string

const (
	// ResetRestart is a cursor from before the server started.
	ResetRestart ResetReason = "restart"
	// ResetExpired is a cursor older than the oldest event kept.
	ResetExpired ResetReason = "expired"
	// ResetInvalid is a cursor newer than the newest event.
	ResetInvalid ResetReason = "invalid"
)

// ResetReasons are all reasons of a reset, in the order they are
// documented.
var ResetReasons = []ResetReason{ResetRestart, ResetExpired, ResetInvalid}

// EndCodes are all codes of an end frame, in the order they are documented.
var EndCodes = []string{EndTooSlow, EndUnauthorized}

// MaxNameBytes is how long a name of an event is at most: a longer one is
// cut, and the event marked truncated.
const MaxNameBytes = maxNameBytes

// MaxSummaryRunes is how long the summary of an event is at most.
const MaxSummaryRunes = maxSummaryRunes

// Hello is the data of the "hello" frame a stream starts with. Its SSE
// id is where the stream goes on from.
type Hello struct {
	V      int    `json:"v"`
	Server string `json:"server"`
	// Epoch is the id the events of this run of the server start after: it
	// changes when the server restarts.
	Epoch int64 `json:"epoch"`
	// Head is the id of the newest event, Oldest of the oldest kept; 0 when
	// there is none.
	Head   int64 `json:"head"`
	Oldest int64 `json:"oldest"`
} //	@name	EventsHello

// Reset is the data of the "reset" frame: the events after the cursor
// given are not all kept, none is replayed, and the client loads the state it
// needs.
type Reset struct {
	V int `json:"v"`
	// Reason is restart, expired or invalid; the reasons are open.
	Reason ResetReason `json:"reason" swaggertype:"string"`
	Epoch  int64       `json:"epoch"`
	Head   int64       `json:"head"`
	Oldest int64       `json:"oldest"`
} //	@name	EventsReset

// The codes of an "end" frame.
const (
	// EndTooSlow ends a stream whose client did not read the events fast
	// enough; it reconnects with the last id to get the rest.
	EndTooSlow = "too_slow"
	// EndUnauthorized ends a stream whose user is gone.
	EndUnauthorized = "unauthorized"
)

// End is the data of the "end" frame a stream ends with. A client
// reconnects with the last id it got if Retryable, and stops if not, whatever
// the code.
type End struct {
	V         int    `json:"v"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
} //	@name	EventsEnd

// EndOf is the end frame of the code.
func EndOf(code string) End {
	return End{V: SchemaVersion, Code: code, Retryable: code == EndTooSlow}
}

// The names of the frames of a stream that are not events. The name of an
// event always has a dot, the name of a frame never: a client ignores a
// frame without a dot that it does not know.
const (
	FrameHello = "hello"
	FrameReset = "reset"
	FrameEnd   = "end"
)

// Frames are the names of all frames, in the order they are documented.
var Frames = []string{FrameHello, FrameReset, FrameEnd}

const (
	// MaxEventBytes is the most bytes the JSON of one event takes, unless
	// its type has a budget of its own in maxBytesOfType.
	MaxEventBytes = 512
	// A repo, branch, workflow or step name longer than maxNameBytes is cut.
	// The ids stay exact.
	maxNameBytes = 48
	// A summary has at most maxSummaryRunes.
	maxSummaryRunes = 160
)

// MaxStepExplainedBytes is the most bytes the JSON of a step.explained event
// takes: it carries the cause of the failure.
const MaxStepExplainedBytes = 1536

// maxBytesOfType are the types whose events may take more than
// MaxEventBytes.
var maxBytesOfType = map[Type]int{StepExplained: MaxStepExplainedBytes}

// Explained is the step.explained event of the step of a step.failed: the
// same step with the cause, at the time given, of the severity of the
// failure. It gets its id when it is appended.
func Explained(failed *Event, cause Cause, at time.Time) Event {
	e := *failed
	e.ID, e.V = 0, 0
	e.Type = StepExplained
	e.TS = at.UTC().Format(time.RFC3339)
	e.Cause = &cause
	e.Summary = cutSummary(fmt.Sprintf("#%d %s/%s failed: %s", e.PipelineNumber, short(e.Workflow), short(e.Step), cause.Kind))
	return e
}

// Stalled is the step.stalled event of the running step of a step.started
// event, silent for the time given, at the time given. It gets its id when
// it is appended.
func Stalled(started *Event, silent time.Duration, at time.Time) Event {
	return silence(started, StepStalled, Warning, silent, at, "no output for %s")
}

// Resumed is the step.resumed event of a stalled step, that wrote to its log
// again after being silent for the time given.
func Resumed(started *Event, silent time.Duration, at time.Time) Event {
	return silence(started, StepResumed, Notice, silent, at, "output again after %s")
}

// LogDeleted is the step.log_deleted event of the step of a pipeline, at the time given. It
// gets its id when it is appended.
func LogDeleted(repo *model.Repo, p *model.Pipeline, w *model.Workflow, s *model.Step, at time.Time) Event {
	e := StepOf(repo, p, w, s, at)
	e.Type, e.Severity, e.TS = StepLogDeleted, Notice, at.UTC().Format(time.RFC3339)
	e.Summary = cutSummary(fmt.Sprintf("#%d %s/%s: its log was deleted", e.PipelineNumber, short(e.Workflow), short(e.Step)))
	return e
}

// PullChanged is the pr.updated event of the pull request of the repo with the
// number, in the state now, with what it waits for, zero of one that is not
// open. It names no title: that is text of whoever wrote it. It gets its id when
// it is appended.
func PullChanged(repo *model.Repo, number int64, state string, turn *model.PullTurn, at time.Time) Event {
	now := state
	if turn.Group != "" {
		now += ", " + string(turn.Group)
	}
	return Event{
		Type: PullUpdated, Severity: Notice, TS: at.UTC().Format(time.RFC3339),
		RepoID: repo.ID, Repo: repo.FullName, Pull: number, Status: state,
		Group: string(turn.Group), MoverRole: string(turn.MoverRole),
		Summary: fmt.Sprintf("pull request #%d changed: %s", number, now),
	}
}

func silence(started *Event, t Type, severity Severity, silent time.Duration, at time.Time, what string) Event {
	e := *started
	e.ID, e.V = 0, 0
	e.Type, e.Severity = t, severity
	e.TS = at.UTC().Format(time.RFC3339)
	e.Status = string(model.StatusRunning)
	e.ExitCode, e.DurationS, e.Ignored, e.Cause = nil, nil, false, nil
	seconds := int64(silent / time.Second)
	e.SilentS = &seconds
	e.Summary = cutSummary(fmt.Sprintf("#%d %s/%s "+what, e.PipelineNumber, short(e.Workflow), short(e.Step),
		time.Duration(seconds)*time.Second))
	return e
}

// MaxBytes is the most bytes the JSON of an event of the type takes.
func MaxBytes(t Type) int {
	if n, ok := maxBytesOfType[t]; ok {
		return n
	}
	return MaxEventBytes
}

// Encode gives the JSON of the event within the budget of its type. Without
// its cause it takes at most MaxEventBytes: its names are cut to
// maxNameBytes; if it is still longer, its summary is shortened first, then
// all its names alike. The cause takes what is left of the budget of the
// type: its excerpt is shortened by whole lines from the end and then within
// the first, then its title; a cause that still does not fit is left out.
func Encode(e Event) ([]byte, error) {
	cause := e.Cause
	e.Cause = nil
	data, err := encodeBase(&e)
	if err != nil || cause == nil {
		return data, err
	}

	budget := MaxBytes(e.Type)
	c := *cause // the caller's stays whole
	e.Cause = &c
	for {
		withCause, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		excess := len(withCause) - budget
		if excess <= 0 {
			return withCause, nil
		}
		if !cutCause(&c, excess) {
			return data, nil
		}
	}
}

// encodeBase gives the JSON of an event within MaxEventBytes, cutting its
// names and summary.
func encodeBase(e *Event) ([]byte, error) {
	for limit := maxNameBytes; ; limit -= nameCutStep {
		for _, name := range names(e) {
			if cut := truncateBytes(*name, limit); cut != *name {
				*name, e.Truncated = cut, true
			}
		}
		data, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		excess := len(data) - MaxEventBytes
		if excess > 0 && e.Summary != "" {
			e.Summary = truncateBytes(e.Summary, len(e.Summary)-excess)
			if data, err = json.Marshal(e); err != nil {
				return nil, err
			}
			excess = len(data) - MaxEventBytes
		}
		if excess <= 0 || limit <= nameCutStep {
			return data, nil
		}
	}
}

// minCauseTitleBytes is how short the title of a cause is cut at most.
const minCauseTitleBytes = 40

// cutCause shortens a cause that is excess bytes too long: the last line of
// its excerpt, the one line left, then its title. It tells whether it could
// cut anything.
func cutCause(c *Cause, excess int) bool {
	switch {
	case len(c.Excerpt) > 1:
		c.Excerpt = c.Excerpt[:len(c.Excerpt)-1]
		return true
	case len(c.Excerpt) == 1:
		if text := c.Excerpt[0].Text; len(text) > excess+len(ellipsis) {
			c.Excerpt = []Line{{N: c.Excerpt[0].N, Text: truncateBytes(text, len(text)-excess)}}
		} else {
			c.Excerpt = nil
		}
		return true
	case len(c.Title) > minCauseTitleBytes:
		c.Title = truncateBytes(c.Title, max(len(c.Title)-excess, minCauseTitleBytes))
		return true
	}
	return false
}

// nameCutStep is by how many bytes the names of an event too long are cut
// at a time.
const nameCutStep = 8

func names(e *Event) []*string {
	return []*string{&e.Repo, &e.Branch, &e.Workflow, &e.Step}
}

// ellipsis marks a cut string.
const ellipsis = "…"

// truncateBytes cuts s to at most n bytes, on a rune boundary, marking the
// cut with an ellipsis.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= len(ellipsis) {
		return ""
	}
	cut := n - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

// cutSummary cuts a summary to maxSummaryRunes, marking the cut with an ellipsis.
func cutSummary(s string) string {
	if utf8.RuneCountInString(s) <= maxSummaryRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxSummaryRunes-1]) + ellipsis
}

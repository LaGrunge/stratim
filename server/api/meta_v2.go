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
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// APIVersion is the version of the API whose meta /api/v2/meta tells.
const APIVersion = "2"

// Compat is what a client of API v2 has to expect.
const Compat = "fields, enum values, event types, frames and error codes may be added: a client ignores the " +
	"fields, event types and frames it does not know and takes an enum value or error code it does not know as " +
	"unknown, not as an error. Until v2 is stable anything may change."

// Meta tells a client of API v2 what to expect of it: its stability, the
// values of its enums, which are open, and its limits.
type Meta struct {
	API      MetaAPI      `json:"api"`
	Server   MetaServer   `json:"server"`
	Features MetaFeatures `json:"features"`
	Events   MetaEvents   `json:"events"`
	// Statuses are the statuses of pipelines, workflows and steps, with
	// their class: done once it ended, failed if it failed.
	Statuses  []MetaStatus   `json:"statuses"`
	Wait      MetaWait       `json:"wait"`
	Pipelines MetaPipelines  `json:"pipelines"`
	Log       MetaLog        `json:"log"`
	Explain   MetaExplain    `json:"explain"`
	Restart   MetaRestart    `json:"restart"`
	BotTokens MetaBotTokens  `json:"bot_tokens"`
	Errors    MetaErrorCodes `json:"errors"`
} //	@name	Meta

// MetaAPI is the version and stability of the API.
type MetaAPI struct {
	Version string `json:"version"`
	// Stability is unstable until v2 is released, then stable.
	Stability string `json:"stability"`
	// SchemaV is the "v" of the events and frames.
	SchemaV int    `json:"schema_v"`
	Compat  string `json:"compat"`
} //	@name	MetaAPI

// MetaServer is the server answering.
type MetaServer struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	// StartedAt is when it started, RFC 3339 in UTC.
	StartedAt string `json:"started_at"`
} //	@name	MetaServer

// MetaFeatures tell what the server offers as it is configured; what it does
// not is answered 503 unavailable.
type MetaFeatures struct {
	Events     bool `json:"events"`
	Explain    bool `json:"explain"`
	LogWindows bool `json:"log_windows"`
	SLO        bool `json:"slo"`
	Stalls     bool `json:"stalls"`
	// APIDocs is the description of the API to read and try, at
	// /swagger/index.html; without it there is no such page.
	APIDocs bool `json:"api_docs"`
} //	@name	MetaFeatures

// MetaEvents tells how events are delivered.
type MetaEvents struct {
	// Epoch is the id the events of this run of the server start after.
	Epoch int64 `json:"epoch"`
	// Delivery is at_least_once_within_window: an event after a cursor is
	// replayed while it is among the events kept, else a reset tells it is
	// not.
	Delivery string `json:"delivery"`
	// DedupBy is the field events are told apart by: id.
	DedupBy string `json:"dedup_by"`
	// Kept are how many of the latest events are kept for replay.
	Kept int `json:"kept"`
	// QueueLimit are how many events may wait for a stream before it is
	// ended as too slow.
	QueueLimit int `json:"queue_limit"`
	RetryMS    int `json:"retry_ms"`
	PingS      int `json:"ping_s"`
	// MaxBytes is how long an event is at most, by type; default for the
	// types not named.
	MaxBytes           map[string]int `json:"max_bytes"`
	NameMaxBytes       int            `json:"name_max_bytes"`
	SummaryMaxChars    int            `json:"summary_max_chars"`
	Types              []string       `json:"types"`
	Severities         []string       `json:"severities"`
	DefaultMinSeverity string         `json:"default_min_severity"`
	Frames             []string       `json:"frames"`
	ResetReasons       []string       `json:"reset_reasons"`
	EndCodes           []MetaEndCode  `json:"end_codes"`
} //	@name	MetaEvents

// MetaEndCode is a code of an end frame.
type MetaEndCode struct {
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
} //	@name	MetaEndCode

// MetaStatus is a status and its class.
type MetaStatus struct {
	Name   string `json:"name"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed"`
} //	@name	MetaStatus

// MetaRange is the default and the bounds of a parameter.
type MetaRange struct {
	Default int `json:"default"`
	Min     int `json:"min"`
	Max     int `json:"max"`
} //	@name	MetaRange

// MetaWait tells of /api/v2/pipelines/{id}/wait.
type MetaWait struct {
	// Until are the conditions; step takes a name, as step:<name>.
	Until            []string  `json:"until"`
	Reasons          []string  `json:"reasons"`
	TimeoutS         MetaRange `json:"timeout_s"`
	StepNameMaxBytes int       `json:"step_name_max_bytes"`
} //	@name	MetaWait

// MetaPipelines tells of /api/v2/pipelines.
type MetaPipelines struct {
	Limit MetaRange `json:"limit"`
	// ReposMax is how many repos a page may be of.
	ReposMax int `json:"repos_max"`
	// Events are the values of the event filter, the triggers of pipelines.
	Events          []string `json:"events"`
	CommitPrefixMin int      `json:"commit_prefix_min"`
	FailedStepsMax  int      `json:"failed_steps_max"`
	TextMaxChars    int      `json:"text_max_chars"`
} //	@name	MetaPipelines

// MetaLog tells of the log windows.
type MetaLog struct {
	Lines             MetaRange `json:"lines"`
	MaxBytes          MetaRange `json:"max_bytes"`
	LineOverheadBytes int       `json:"line_overhead_bytes"`
	LineMaxBytes      int       `json:"line_max_bytes"`
	GrepMaxBytes      int       `json:"grep_max_bytes"`
	ContextMax        int       `json:"context_max"`
	StoppedBy         []string  `json:"stopped_by"`
	ConcurrentReads   int       `json:"concurrent_reads"`
	ReadTimeoutS      int       `json:"read_timeout_s"`
} //	@name	MetaLog

// MetaExplain tells of the explanations of failed steps.
type MetaExplain struct {
	CauseKinds    []string `json:"cause_kinds"`
	Confidences   []string `json:"confidences"`
	TitleMaxChars int      `json:"title_max_chars"`
	TailLines     int      `json:"tail_lines"`
} //	@name	MetaExplain

// MetaRestart tells of restarts.
type MetaRestart struct {
	ReasonMaxBytes         int `json:"reason_max_bytes"`
	IdempotencyKeyMaxBytes int `json:"idempotency_key_max_bytes"`
	IdempotencyKeyTTLS     int `json:"idempotency_key_ttl_s"`
} //	@name	MetaRestart

// MetaBotTokens tells of bot tokens.
type MetaBotTokens struct {
	Scopes        []string  `json:"scopes"`
	Statuses      []string  `json:"statuses"`
	ExpiresInDays MetaRange `json:"expires_in_days"`
	PerUser       int       `json:"per_user"`
	NameMaxChars  int       `json:"name_max_chars"`
	ReposMax      int       `json:"repos_max"`
	Limit         MetaRange `json:"limit"`
	CallsLimit    MetaRange `json:"calls_limit"`
} //	@name	MetaBotTokens

// MetaErrorCodes are the codes of the errors.
type MetaErrorCodes struct {
	Codes []MetaErrorCode `json:"codes"`
} //	@name	MetaErrorCodes

// MetaErrorCode is a code of an error, its HTTP status, and whether a
// request that got it may succeed when sent again.
type MetaErrorCode struct {
	Code       string `json:"code"`
	HTTPStatus int    `json:"http_status"`
	Retryable  bool   `json:"retryable"`
} //	@name	MetaErrorCode

// MetaDeps are what /api/v2/meta tells of: nil for what the server does
// not offer.
type MetaDeps struct {
	Hub     *events.Hub
	Explain bool
	Windows bool
	SLO     bool
	Stalls  bool
	APIDocs bool
	// URL is the address of the server with its root path.
	URL string
}

// metaCacheSeconds is how long a client may keep the meta.
const metaCacheSeconds = 60

// MetaV2 tells what to expect of API v2.
//
//	@Summary		What to expect of API v2
//	@Description	The stability of API v2, the server, what it offers, the values of the enums of the API, which are
//	@Description	open, and its limits. A client reads it at start, and again at most every minute.
//	@Router			/v2/meta [get]
//	@Produce		json
//	@Success		200	{object}	Meta
//	@Failure		401	{object}	apiv2.Error
//	@Tags			Meta
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func MetaV2(deps MetaDeps) gin.HandlerFunc {
	started := time.Now()
	return func(c *gin.Context) {
		meta := newMeta(deps, started)
		c.Header("Cache-Control", fmt.Sprintf("private, max-age=%d", metaCacheSeconds))
		etag := view.ETagOf(meta)
		c.Header("ETag", etag)
		if matches(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
		c.JSON(http.StatusOK, meta)
	}
}

// eventNames are the names of the events of pipelines.
func eventNames() []string {
	names := make([]string, len(model.WebhookEvents))
	for i, e := range model.WebhookEvents {
		names[i] = string(e)
	}
	return names
}

func newMeta(deps MetaDeps, started time.Time) *Meta {
	m := &Meta{
		API: MetaAPI{Version: APIVersion, Stability: apiv2.Stability, SchemaV: events.SchemaVersion, Compat: Compat},
		Server: MetaServer{
			Version: version.String(), URL: deps.URL, StartedAt: started.UTC().Format(time.RFC3339),
		},
		Features: MetaFeatures{
			Events: deps.Hub != nil, Explain: deps.Explain, LogWindows: deps.Windows, SLO: deps.SLO, Stalls: deps.Stalls,
			APIDocs: deps.APIDocs,
		},
		Events: MetaEvents{
			Delivery: "at_least_once_within_window", DedupBy: "id",
			RetryMS: eventsRetryMillis, PingS: int(eventsPingInterval / time.Second),
			MaxBytes: map[string]int{
				"default": events.MaxEventBytes, string(events.StepExplained): events.MaxStepExplainedBytes,
			},
			NameMaxBytes: events.MaxNameBytes, SummaryMaxChars: events.MaxSummaryRunes,
			Severities: events.SeverityNames(), DefaultMinSeverity: events.Notice.String(),
			Frames: slices.Clone(events.Frames),
		},
		Wait: MetaWait{
			Reasons: append(slices.Clone(events.Reasons), view.WaitTimeout, view.WaitStopping, view.ReasonNoPipeline),
			TimeoutS: MetaRange{
				Default: int(WaitDefaultTimeout / time.Second), Min: 1, Max: int(WaitMaxTimeout / time.Second),
			},
			StepNameMaxBytes: events.MaxUntilStepBytes,
		},
		Pipelines: MetaPipelines{
			Limit: MetaRange{Default: view.DefaultLimit, Min: 1, Max: view.MaxLimit}, ReposMax: view.MaxRepos,
			Events:          eventNames(),
			CommitPrefixMin: view.MinCommitPrefix, FailedStepsMax: view.MaxFailedSteps, TextMaxChars: view.MaxText,
		},
		Log: MetaLog{
			Lines: MetaRange{Default: explain.DefaultWindowLines, Min: 1, Max: explain.MaxWindowLines},
			MaxBytes: MetaRange{
				Default: explain.DefaultWindowBytes, Min: explain.MinWindowBytes, Max: explain.MaxWindowBytes,
			},
			LineOverheadBytes: explain.WindowLineBytes, LineMaxBytes: explain.MaxWindowLineBytes,
			GrepMaxBytes: explain.MaxGrepBytes, ContextMax: explain.MaxWindowContext,
			StoppedBy:       slices.Clone(explain.StoppedBy),
			ConcurrentReads: MaxStepLogReadsV2, ReadTimeoutS: int(stepLogV2Timeout / time.Second),
		},
		Explain: MetaExplain{
			CauseKinds:    explain.Kinds(),
			TitleMaxChars: explain.MaxTitleRunes, TailLines: explain.TailLines,
		},
		Restart: MetaRestart{
			ReasonMaxBytes: restartReasonMaxLen, IdempotencyKeyMaxBytes: idempotencyKeyMaxLen,
			IdempotencyKeyTTLS: int(idempotencyKeyTTL / time.Second),
		},
		BotTokens: MetaBotTokens{
			ExpiresInDays: MetaRange{Default: botTokenDefaultDays, Min: 1, Max: botTokenMaxDays},
			PerUser:       botTokensPerUser, NameMaxChars: model.BotTokenNameMaxLen, ReposMax: model.BotTokenMaxRepos,
			Limit:      MetaRange{Default: botTokensDefault, Min: 1, Max: botTokensMax},
			CallsLimit: MetaRange{Default: botCallsDefault, Min: 1, Max: botCallsMax},
		},
	}
	if deps.Hub != nil {
		m.Events.Epoch, m.Events.Kept, m.Events.QueueLimit = deps.Hub.Epoch(), deps.Hub.Kept(), deps.Hub.QueueLimit()
	}
	for _, t := range events.Types {
		m.Events.Types = append(m.Events.Types, string(t))
	}
	for _, r := range events.ResetReasons {
		m.Events.ResetReasons = append(m.Events.ResetReasons, string(r))
	}
	for _, code := range events.EndCodes {
		m.Events.EndCodes = append(m.Events.EndCodes, MetaEndCode{Code: code, Retryable: events.EndOf(code).Retryable})
	}
	for _, c := range explain.Confidences {
		m.Explain.Confidences = append(m.Explain.Confidences, string(c))
	}
	for _, s := range model.BotTokenStatuses {
		m.BotTokens.Statuses = append(m.BotTokens.Statuses, string(s))
	}
	for _, s := range model.Statuses {
		m.Statuses = append(m.Statuses, MetaStatus{Name: string(s), Done: s.IsDone(), Failed: summary.Failed(s)})
	}
	for _, k := range events.UntilKinds {
		m.Wait.Until = append(m.Wait.Until, string(k))
	}
	for _, scope := range model.BotScopesGrantable {
		m.BotTokens.Scopes = append(m.BotTokens.Scopes, string(scope))
	}
	for _, kind := range view.ErrorKinds {
		m.Errors.Codes = append(m.Errors.Codes, MetaErrorCode{
			Code: string(kind), HTTPStatus: apiv2.StatusOf(kind), Retryable: kind.Retryable(),
		})
	}
	return m
}

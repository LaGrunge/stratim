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

package woodpecker

import "fmt"

const pathMeta = "%s/api/v2/meta"

// Meta tells what to expect of API v2: the twin of the server's api.Meta.
// Its lists are the server's values now; the enums are open, so a value not
// listed may come from a newer server.
type Meta struct {
	API struct {
		Version string `json:"version"`
		// Stability is unstable until v2 is released, then stable.
		Stability string `json:"stability"`
		SchemaV   int    `json:"schema_v"`
		Compat    string `json:"compat"`
	} `json:"api"`
	Server struct {
		Version   string `json:"version"`
		URL       string `json:"url"`
		StartedAt string `json:"started_at"`
	} `json:"server"`
	Features struct {
		Events     bool `json:"events"`
		Explain    bool `json:"explain"`
		LogWindows bool `json:"log_windows"`
		SLO        bool `json:"slo"`
		Stalls     bool `json:"stalls"`
		APIDocs    bool `json:"api_docs"`
	} `json:"features"`
	Events struct {
		Epoch              int64          `json:"epoch"`
		Delivery           string         `json:"delivery"`
		DedupBy            string         `json:"dedup_by"`
		Kept               int            `json:"kept"`
		QueueLimit         int            `json:"queue_limit"`
		RetryMS            int            `json:"retry_ms"`
		PingS              int            `json:"ping_s"`
		MaxBytes           map[string]int `json:"max_bytes"`
		NameMaxBytes       int            `json:"name_max_bytes"`
		SummaryMaxChars    int            `json:"summary_max_chars"`
		Types              []string       `json:"types"`
		Severities         []string       `json:"severities"`
		DefaultMinSeverity string         `json:"default_min_severity"`
		Frames             []string       `json:"frames"`
		ResetReasons       []string       `json:"reset_reasons"`
		EndCodes           []struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		} `json:"end_codes"`
	} `json:"events"`
	// Statuses are the statuses with their class: done once it ended,
	// failed if it failed.
	Statuses []MetaStatus `json:"statuses"`
	Wait     struct {
		Until            []string  `json:"until"`
		Reasons          []string  `json:"reasons"`
		TimeoutS         MetaRange `json:"timeout_s"`
		StepNameMaxBytes int       `json:"step_name_max_bytes"`
	} `json:"wait"`
	Pipelines struct {
		Limit           MetaRange `json:"limit"`
		ReposMax        int       `json:"repos_max"`
		Events          []string  `json:"events"`
		CommitPrefixMin int       `json:"commit_prefix_min"`
		FailedStepsMax  int       `json:"failed_steps_max"`
		TextMaxChars    int       `json:"text_max_chars"`
	} `json:"pipelines"`
	Log struct {
		Lines             MetaRange `json:"lines"`
		MaxBytes          MetaRange `json:"max_bytes"`
		LineOverheadBytes int       `json:"line_overhead_bytes"`
		LineMaxBytes      int       `json:"line_max_bytes"`
		GrepMaxBytes      int       `json:"grep_max_bytes"`
		ContextMax        int       `json:"context_max"`
		StoppedBy         []string  `json:"stopped_by"`
		ConcurrentReads   int       `json:"concurrent_reads"`
		ReadTimeoutS      int       `json:"read_timeout_s"`
	} `json:"log"`
	Explain struct {
		CauseKinds    []string `json:"cause_kinds"`
		Confidences   []string `json:"confidences"`
		TitleMaxChars int      `json:"title_max_chars"`
		TailLines     int      `json:"tail_lines"`
	} `json:"explain"`
	Restart struct {
		ReasonMaxBytes         int `json:"reason_max_bytes"`
		IdempotencyKeyMaxBytes int `json:"idempotency_key_max_bytes"`
		IdempotencyKeyTTLS     int `json:"idempotency_key_ttl_s"`
	} `json:"restart"`
	BotTokens struct {
		Scopes        []string  `json:"scopes"`
		Statuses      []string  `json:"statuses"`
		ExpiresInDays MetaRange `json:"expires_in_days"`
		PerUser       int       `json:"per_user"`
		NameMaxChars  int       `json:"name_max_chars"`
		ReposMax      int       `json:"repos_max"`
		Limit         MetaRange `json:"limit"`
		CallsLimit    MetaRange `json:"calls_limit"`
	} `json:"bot_tokens"`
	Errors struct {
		Codes []struct {
			Code       string `json:"code"`
			HTTPStatus int    `json:"http_status"`
			Retryable  bool   `json:"retryable"`
		} `json:"codes"`
	} `json:"errors"`
}

// MetaStatus is a status and its class.
type MetaStatus struct {
	Name   string `json:"name"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed"`
}

// MetaRange is the default and the bounds of a parameter.
type MetaRange struct {
	Default int `json:"default"`
	Min     int `json:"min"`
	Max     int `json:"max"`
}

// Meta tells what to expect of API v2.
func (c *client) Meta() (*Meta, error) {
	out := new(Meta)
	return out, c.get(fmt.Sprintf(pathMeta, c.addr), out)
}

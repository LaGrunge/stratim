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

package model

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
)

// DaySeconds is a day, in seconds.
const DaySeconds = 24 * 60 * 60

// StatsDayOf is the UTC day of a time, in unix seconds: its first second.
func StatsDayOf(unix int64) int64 { return unix - unix%DaySeconds }

// StatsPipeline is a pipeline that ended whole, counted in the statistics:
// its row is written with what it adds to the StatsDay rows, in one
// transaction, so that it is counted once. It outlives its pipeline: the time
// was spent. No old rows are deleted, on purpose: 10 repos with 100 pipelines a
// day each write some 336 MB a year, days and all.
type StatsPipeline struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// Day is the UTC day it was created, unix seconds.
	Day         int64        `xorm:"pk 'day'"`
	PipelineID  int64        `xorm:"pk 'pipeline_id'"`
	Number      int64        `xorm:"'number'"`
	Event       WebhookEvent `xorm:"VARCHAR(50) 'event'"`
	PullRequest string       `xorm:"VARCHAR(50) 'pull_request'"`
	Author      string       `xorm:"VARCHAR(255) 'author'"`
	Title       string       `xorm:"VARCHAR(255) 'title'"`
	// AgentS sums how long its own workflows ran on agents, in seconds; not
	// those it took over, which count in the pipeline they ran in.
	AgentS int64 `xorm:"'agent_s'"`
	// Superseded: a newer pipeline canceled it.
	Superseded bool `xorm:"'superseded'"`
	// VerdictS is how long after it was created, or approved, a push or pull
	// request had its outcome, in seconds; StatsNoVerdict for a pipeline
	// that gave none of its own: canceled, a restart, or nothing ran.
	VerdictS int64 `xorm:"'verdict_s'"`
	// Trunk: a push to the default branch that had its outcome, Red if it did
	// not pass; a restart is none, and changes neither.
	Trunk bool `xorm:"'trunk'"`
	Red   bool `xorm:"'red'"`
	// Finished is when it ended, unix seconds.
	Finished int64 `xorm:"'finished'"`
}

// StatsStatuses are the statuses of a pipeline that ended and is counted: not
// one declined, which never ran.
var StatsStatuses = []StatusValue{
	StatusSuccess, StatusFailure, StatusTimeout, StatusError, StatusKilled, StatusCanceled, StatusSkipped,
}

// StatsNoVerdict is the VerdictS of a pipeline without a verdict.
const StatsNoVerdict = -1

// TableName return database table name for xorm.
func (StatsPipeline) TableName() string {
	return "stats_pipelines"
}

const (
	// StatsHistory names the Backfill that counts the pipelines of the
	// StatsHistoryDays before the first start.
	StatsHistory     = "stats-history"
	StatsHistoryDays = 28
)

// StatsPull sums the pipelines of a pull request.
type StatsPull struct {
	RepoID      int64  `xorm:"'repo_id'"`
	PullRequest string `xorm:"'pull_request'"`
	Runs        int64  `xorm:"'runs'"`
	AgentS      int64  `xorm:"'agent_s'"`
	SupersededS int64  `xorm:"'superseded_s'"`
	// Day and PipelineID are those of its newest pipeline, whose Title and
	// Author it has.
	Day        int64  `xorm:"'day'"`
	PipelineID int64  `xorm:"'pipeline_id'"`
	Title      string `xorm:"-"`
	Author     string `xorm:"-"`
}

// StatsDay sums what ran in a repo on a day: the pipelines of an event, a
// workflow, or a step of one, on an architecture, by its scope.
type StatsDay struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	// Scope is StatsEvents for a row of an event, StatsWorkflows of a
	// workflow, StatsSteps of the workflow for one of a step: each is read
	// without the others.
	Scope string `xorm:"pk VARCHAR(32) 'scope'"`
	// Day is the UTC day the pipelines were created, unix seconds.
	Day int64 `xorm:"pk 'day'"`
	// KeyHash is the hash of the names below: unique byte for byte on every
	// store, unlike the names.
	KeyHash  string       `xorm:"pk VARCHAR(32) 'key_hash'"`
	Workflow string       `xorm:"TEXT 'workflow'"`
	Step     string       `xorm:"TEXT 'step'"`
	Event    WebhookEvent `xorm:"VARCHAR(50) 'event'"`
	Arch     string       `xorm:"VARCHAR(100) 'arch'"`
	// Runs are those that ran, however they ended; AgentS sums how long.
	// SupersededRuns and SupersededS are the part of superseded pipelines.
	Runs           int64 `xorm:"'runs'"`
	SupersededRuns int64 `xorm:"'superseded_runs'"`
	AgentS         int64 `xorm:"'agent_s'"`
	SupersededS    int64 `xorm:"'superseded_s'"`
	// Durations is the Histogram, encoded, of the runs that passed or
	// failed: not of those stopped before their end. Of an event, it is of
	// the VerdictS of its pipelines.
	Durations []byte `xorm:"BLOB 'durations'"`
}

// TableName return database table name for xorm.
func (StatsDay) TableName() string {
	return "stats_days"
}

const (
	// StatsWorkflows is the Scope of the rows of workflows.
	StatsWorkflows = "workflows"
	// StatsEvents is the Scope of the rows of events.
	StatsEvents = "events"
)

// StatsSteps is the Scope of the rows of the steps of a workflow.
func StatsSteps(workflow string) string { return statsHash(workflow) }

// SetKey sets the KeyHash of the row by its names.
func (d *StatsDay) SetKey() {
	d.KeyHash = statsHash(d.Workflow, d.Step, string(d.Event), d.Arch)
}

// Add adds what the other row of the same key sums.
func (d *StatsDay) Add(o *StatsDay) {
	d.Runs += o.Runs
	d.SupersededRuns += o.SupersededRuns
	d.AgentS += o.AgentS
	d.SupersededS += o.SupersededS
	h := Histogram{}
	h.AddEncoded(d.Durations)
	h.AddEncoded(o.Durations)
	d.Durations = h.Encode()
}

func statsHash(names ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(names, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// Histogram counts durations by buckets histogramStep apart, so that those
// of days can be summed: a quantile of it is within 1 % of the exact one, or
// within a second. It is the count of each
// bucket, up to the last one with any.
type Histogram []int64

const (
	histogramStep = 1.02
	maxBucket     = 4096 // above that of any duration
)

var histogramLog = math.Log(histogramStep)

// Observe counts a duration, in seconds.
func (h *Histogram) Observe(seconds int64) {
	bucket := 0 // no time at all
	if seconds > 0 {
		bucket = 1 + int(math.Round(math.Log(float64(seconds))/histogramLog))
	}
	h.add(bucket, 1)
}

func (h *Histogram) add(bucket int, count int64) {
	if missing := bucket + 1 - len(*h); missing > 0 {
		*h = append(*h, make([]int64, missing)...)
	}
	(*h)[bucket] += count
}

// Count is how many durations it counts.
func (h Histogram) Count() int64 {
	var n int64
	for _, count := range h {
		n += count
	}
	return n
}

// Quantile is the duration, in seconds, that the part q of those counted do
// not exceed, the nearest one counted; false when it counts none.
func (h Histogram) Quantile(q float64) (int64, bool) {
	rank := max(int64(math.Ceil(q*float64(h.Count()))), 1)
	for bucket, count := range h {
		if rank -= count; rank <= 0 {
			if bucket == 0 {
				return 0, true
			}
			return int64(math.Round(math.Pow(histogramStep, float64(bucket-1)))), true
		}
	}
	return 0, false
}

// Encode is the histogram as stored: for each bucket with any, in order, how
// far it is from the one before and its count, as uvarints.
func (h Histogram) Encode() []byte {
	var data []byte
	before := 0
	for bucket, count := range h {
		if count == 0 {
			continue
		}
		data = binary.AppendUvarint(data, uint64(bucket-before))
		data = binary.AppendUvarint(data, uint64(count))
		before = bucket
	}
	return data
}

// AddEncoded adds the durations counted by an encoded histogram.
func (h *Histogram) AddEncoded(data []byte) {
	bucket := 0
	for len(data) > 0 {
		gap, n := binary.Uvarint(data)
		if n <= 0 || gap > maxBucket {
			return
		}
		count, m := binary.Uvarint(data[n:])
		if bucket += int(gap); m <= 0 || bucket > maxBucket {
			return
		}
		data = data[n+m:]
		h.add(bucket, int64(count))
	}
}

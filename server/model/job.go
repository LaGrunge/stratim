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

// JobState is where a background job is.
type JobState string

const (
	// JobPending waits for its turn, RunAt.
	JobPending JobState = "pending"
	// JobRunning is run by a server until RunAt, its lease; a server that
	// stopped meanwhile leaves it to the next to take again.
	JobRunning JobState = "running"
	// JobFailed was given up: Error tells why. Kept for a while to be seen,
	// then purged. A job done is deleted at once.
	JobFailed JobState = "failed"
)

// Job is work the server must not lose: kept in the store before it is
// done, so that it survives a restart, and run by one server at a time.
// Kind and Key are unique: the same work queued twice is queued once.
type Job struct {
	ID   int64  `xorm:"pk autoincr 'id'"`
	Kind string `xorm:"UNIQUE(job_key) VARCHAR(50) 'kind'"`
	// Key tells the work apart within its kind, its idempotency key.
	Key string `xorm:"UNIQUE(job_key) VARCHAR(190) 'job_key'"`
	// Payload is what its handler is given, JSON.
	Payload []byte   `xorm:"BLOB 'payload'"`
	State   JobState `xorm:"VARCHAR(10) INDEX(job_due) 'state'"`
	// RunAt is when (unix milliseconds) a pending job is run, or when the
	// lease of one running expires.
	RunAt int64 `xorm:"INDEX(job_due) 'run_at'"`
	// Attempts counts the runs taken, the one running among them: the
	// fencing token of a run, whose writes hold only while it is the same.
	Attempts int `xorm:"'attempts'"`
	// Error is why the last run failed.
	Error string `xorm:"TEXT 'error'"`
	// Created and Updated are unix milliseconds.
	Created int64 `xorm:"'created'"`
	Updated int64 `xorm:"INDEX 'updated'"`
}

// TableName return database table name for xorm.
func (Job) TableName() string {
	return "jobs"
}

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
	"encoding/hex"
)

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
	ID int64 `xorm:"pk autoincr 'id'"`
	// Kind names the handler of the job: lower case letters, digits, '.',
	// '_' and '-', as the collations of all stores compare alike.
	Kind string `xorm:"UNIQUE(job_key) VARCHAR(50) 'kind'"`
	// KeyHash is JobKeyHash of Key: unique, unlike Key, byte for byte on
	// every store and of any length.
	KeyHash string `xorm:"UNIQUE(job_key) VARCHAR(64) 'key_hash'"`
	// Key tells the work apart within its kind, its idempotency key.
	Key string `xorm:"TEXT 'job_key'"`
	// Payload is what its handler is given, JSON.
	Payload []byte   `xorm:"BLOB 'payload'"`
	State   JobState `xorm:"VARCHAR(10) INDEX(job_due) 'state'"`
	// RunAt is when (unix milliseconds) a pending job is run, or when the
	// lease of one running expires.
	RunAt int64 `xorm:"INDEX(job_due) 'run_at'"`
	// Attempts counts the runs taken, the one running among them: the
	// fencing token of a run, whose writes hold only while it is the same.
	// It only grows, also when a failed job is queued again.
	Attempts int `xorm:"'attempts'"`
	// Failures counts the runs that failed since it was queued: the
	// handler's errors and the leases that expired. A run the stopping
	// server put back is not one. A job is given up when they reach its
	// kind's MaxAttempts.
	Failures int `xorm:"NOT NULL DEFAULT 0 'failures'"`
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

// JobKeyHash is the hex SHA-256 of a job's key, what its uniqueness is
// kept on.
func JobKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

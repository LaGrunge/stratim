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

import "time"

// LogObjectState is where the object of a log is in its life: it only goes
// forward.
type LogObjectState string

const (
	// LogObjectPending: its key was given out, the object may be being written.
	LogObjectPending LogObjectState = "pending"
	// LogObjectSealed: the object is there whole, and the log is read from it.
	LogObjectSealed LogObjectState = "sealed"
	// LogObjectLeft: the log was not sealed and stays in the log store. Nothing was
	// written to the key; the row tells how long it is kept.
	LogObjectLeft LogObjectState = "left"
	// LogObjectDead: the log was deleted, or another object has it. Nothing
	// reads the object any more, it is to be deleted, and the row after it.
	LogObjectDead LogObjectState = "dead"
)

// LogObject is the log of an attempt of a step as an object of the store of
// blobs, in the format of logchunk. An attempt has one that is sealed at most.
type LogObject struct {
	ID int64 `xorm:"pk autoincr 'id'"`
	// StepID and Attempt, from 1, are what it is the log of.
	StepID     int64 `xorm:"NOT NULL INDEX(log_object_step) 'step_id'"`
	Attempt    int   `xorm:"NOT NULL INDEX(log_object_step) 'attempt'"`
	RepoID     int64 `xorm:"NOT NULL 'repo_id'"`
	PipelineID int64 `xorm:"NOT NULL INDEX 'pipeline_id'"`
	// Key is a random one, never used again. StoreID is the store it is in,
	// see blob.ID.
	Key     string         `xorm:"NOT NULL VARCHAR(100) UNIQUE 'blob_key'"`
	StoreID string         `xorm:"NOT NULL VARCHAR(64) 'store_id'"`
	State   LogObjectState `xorm:"NOT NULL VARCHAR(10) INDEX(log_object_step) INDEX(log_object_week) INDEX(log_object_state) INDEX(log_object_ended) 'state'"`
	// Created is when the key was given out, in unix seconds.
	Created int64 `xorm:"NOT NULL INDEX(log_object_state) 'created'"`
	// Ended is when the step ended, in unix seconds, or when it was sealed or let go if
	// that is not known: the log is kept from then on.
	Ended int64 `xorm:"NOT NULL DEFAULT 0 INDEX(log_object_ended) 'ended'"`

	// What follows is told as it is sealed.

	// Week is the LogWeek of then.
	Week int `xorm:"NOT NULL DEFAULT 0 INDEX(log_object_week) 'week'"`
	// Failed tells that the step had failed.
	Failed bool `xorm:"NOT NULL DEFAULT false 'failed'"`
	// Size is that of the object, RawSize that of the text in it, with a \n
	// after each line.
	Size    int64 `xorm:"NOT NULL DEFAULT 0 'size'"`
	RawSize int64 `xorm:"NOT NULL DEFAULT 0 'raw_size'"`
	// LineCount are the lines in it, LastLine is the number of the last one and
	// LastTime its time, in seconds since the step started.
	LineCount int   `xorm:"NOT NULL DEFAULT 0 'line_count'"`
	LastLine  int   `xorm:"NOT NULL DEFAULT -1 'last_line'"`
	LastTime  int64 `xorm:"NOT NULL DEFAULT 0 'last_time'"`
	// Catalog tells where in the object its lines are, see logchunk.Summary.
	Catalog []byte `xorm:"LONGBLOB 'catalog'"`
}

// TableName return database table name for xorm.
func (LogObject) TableName() string { return "log_objects" }

// LogStep is what of a step tells whether its logs are to be sealed.
type LogStep struct {
	ID         int64       `xorm:"'id'"`
	PipelineID int64       `xorm:"'pipeline_id'"`
	State      StatusValue `xorm:"'state'"`
	Attempt    int         `xorm:"'attempt'"`
	Finished   int64       `xorm:"'finished'"`
	LogDeleted bool        `xorm:"'log_deleted'"`
	// What follows is of its pipeline. Created and Updated are by the clock of the
	// server, Finished of the step is by that of its agent.
	PipelineStatus  StatusValue `xorm:"'pipeline_status'"`
	PipelineCreated int64       `xorm:"'pipeline_created'"`
	PipelineUpdated int64       `xorm:"'pipeline_updated'"`
}

// LogWeek is the ISO week of the time in UTC, as 202652.
func LogWeek(t time.Time) int {
	year, week := t.UTC().ISOWeek()
	return year*100 + week
}

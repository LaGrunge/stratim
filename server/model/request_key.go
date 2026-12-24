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

// RequestKey is the request with an Idempotency-Key that made a pipeline. It is
// stored with the pipeline, at once: sent again, whatever came between, the request
// finds what it made.
type RequestKey struct {
	// Hash tells the key and who sent it.
	Hash string `xorm:"pk VARCHAR(64) 'hash'"`
	// Fingerprint is the hash of what was asked for.
	Fingerprint string `xorm:"VARCHAR(64) NOT NULL 'fingerprint'"`
	PipelineID  int64  `xorm:"NOT NULL INDEX 'pipeline_id'"`
	Created     int64  `xorm:"NOT NULL INDEX 'created'"`
}

// TableName returns the database table name for xorm.
func (RequestKey) TableName() string {
	return "request_keys"
}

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

// PipelineNumber is the last number a pipeline of the repo was given: none is given
// twice. It is not a column of the repo, whose row is locked for as long as its runs are
// counted.
type PipelineNumber struct {
	RepoID int64 `xorm:"pk 'repo_id'"`
	Last   int64 `xorm:"NOT NULL 'last_number'"`
}

// TableName return database table name for xorm.
func (PipelineNumber) TableName() string {
	return "pipeline_numbers"
}

// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package model

// StepGroups are the groups of the lines of the log of a step that ended.
type StepGroups struct {
	StepID     int64 `xorm:"pk 'step_id'"`
	PipelineID int64 `xorm:"INDEX 'pipeline_id'"`
	// LineCount is how many lines the log had then: some may come after the step ended.
	LineCount int `xorm:"NOT NULL DEFAULT 0 'line_count'"`
	// Lines are the groups as loggroup.Table encodes them: they have text of the log.
	Lines []byte `xorm:"LONGBLOB 'line_groups'"`
}

// TableName return database table name for xorm.
func (StepGroups) TableName() string {
	return "step_groups"
}

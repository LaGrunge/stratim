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

// Backfill is how far a background job is that goes once over the pipelines
// from before the server kept something of each, from the newest to the
// oldest.
type Backfill struct {
	// Since is the first day it goes over, unix seconds; 0 until it began.
	Since int64 `json:"since"`
	// Before is the id of the last pipeline done: those below are not yet.
	Before int64 `json:"before"`
	// Whole is the first day of which every pipeline is done; 0 until it
	// began.
	Whole int64 `json:"whole"`
	Done  bool  `json:"done"`
}

// MaxReportDays are the most days a report of what is kept by days is of.
const MaxReportDays = 84

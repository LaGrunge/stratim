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

// RestartClaim is what a pipeline that restarts workflows is stored with, and takes of
// those that ran them.
type RestartClaim struct {
	// Configs are those it runs with, stored.
	Configs []*Config
	// Superseded are the workflows it restarts, by id with the superseded_by each was
	// read with.
	Superseded map[int64]int64
	// Clock tells the time, time.Now if nil. What expired once the files are held may
	// be deleted in part.
	Clock func() time.Time
	// Outputs are those its steps start with, by id: their files are kept until
	// KeepUntil at least.
	Outputs   []int64
	KeepUntil int64
}

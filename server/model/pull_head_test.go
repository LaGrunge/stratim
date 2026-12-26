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
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFoldHeadFailing: since when the head fails is kept while it is the same, and
// by the restart of a part of it.
func TestFoldHeadFailing(t *testing.T) {
	head := func(id int64, status StatusValue) *Pipeline { return &Pipeline{ID: id, Status: status, Created: 5} }
	part := head(8, StatusRunning)
	part.PartialRestart = true
	for name, tt := range map[string]struct {
		head *Pipeline
		want int64
		is   bool
	}{
		"the same":             {head(7, StatusRunning), 50, false},
		"it ended":             {head(7, StatusFailure), 50, true},
		"restarted in part":    {part, 50, true},
		"another run":          {head(8, StatusRunning), 0, true},
		"pushed, none ran yet": {nil, 0, true},
	} {
		row := new(Pull)
		row.FoldHead(head(7, StatusRunning), 1)
		row.HeadFailingAt = 50
		assert.Equal(t, tt.is, row.FoldHead(tt.head, 1), name)
		assert.Equal(t, tt.want, row.HeadFailingAt, name)
	}
}

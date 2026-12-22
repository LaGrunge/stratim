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

package view

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// The cause of most flakes is first, of as many the one seen last.
func TestGroupCauses(t *testing.T) {
	flakes := make([]*model.FlakeFailure, 0, 7)
	causes := make(Causes)
	for i, title := range []string{"new 1", "often 1", "", "old 1", "often 2", "new 2", "often 3"} {
		id := int64(10 - i)
		flakes = append(flakes, &model.FlakeFailure{StepID: id})
		if title != "" {
			causes[id] = &model.StepCause{Kind: "k", Title: title}
		}
	}
	groups, without := groupCauses(flakes, causes)
	assert.Equal(t, int64(1), without)
	assert.Equal(t, []causeGroup{{"k: often #", 3, flakes[1]}, {"k: new #", 2, flakes[0]}, {"k: old #", 1, flakes[3]}}, groups)

	groups, without = groupCauses(flakes, nil)
	assert.Empty(t, groups)
	assert.Equal(t, int64(7), without)
}

func TestRankFlaky(t *testing.T) {
	at := func(finished ...int64) (flakes []*model.FlakeFailure) {
		for _, f := range finished {
			flakes = append(flakes, &model.FlakeFailure{Finished: f})
		}
		return flakes
	}
	assert.Equal(t, []int64{4, 2, 1, 3, 5}, rankFlaky(map[int64][]*model.FlakeFailure{1: at(7), 2: at(9, 1), 3: at(7), 4: at(3, 2, 1), 5: at(2)}))

	steps := []FlakyStep{{ID: 1, Flakes: 3, Runs: 50}, {ID: 2, Flakes: 2, Runs: 90}, {ID: 3, Flakes: 2, Runs: 10}, {ID: 4, Flakes: 2, Runs: 10}}
	rankSteps(steps)
	ids := make([]int64, 0, 4)
	for _, s := range steps {
		ids = append(ids, s.ID)
	}
	assert.Equal(t, []int64{1, 3, 4, 2}, ids)

	assert.Equal(t, []FailedStep{{ID: 4, Real: 5}, {ID: 2, Real: 1, UnknownFailures: 9}, {ID: 1, Real: 1}, {ID: 3, Real: 1}}, neverFlaked(map[int64]*FailedStep{
		1: {ID: 1, Real: 1}, 2: {ID: 2, Real: 1, UnknownFailures: 9}, 3: {ID: 3, Real: 1}, 4: {ID: 4, Real: 5}, 5: {ID: 5, Real: 99},
	}, map[int64][]*model.FlakeFailure{5: at(1)}))
}

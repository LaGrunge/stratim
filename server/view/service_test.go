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
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func pipelinesOf(ids ...int64) []*model.Pipeline {
	out := make([]*model.Pipeline, 0, len(ids))
	for _, id := range ids {
		out = append(out, &model.Pipeline{ID: id})
	}
	return out
}

func idsOf(ps []*model.Pipeline) []int64 {
	out := make([]int64, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

func TestNewestOf(t *testing.T) {
	assert.Equal(t, []int64{9, 8, 5, 4, 2}, idsOf(newestOf(pipelinesOf(9, 5, 2), pipelinesOf(8, 4), 10)))
	assert.Equal(t, []int64{9, 8, 5}, idsOf(newestOf(pipelinesOf(9, 5, 2), pipelinesOf(8, 4), 3)), "limited")
	assert.Equal(t, []int64{8, 4}, idsOf(newestOf(nil, pipelinesOf(8, 4), 3)))
	assert.Equal(t, []int64{9}, idsOf(newestOf(pipelinesOf(9), nil, 3)))
	assert.Empty(t, newestOf(nil, nil, 3))
}

func TestPipelineQueryRepos(t *testing.T) {
	assert.Equal(t, []string{"a/b"}, PipelineQuery{Repo: "a/b"}.repos())
	assert.Equal(t, []string{"a/b", "1", "c/d"}, PipelineQuery{Repo: "a/b", Repos: []string{"1", "", "a/b", "c/d", "1"}}.repos())
	assert.Empty(t, PipelineQuery{}.repos())
}

func TestPipelineQueryFind(t *testing.T) {
	find, err := PipelineQuery{Events: []string{"push", "cron", "push"}, Author: "alice", Number: "12"}.find()
	require.NoError(t, err)
	assert.Equal(t, []model.WebhookEvent{model.EventPush, model.EventCron}, find.Events)
	assert.Equal(t, "alice", find.Author)
	assert.Equal(t, int64(12), find.Number)

	for _, q := range []PipelineQuery{
		{Events: []string{"pushed"}},
		{Events: []string{"PUSH"}},
		{Number: "0"},
		{Number: "012"},
		{Number: "x"},
		{Number: "99999999999999999999"},
	} {
		_, err := q.find()
		assert.Error(t, err, "%+v", q)
	}
}

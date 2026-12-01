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
	"errors"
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
	assert.Equal(t, []string{"a/b"}, PipelineQuery{Repos: []string{"a/b"}}.repos())
	assert.Equal(t, []string{"a/b", "1", "c/d"}, PipelineQuery{Repos: []string{"a/b", "1", "", "a/b", "c/d", "1"}}.repos())
	assert.Empty(t, PipelineQuery{}.repos())
	assert.Empty(t, PipelineQuery{Repos: []string{""}}.repos())
}

func TestResolveRepos(t *testing.T) {
	byRef := map[string]*model.Repo{"1": {ID: 1}, "a/b": {ID: 1}, "c/d": {ID: 2}, "e/f": {ID: 3}}
	find := func(ref string) (*model.Repo, error) {
		if repo, ok := byRef[ref]; ok {
			return repo, nil
		}
		return nil, ErrNotFound
	}

	repos, order, err := resolveRepos([]string{"c/d", "1", "a/b", "e/f"}, find)
	require.NoError(t, err)
	assert.Equal(t, []int64{2, 1, 3}, order, "in the order first given, an id and its name once")
	assert.Len(t, repos, 3)

	_, _, err = resolveRepos([]string{"x/y"}, find)
	assert.ErrorIs(t, err, ErrNotFound, "one repo: the plain not found")

	_, _, err = resolveRepos([]string{"a/b", "x/y"}, find)
	var e *Error
	require.ErrorAs(t, err, &e, "several: told by the ref")
	assert.Equal(t, NotFound, e.Kind)
	assert.Equal(t, "repo", e.Param)
	assert.Contains(t, e.Msg, "x/y")

	boom := errors.New("boom")
	_, _, err = resolveRepos([]string{"a/b", "c/d"}, func(string) (*model.Repo, error) { return nil, boom })
	assert.ErrorIs(t, err, boom, "other errors as they are")
}

func TestNewestAcross(t *testing.T) {
	of := map[int64][]*model.Pipeline{1: pipelinesOf(10, 7, 3), 2: pipelinesOf(9, 8, 1), 3: pipelinesOf(12, 2)}
	read := func(repoID int64) ([]*model.Pipeline, error) { return of[repoID], nil }

	got, err := newestAcross([]int64{1, 2, 3}, 100, read)
	require.NoError(t, err)
	assert.Equal(t, []int64{12, 10, 9, 8, 7, 3, 2, 1}, idsOf(got), "newest first across the repos")

	got, err = newestAcross([]int64{1, 2, 3}, 4, read)
	require.NoError(t, err)
	assert.Equal(t, []int64{12, 10, 9, 8}, idsOf(got), "limited")

	got, err = newestAcross(nil, 4, read)
	require.NoError(t, err)
	assert.Empty(t, got)

	boom := errors.New("boom")
	_, err = newestAcross([]int64{1, 2}, 4, func(id int64) ([]*model.Pipeline, error) {
		if id == 2 {
			return nil, boom
		}
		return of[id], nil
	})
	assert.ErrorIs(t, err, boom)
}

func TestPipelineQueryFind(t *testing.T) {
	find, err := PipelineQuery{Events: []string{"push", "cron", "push"}, Author: "alice", Number: "12"}.find()
	require.NoError(t, err)
	assert.Equal(t, []model.WebhookEvent{model.EventPush, model.EventCron}, find.Events)
	assert.Equal(t, "alice", find.Author)
	assert.Equal(t, int64(12), find.Number)

	find, err = PipelineQuery{Number: "9223372036854775807"}.find()
	require.NoError(t, err, "the greatest int64")
	assert.Equal(t, int64(9223372036854775807), find.Number)

	for _, q := range []PipelineQuery{
		{Events: []string{"pushed"}},
		{Events: []string{"PUSH"}},
		{Number: "0"},
		{Number: "012"},
		{Number: "x"},
		{Number: "99999999999999999999"},
		{Number: "9223372036854775808"},
	} {
		_, err := q.find()
		assert.Error(t, err, "%+v", q)
	}
}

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

package datastore

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (env *outputEnv) logObject(key string, attempt int) *model.LogObject {
	env.t.Helper()
	o := &model.LogObject{
		StepID: env.step.ID, Attempt: attempt, RepoID: 1, PipelineID: env.step.PipelineID, Key: key, StoreID: "s", Created: 1000, Ended: 1000,
	}
	require.NoError(env.t, env.LogObjectCreate(env.t.Context(), o))
	require.NotZero(env.t, o.ID)
	return o
}

func (env *outputEnv) seal(o *model.LogObject, last int) bool {
	env.t.Helper()
	o.Week, o.Failed, o.Size, o.RawSize, o.LineCount, o.LastLine, o.LastTime = 202652, true, 10, 100, last+1, last, 7
	o.Catalog = []byte{0, 0xff, byte(last)}
	sealed, err := env.LogObjectSeal(env.t.Context(), o, env.sealedNow(o.Attempt))
	require.NoError(env.t, err)
	return sealed
}

// sealedNow is the ID of the object the log is read from, 0 of none.
func (env *outputEnv) sealedNow(attempt int) int64 {
	if now := env.logOf(attempt); now != nil {
		return now.ID
	}
	return 0
}

func (env *outputEnv) logState(o *model.LogObject) model.LogObjectState {
	env.t.Helper()
	row := new(model.LogObject)
	found, err := env.engine.ID(o.ID).Get(row)
	require.NoError(env.t, err)
	require.True(env.t, found, "the row of an object is there until the object is deleted")
	if row.State == model.LogObjectDead {
		assert.Empty(env.t, row.Catalog)
	}
	return row.State
}

func (env *outputEnv) logOf(attempt int) *model.LogObject {
	env.t.Helper()
	o, err := env.LogObjectFind(env.t.Context(), env.step.ID, attempt, true)
	require.NoError(env.t, err)
	return o
}

func TestLogObjectIsFoundOnceSealed(t *testing.T) {
	env := newOutputEnv(t)
	assert.Nil(t, env.logOf(1))
	first := env.logObject("logs/a", 1)
	assert.Nil(t, env.logOf(1), "it is being written")

	require.True(t, env.seal(first, 9))
	assert.Equal(t, first, env.logOf(1))
	assert.Equal(t, first, env.logOf(0), "a step of before there were attempts")
	assert.Nil(t, env.logOf(2))
	without, err := env.LogObjectFind(t.Context(), env.step.ID, 1, false)
	require.NoError(t, err)
	assert.Nil(t, without.Catalog)
	assert.Equal(t, 9, without.LastLine)

	require.True(t, env.seal(first, 9), "told again, as after an answer that was lost")

	// one with more lines takes its place, one with fewer does not
	second := env.logObject("logs/b", 1)
	require.True(t, env.seal(second, 12))
	assert.Equal(t, model.LogObjectDead, env.logState(first))
	assert.Equal(t, second.ID, env.logOf(1).ID)
	late := env.logObject("logs/c", 1)
	require.False(t, env.seal(late, 11))
	assert.Equal(t, model.LogObjectDead, env.logState(late))
	assert.Equal(t, second.ID, env.logOf(1).ID)
	require.False(t, env.seal(first, 100), "a dead one stays so")
	same := env.logObject("logs/same", 1)
	require.False(t, env.seal(same, 12), "it has nothing that is new")
	tail := env.logObject("logs/tail", 1)
	tail.LastLine, tail.LineCount = 20, 8
	sealed, err := env.LogObjectSeal(t.Context(), tail, second.ID)
	require.NoError(t, err)
	require.False(t, sealed, "it does not have all the lines there were")
	assert.Equal(t, second.ID, env.logOf(1).ID)
	for i, from := range []int64{0, first.ID, second.ID + 100} {
		unknown := env.logObject(fmt.Sprint("logs/unknown", i), 1)
		unknown.LastLine, unknown.LineCount = 50, 51
		sealed, err := env.LogObjectSeal(t.Context(), unknown, from)
		require.NoError(t, err)
		require.False(t, sealed, "it was read when the log was in another one")
		assert.Equal(t, model.LogObjectDead, env.logState(unknown))
	}

	other := env.logObject("logs/d", 2)
	require.True(t, env.seal(other, 0))
	assert.Equal(t, second.ID, env.logOf(1).ID, "each attempt has its own")
	assert.Equal(t, other.ID, env.logOf(2).ID)
}

func TestLogObjectOfNoAttemptIsOfTheFirst(t *testing.T) {
	env := newOutputEnv(t)
	o := env.logObject("logs/a", 0)
	o.Attempt = 0
	require.True(t, env.seal(o, 5))
	for _, attempt := range []int{0, 1} {
		require.NotNil(t, env.logOf(attempt))
		assert.Equal(t, 1, env.logOf(attempt).Attempt)
	}
	require.NoError(t, env.LogObjectsDelete(t.Context(), env.step.ID, 0))
	assert.Nil(t, env.logOf(1))
}

func TestLogObjectKeyIsUsedOnce(t *testing.T) {
	env := newOutputEnv(t)
	env.logObject("logs/a", 1)
	_, err := env.engine.Insert(&model.LogObject{StepID: 5, Attempt: 1, Key: "logs/a", State: model.LogObjectPending})
	require.Error(t, err)
}

func TestLogObjectCatalogLargerThanABlob(t *testing.T) {
	env := newOutputEnv(t)
	o := env.logObject("logs/a", 1)
	o.Catalog = make([]byte, 300<<10)
	for i := range o.Catalog {
		o.Catalog[i] = byte(i * i >> 3)
	}
	sealed, err := env.LogObjectSeal(t.Context(), o, 0)
	require.NoError(t, err)
	require.True(t, sealed)
	assert.Equal(t, o.Catalog, env.logOf(1).Catalog)
}

func TestLogObjectsOfADeletedLog(t *testing.T) {
	env := newOutputEnv(t)
	sealed, pending, other := env.logObject("logs/a", 1), env.logObject("logs/b", 1), env.logObject("logs/c", 2)
	require.True(t, env.seal(sealed, 5))
	require.True(t, env.seal(other, 5))

	require.NoError(t, env.LogObjectsDelete(t.Context(), env.step.ID, 1))
	assert.Equal(t, model.LogObjectDead, env.logState(sealed))
	assert.Nil(t, env.logOf(1))
	assert.NotNil(t, env.logOf(2), "the log of another attempt")
	require.False(t, env.seal(pending, 9), "what was being written does not bring it back")
	assert.Nil(t, env.logOf(1))

	// the step is told of as without a log before that: none is begun after
	begun := env.logObject("logs/d", 2)
	require.NoError(t, env.StepLogForget(t.Context(), env.step))
	require.False(t, env.seal(begun, 9))
	require.ErrorIs(t, env.LogObjectCreate(t.Context(), &model.LogObject{StepID: env.step.ID, Attempt: 1, Key: "logs/e"}), types.ErrLogDeleted)
	require.ErrorIs(t, env.LogObjectCreate(t.Context(), &model.LogObject{StepID: 999, Attempt: 1, Key: "logs/e"}), types.ErrRecordNotExist)
	require.NoError(t, env.LogObjectsDelete(t.Context(), 999, 1))
}

func TestLogObjectsOfADeletedPipeline(t *testing.T) {
	env := newOutputEnv(t)
	sealed, pending := env.logObject("logs/a", 1), env.logObject("logs/b", 2)
	require.True(t, env.seal(sealed, 5))
	kept := &model.LogObject{StepID: 77, Attempt: 1, PipelineID: env.step.PipelineID + 1, Key: "logs/c", State: model.LogObjectSealed}
	_, err := env.engine.Insert(kept)
	require.NoError(t, err)

	require.NoError(t, env.DeletePipeline(&model.Pipeline{ID: env.step.PipelineID}))
	assert.Equal(t, model.LogObjectDead, env.logState(sealed))
	assert.Equal(t, model.LogObjectDead, env.logState(pending))
	assert.Equal(t, model.LogObjectSealed, env.logState(kept))
	require.False(t, env.seal(pending, 9))
}

// Of objects of one log sealed at once, one stays: that with the last line.
func TestLogObjectsSealedAtOnce(t *testing.T) {
	s := statsServers(t, new(model.Step), new(model.LogObject))
	step := &model.Step{PipelineID: 1, PID: 2, UUID: "u"}
	_, err := s[0].engine.Insert(step)
	require.NoError(t, err)
	for round := range 5 {
		var group errgroup.Group
		for i := range 8 {
			group.Go(func() error {
				server := s[i%2]
				for try := 0; ; try++ {
					before, err := server.LogObjectFind(t.Context(), step.ID, 1, false)
					if err != nil || before != nil && before.LastLine >= round*10+i {
						return err
					}
					from := int64(0)
					if before != nil {
						from = before.ID
					}
					o := &model.LogObject{StepID: step.ID, Attempt: 1, PipelineID: 1, Key: fmt.Sprint("logs/", round, i, "-", try)}
					if err := server.LogObjectCreate(t.Context(), o); err != nil {
						return err
					}
					o.LastLine, o.LineCount = round*10+i, round*10+i+1
					if sealed, err := server.LogObjectSeal(t.Context(), o, from); err != nil || sealed {
						return err
					}
				}
			})
		}
		require.NoError(t, group.Wait())
		var sealed []*model.LogObject
		require.NoError(t, s[0].engine.Where("state = 'sealed'").Find(&sealed))
		require.Len(t, sealed, 1)
		assert.Equal(t, round*10+7, sealed[0].LastLine)
		pending, err := s[0].engine.Where("state = 'pending'").Count(new(model.LogObject))
		require.NoError(t, err)
		assert.Zero(t, pending)
	}
}

func TestLogWeek(t *testing.T) {
	at := func(s string) int {
		when, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return model.LogWeek(when)
	}
	assert.Equal(t, 202652, at("2026-12-23T12:00:00Z"))
	assert.Equal(t, 202653, at("2027-01-03T23:59:59Z"))
	assert.Equal(t, 202701, at("2027-01-04T00:00:00Z"))
	assert.Equal(t, 202653, at("2027-01-04T00:30:00+01:00"))
}

func TestLogErase(t *testing.T) {
	env := newOutputEnv(t)
	const last = logEraseLines + 500
	for attempt := 1; attempt <= 2; attempt++ {
		step := &model.Step{ID: env.step.ID, Attempt: attempt}
		entries := make([]*model.LogEntry, 0, last+4)
		for i := range last + 1 {
			entries = append(entries, &model.LogEntry{StepID: step.ID, Line: i, Data: []byte("x")})
		}
		require.NoError(t, env.LogAppend(t.Context(), step, entries))
		require.NoError(t, env.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: last + 3}}))
	}
	lastLine := func(attempt int) int {
		line, err := env.LogLastLine(t.Context(), &model.Step{ID: env.step.ID, Attempt: attempt})
		require.NoError(t, err)
		return line
	}
	kept := func(attempt int) service_log.Kept {
		kept, err := env.LogKept(t.Context(), &model.Step{ID: env.step.ID, Attempt: attempt})
		require.NoError(t, err)
		return kept
	}
	for attempt := 2; attempt >= 1; attempt-- {
		step := &model.Step{ID: env.step.ID, Attempt: attempt}
		assert.Equal(t, service_log.Kept{First: 0, Last: last + 3, Count: last + 2}, kept(attempt))
		// a line that was missing came since
		erased, err := env.LogErase(t.Context(), step, service_log.Kept{First: 0, Last: last + 3, Count: last + 1})
		require.NoError(t, err)
		assert.False(t, erased)
		assert.Equal(t, last+2, kept(attempt).Count, "none is erased")

		erased, err = env.LogErase(t.Context(), step, service_log.Kept{First: 0, Last: last, Count: last + 1})
		require.NoError(t, err)
		assert.False(t, erased, "a line is after those")
		assert.Equal(t, service_log.Kept{First: last + 3, Last: last + 3, Count: 1}, kept(attempt))
		require.NoError(t, env.LogAppend(t.Context(), step, []*model.LogEntry{{StepID: step.ID, Line: last + 7}}))
		erased, err = env.LogErase(t.Context(), step, service_log.Kept{First: last + 3, Last: last + 7, Count: 2})
		require.NoError(t, err)
		assert.True(t, erased)
		assert.Equal(t, -1, lastLine(attempt))
		if attempt == 2 {
			assert.Equal(t, last+3, lastLine(1), "the log of the other attempt stays")
		}
	}
	none := service_log.Kept{First: -1, Last: -1}
	assert.Equal(t, none, kept(1))
	erased, err := env.LogErase(t.Context(), env.step, none)
	require.NoError(t, err)
	assert.True(t, erased, "there is none")
}

func TestLogSteps(t *testing.T) {
	env := newOutputEnv(t)
	steps, err := env.LogSteps(t.Context(), 0, 10)
	require.NoError(t, err)
	require.NotEmpty(t, steps)
	pipeline, err := env.GetPipeline(env.step.PipelineID)
	require.NoError(t, err)
	assert.Equal(t, &model.LogStep{
		ID: steps[0].ID, PipelineID: pipeline.ID, State: steps[0].State, Attempt: steps[0].Attempt, Finished: steps[0].Finished,
		PipelineStatus: pipeline.Status, PipelineCreated: pipeline.Created, PipelineUpdated: pipeline.Updated,
	}, steps[0])
	next, err := env.LogSteps(t.Context(), steps[0].ID, 1)
	require.NoError(t, err)
	if len(steps) > 1 {
		require.Len(t, next, 1)
		assert.Equal(t, steps[1].ID, next[0].ID)
	} else {
		assert.Empty(t, next)
	}
}

func TestLogObjectsSwept(t *testing.T) {
	env := newOutputEnv(t)
	sealed, old, fresh := env.logObject("logs/a", 1), env.logObject("logs/b", 1), env.logObject("logs/c", 1)
	require.True(t, env.seal(sealed, 5))
	_, err := env.engine.ID(fresh.ID).Cols("created").Update(&model.LogObject{Created: 2000})
	require.NoError(t, err)
	pending, err := env.LogObjectsPending(t.Context(), 2000, 0, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, old.ID, pending[0].ID)
	pending, err = env.LogObjectsPending(t.Context(), 3000, old.ID, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, fresh.ID, pending[0].ID)
	for before, want := range map[int64]int{1000: 0, 1001: 1, 3000: 1} {
		old, err := env.LogObjectsOld(t.Context(), before, 0, 10)
		require.NoError(t, err)
		require.Len(t, old, want, "only those sealed, before %d", before)
	}
	none, err := env.LogObjectsOld(t.Context(), 3000, sealed.ID, 10)
	require.NoError(t, err)
	assert.Empty(t, none)
	require.NoError(t, env.LogObjectDrop(t.Context(), sealed.ID))
	assert.Equal(t, model.LogObjectSealed, env.logState(sealed), "only one that is pending")
	require.NoError(t, env.LogObjectDrop(t.Context(), old.ID))
	assert.Equal(t, model.LogObjectDead, env.logState(old))
	assert.Equal(t, model.LogObjectPending, env.logState(fresh))

	require.NoError(t, env.LogObjectsDelete(t.Context(), env.step.ID, 1))
	dead, err := env.LogObjectsDead(t.Context(), 0, 2)
	require.NoError(t, err)
	require.Len(t, dead, 2)
	assert.Equal(t, []string{"logs/a", "logs/b"}, []string{dead[0].Key, dead[1].Key})
	assert.Equal(t, "s", dead[1].StoreID)
	assert.Equal(t, int64(1000), dead[1].Created)
	dead, err = env.LogObjectsDead(t.Context(), dead[1].ID, 2)
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, fresh.ID, dead[0].ID)

	require.NoError(t, env.LogObjectForget(t.Context(), old.ID))
	kept := env.logObject("logs/d", 1)
	require.NoError(t, env.LogObjectForget(t.Context(), kept.ID))
	assert.Equal(t, model.LogObjectPending, env.logState(kept), "only a dead one is forgotten")
	count, err := env.engine.Count(new(model.LogObject))
	require.NoError(t, err)
	assert.EqualValues(t, 3, count)
}

// A log that stays in the log store has one row that tells so, until it is sealed.
func TestLogObjectLeave(t *testing.T) {
	env := newOutputEnv(t)
	leave := func(key string, attempt int) {
		t.Helper()
		require.NoError(t, env.LogObjectLeave(t.Context(), &model.LogObject{
			StepID: env.step.ID, Attempt: attempt, RepoID: 1, PipelineID: env.step.PipelineID, Key: key, StoreID: "s", Created: 5000, Ended: 1000,
		}))
	}
	old := func() (keys []string) {
		t.Helper()
		rows, err := env.LogObjectsOld(t.Context(), 1001, 0, 10)
		require.NoError(t, err)
		for _, row := range rows {
			keys = append(keys, row.Key)
		}
		return keys
	}
	leave("logs/a", 1)
	leave("logs/b", 1)
	leave("logs/c", 2)
	assert.Equal(t, []string{"logs/a", "logs/c"}, old())
	assert.Nil(t, env.logOf(1), "it is not read from there")

	sealed := env.logObject("logs/d", 1)
	require.True(t, env.seal(sealed, 5))
	leave("logs/e", 1)
	assert.Equal(t, []string{"logs/c", "logs/d"}, old())
	require.NoError(t, env.LogObjectsDelete(t.Context(), env.step.ID, 2))
	assert.Equal(t, []string{"logs/d"}, old())

	require.NoError(t, env.StepLogForget(t.Context(), env.step))
	leave("logs/f", 2)
	assert.Equal(t, []string{"logs/d"}, old())
	require.NoError(t, env.LogObjectLeave(t.Context(), &model.LogObject{StepID: 1 << 40, Attempt: 1, Key: "logs/g", Ended: 1000}))
	assert.Equal(t, []string{"logs/d"}, old())
}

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

//go:build test

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/e2e/setup"
	cron_scheduler "go.woodpecker-ci.org/woodpecker/v3/server/cron"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// cronNight is a night a cron is due, at three; far off, so that the API, which
// goes by the clock, does not find it late.
var cronNight = time.Date(2126, 12, 1, 3, 0, 0, 0, time.UTC)

type cronRig struct {
	*testing.T
	env  *setup.ServerEnv
	cron *model.Cron
}

// startCron starts a server with a cron due at cronNight, which runs a config
// with this when; no agent runs what it starts.
func startCron(t *testing.T, schedule, when string) *cronRig {
	r := &cronRig{T: t, env: setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/night.yaml", Data: []byte(when + `
skip_clone: true
steps: [{name: night, image: dummy, commands: [echo night]}]
`)}})}
	r.cron = &model.Cron{
		RepoID: r.env.Fixtures.Repo.ID, Name: "nightly", Branch: "main", Enabled: true,
		Schedule: schedule, Timezone: "UTC", NextExec: cronNight.Unix(),
	}
	require.NoError(t, r.env.Store.CronCreate(r.cron))
	r.env.AllowOwner(t, true)
	return r
}

func (r *cronRig) ctx() context.Context {
	return pipeline.InjectWorkflowEnd(r.Context(), r.env.WorkflowEnd)
}

// round runs the scheduler as it does after since the night.
func (r *cronRig) round(after time.Duration) {
	cron_scheduler.RunDue(r.ctx(), r.env.Store, cronNight.Add(after))
}

func (r *cronRig) read() *model.Cron {
	r.Helper()
	cron, err := r.env.Store.CronFind(r.env.Fixtures.Repo, r.cron.ID)
	require.NoError(r, err)
	return cron
}

func (r *cronRig) runs() []*model.Pipeline {
	r.Helper()
	list, err := r.env.Store.GetPipelineList(r.env.Fixtures.Repo, &model.ListOptionsWithAll{All: true}, nil)
	require.NoError(r, err)
	return list
}

// started asserts the cron made these runs, by when they were due, the last
// first, and that it owes and misses none.
func (r *cronRig) started(due ...time.Duration) {
	r.Helper()
	var got, want []int64
	for _, p := range r.runs() {
		got = append(got, p.Timestamp)
	}
	for _, d := range due {
		want = append(want, cronNight.Add(d).Unix())
	}
	assert.Equal(r, want, got)
	cron := r.read()
	assert.Zero(r, cron.DueAt)
	assert.Zero(r, cron.RetryAt)
	assert.Zero(r, cron.MissedAt)
	assert.Empty(r, cron.MissedReason)
}

// told is what the API tells of the run missed.
func (r *cronRig) told() *woodpecker.HeadMissed {
	r.Helper()
	heads, err := r.env.OwnerClient(r.T).Heads(woodpecker.HeadsOptions{Repos: []string{r.env.Fixtures.Repo.FullName}})
	require.NoError(r, err)
	for _, h := range heads.Items {
		if h.Kind == "cron" {
			return h.Missed
		}
	}
	r.Fatal("no cron")
	return nil
}

func fails(err error) func() error { return func() error { return err } }

var errForgeDown = errors.New("get https://secret@forge.example.test: 500")

// The forge fails twice: the night has one pipeline, due when it was due.
func TestCronForgeFailsTwice(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	assert.Empty(t, r.runs())
	cron := r.read()
	assert.Equal(t, model.CronMissedForge, cron.MissedReason)
	assert.Equal(t, cronNight.Unix(), cron.DueAt)
	assert.Equal(t, cronNight.Add(24*time.Hour).Unix(), cron.NextExec)
	r.round(30 * time.Second)
	assert.Equal(t, 1, r.env.Remotes.Asked(), "not before its minute")
	assert.NotEmpty(t, r.told().RetryAt)
	r.round(2 * time.Minute)
	assert.Equal(t, 2, r.env.Remotes.Asked())

	r.env.Remotes.Fail(nil)
	r.round(5 * time.Minute)
	r.started(0)
	for at := 6 * time.Minute; at < 3*time.Hour; at += 10 * time.Minute {
		r.round(at)
	}
	assert.Len(t, r.runs(), 1)
	r.round(24 * time.Hour)
	r.started(24*time.Hour, 0)
}

// The forge is down for three hours: the cron is tried again less and less
// often, for two hours, then says that the night is missed, and why, until one
// starts.
func TestCronForgeDown(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	var tried []int
	for minute := range 181 {
		asked := r.env.Remotes.Asked()
		r.round(time.Duration(minute) * time.Minute)
		if r.env.Remotes.Asked() > asked {
			tried = append(tried, minute)
		}
	}
	// a try takes its while, so that the next is seen a minute later
	require.GreaterOrEqual(t, len(tried), 10)
	want := []int{0, 1, 3, 7, 15, 30, 45, 60, 75, 90, 105, 120}
	for i, minute := range tried {
		assert.InDelta(t, want[i], minute, float64(i), "%v", tried)
	}
	assert.LessOrEqual(t, tried[len(tried)-1], 121)

	cron := r.read()
	assert.Zero(t, cron.DueAt, "given up")
	assert.Equal(t, cronNight.Unix(), cron.MissedAt)
	assert.Equal(t, model.CronMissedForge, cron.MissedReason)
	assert.Empty(t, r.runs())

	// what the forge said stays in the log
	assert.Equal(t, &woodpecker.HeadMissed{
		At: "2126-12-01T03:00:00Z", Code: "forge", Text: "the forge did not answer as it should",
	}, r.told())

	r.env.Remotes.Fail(nil)
	r.round(4 * time.Hour)
	assert.Empty(t, r.runs(), "the night is over")
	r.round(24 * time.Hour)
	r.started(24 * time.Hour)
}

// A cron that runs often is not tried again past its next run.
func TestCronOftenGivesUpAtTheNext(t *testing.T) {
	r := startCron(t, "*/5 * * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	for minute := range 5 {
		r.round(time.Duration(minute) * time.Minute)
	}
	assert.Zero(t, r.read().DueAt)
	assert.Equal(t, cronNight.Unix(), r.read().MissedAt)
	r.round(5 * time.Minute)
	assert.Equal(t, cronNight.Add(5*time.Minute).Unix(), r.read().MissedAt)
	r.env.Remotes.Fail(nil)
	r.round(7 * time.Minute)
	r.started(5 * time.Minute)
}

// Each reason has its code, and whether it is tried again.
func TestCronMissedReasons(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	for night, tt := range []struct {
		err  error
		want model.CronMissed
	}{
		{errForgeDown, model.CronMissedForge},
		{errors.Join(errForgeDown, forge_types.ErrTokenRefused), model.CronMissedToken},
		{errors.Join(errForgeDown, forge_types.ErrBranchNotFound), model.CronMissedBranch},
	} {
		r.env.Remotes.Fail(fails(tt.err))
		r.round(time.Duration(night) * 24 * time.Hour)
		assert.Equal(t, tt.want, r.read().MissedReason)
		assert.NotZero(t, r.read().DueAt, tt.want)
	}
	r.env.Remotes.Fail(nil)

	// no config: known at once
	files := r.env.Files
	files.Set(nil)
	r.round(3 * 24 * time.Hour)
	assert.Equal(t, model.CronMissedNoConfig, r.read().MissedReason)
	assert.Zero(t, r.read().DueAt)
	assert.Empty(t, r.runs())

	// the user of the repo is gone
	repo, err := r.env.Store.GetRepo(r.env.Fixtures.Repo.ID)
	require.NoError(t, err)
	owner := repo.UserID
	repo.UserID = 4711
	require.NoError(t, r.env.Store.UpdateRepo(repo))
	r.round(4 * 24 * time.Hour)
	assert.Equal(t, model.CronMissedOwner, r.read().MissedReason)
	assert.NotZero(t, r.read().DueAt)
	repo.UserID = owner
	require.NoError(t, r.env.Store.UpdateRepo(repo))

	// a schedule nobody can read is looked at again later, not every minute
	cron := r.read()
	cron.Schedule = "0 0 30 2 *"
	require.NoError(t, r.env.Store.CronUpdate(repo, cron))
	r.round(5 * 24 * time.Hour)
	cron = r.read()
	assert.Equal(t, model.CronMissedSchedule, cron.MissedReason)
	assert.Equal(t, cronNight.Add(5*24*time.Hour+time.Hour).Unix(), cron.NextExec)
	assert.Zero(t, cron.DueAt)
}

// A cron no workflow of which can ever run is told; one whose evaluate leaves
// it out this time is not.
func TestCronFilteredOnPurpose(t *testing.T) {
	for _, tt := range []struct {
		name, when string
		want       model.CronMissed
	}{
		{"pushes only", "when: {event: push}", model.CronMissedFiltered},
		{"another cron", "when: {event: cron, cron: weekly}", model.CronMissedFiltered},
		{"another branch", "when: {event: cron, branch: next}", model.CronMissedFiltered},
		{"not tonight", "when: {event: cron, evaluate: 'CI_REPO == \"none\"'}", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := startCron(t, "0 3 * * *", tt.when)
			r.round(0)
			cron := r.read()
			assert.Equal(t, tt.want, cron.MissedReason)
			assert.Zero(t, cron.DueAt, "not tried again")
			assert.Empty(t, r.runs())
		})
	}
	t.Run("no step", func(t *testing.T) {
		r := startCron(t, "0 3 * * *", "")
		r.env.Files.Set([]*forge_types.FileMeta{{Name: ".woodpecker/night.yaml", Data: []byte(`
skip_clone: true
steps: [{name: night, image: dummy, commands: [echo night], when: {event: push}}]
`)}})
		r.round(0)
		assert.Equal(t, model.CronMissedFiltered, r.read().MissedReason)
	})
}

// Rounds at once, of one server or two, make one pipeline: of the run due, and
// of one tried again.
func TestCronRoundsAtOnce(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	together := func(after time.Duration) {
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() { r.round(after) })
		}
		wg.Wait()
	}
	together(0)
	r.started(0)
	r.env.Remotes.Fail(fails(errForgeDown))
	together(24 * time.Hour)
	r.env.Remotes.Fail(nil)
	together(24*time.Hour + 2*time.Minute)
	r.started(24*time.Hour, 0)
}

// A round that waits for the forge longer than its try may take stores nothing
// once another has taken over.
func TestCronTakenOver(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	asked, answer, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.env.Remotes.Fail(func() error { close(asked); <-answer; return nil })
	go func() { defer close(done); r.round(0) }()
	<-asked
	r.env.Remotes.Fail(nil)
	r.round(4 * time.Minute)
	assert.Empty(t, r.runs(), "the first may still make it")
	r.round(6 * time.Minute)
	r.started(0)
	close(answer)
	<-done
	r.started(0)
}

// storeFails has one call of the store fail after it did its work.
type storeFails struct {
	store.Store
	on *bool
}

func (s storeFails) ConfigPersist(c *model.Config) (*model.Config, error) {
	if *s.on {
		return nil, errors.New("the database went away")
	}
	return s.Store.ConfigPersist(c)
}

// A pipeline stored although its creation failed is the night's: it ends as
// failed, and there is no second one.
func TestCronStoredThoughFailed(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	on := true
	for _, after := range []time.Duration{0, 2 * time.Minute, 10 * time.Minute} {
		cron_scheduler.RunDue(r.ctx(), storeFails{r.env.Store, &on}, cronNight.Add(after))
	}
	r.started(0)
	assert.Equal(t, model.StatusError, r.runs()[0].Status)
}

// A server that ended after it stored the pipeline and before it said so: the
// next one finds it.
func TestCronServerEndedMeanwhile(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	was := r.read()
	is := *was
	is.DueAt, is.NextExec = cronNight.Unix(), cronNight.Add(24*time.Hour).Unix()
	is.RetryAt, is.RetryUntil = cronNight.Add(5*time.Minute).Unix(), cronNight.Add(2*time.Hour).Unix()
	set, err := r.env.Store.CronSetRun(was, &is)
	require.NoError(t, err)
	require.True(t, set)
	require.NoError(t, r.env.Store.CreatePipeline(&model.Pipeline{
		RepoID: r.cron.RepoID, Event: model.EventCron, Cron: "nightly", Branch: "main",
		Status: model.StatusCreated, Timestamp: cronNight.Unix(),
	}))
	r.round(4 * time.Minute)
	assert.NotZero(t, r.read().DueAt, "it may still be at it")
	r.round(6 * time.Minute)
	r.started(0)
	assert.Equal(t, model.StatusError, r.runs()[0].Status)

	// it ended before that: the run is made
	r.round(24 * time.Hour)
	r.started(24*time.Hour, 0)
}

// A server that stops while it asks the forge has the run tried again at once.
func TestCronServerStops(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	ctx, stop := context.WithCancel(r.ctx())
	r.env.Remotes.Fail(func() error { stop(); return ctx.Err() })
	cron_scheduler.RunDue(ctx, r.env.Store, cronNight)
	cron := r.read()
	assert.Zero(t, cron.Tries)
	assert.Zero(t, cron.MissedAt)
	r.env.Remotes.Fail(nil)
	r.round(time.Minute)
	r.started(0)
}

// A server down for five hours still runs the night, late, and has two hours
// for it.
func TestCronServerWasDown(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(5 * time.Hour)
	r.round(6 * time.Hour)
	assert.NotZero(t, r.read().DueAt)
	r.env.Remotes.Fail(nil)
	r.round(6*time.Hour + 30*time.Minute)
	r.started(0)
}

// A cron changed while its run waits.
func TestCronChangedWhileWaiting(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*cronRig)
		want   int
	}{
		{"disabled", func(r *cronRig) {
			cron := r.read()
			cron.Enabled = false
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron))
		}, 0},
		{"rescheduled", func(r *cronRig) {
			cron := r.read()
			cron.Schedule, cron.NextExec, cron.Rescheduled = "0 9 * * *", cronNight.Add(6*time.Hour).Unix(), true
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron))
		}, 0},
		{"deleted", func(r *cronRig) { require.NoError(r, r.env.Store.CronDelete(r.env.Fixtures.Repo, r.cron.ID)) }, 0},
		{"another branch", func(r *cronRig) {
			cron := r.read()
			cron.Branch = "next"
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron))
		}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := startCron(t, "0 3 * * *", "when: {event: cron}")
			r.env.Remotes.Fail(fails(errForgeDown))
			r.round(0)
			tt.change(r)
			r.env.Remotes.Fail(nil)
			r.round(10 * time.Minute)
			r.round(20 * time.Minute)
			runs := r.runs()
			require.Len(t, runs, tt.want)
			if tt.want > 0 {
				assert.Equal(t, "next", runs[0].Branch)
				r.started(0)
			}
		})
	}
}

// Run by hand while its run waits: that is the night's.
func TestCronByHandWhileWaiting(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	r.env.Remotes.Fail(nil)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		fmt.Sprintf("%s/api/repos/%d/cron/%d", r.env.APIURL(t), r.cron.RepoID, r.cron.ID), nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+r.env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	r.round(10 * time.Minute)
	require.Len(t, r.runs(), 1)
	assert.InDelta(t, time.Now().Unix(), r.runs()[0].Timestamp, 60)
	assert.Zero(t, r.read().DueAt)
	assert.Zero(t, r.read().MissedAt)
}

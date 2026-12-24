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

// cronNight is a night a cron is due, at three: a week ago, as the pipelines made
// for it, and for the nights after, are of now.
var cronNight = time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -7).Add(3 * time.Hour)

// nightToCome is one far off, for what the API tells: it goes by the clock, and
// would find the cron late.
var nightToCome = time.Date(2126, 12, 1, 3, 0, 0, 0, time.UTC)

type cronRig struct {
	*testing.T
	env   *setup.ServerEnv
	cron  *model.Cron
	night time.Time
}

// startCron starts a server with a cron due at cronNight, which runs a config
// with this when; no agent runs what it starts.
func startCron(t *testing.T, schedule, when string) *cronRig {
	return startCronAt(t, cronNight, schedule, when)
}

func startCronAt(t *testing.T, night time.Time, schedule, when string) *cronRig {
	r := &cronRig{T: t, night: night, env: setup.StartServer(t.Context(), t, []*forge_types.FileMeta{{Name: ".woodpecker/night.yaml", Data: []byte(when + `
skip_clone: true
steps: [{name: night, image: dummy, commands: [echo night]}]
`)}})}
	r.cron = &model.Cron{
		RepoID: r.env.Fixtures.Repo.ID, Name: "nightly", Branch: "main", Enabled: true,
		Schedule: schedule, Timezone: "UTC", NextExec: night.Unix(),
	}
	require.NoError(t, r.env.Store.CronCreate(r.cron, model.ChangedBy{}))
	r.env.AllowOwner(t, true)
	return r
}

func (r *cronRig) ctx() context.Context {
	return pipeline.InjectWorkflowEnd(r.Context(), r.env.WorkflowEnd)
}

// round runs the scheduler as it does after since the night.
func (r *cronRig) round(after time.Duration) {
	cron_scheduler.RunDue(r.ctx(), r.env.Store, r.night.Add(after))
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
		want = append(want, r.night.Add(d).Unix())
	}
	assert.Equal(r, want, got)
	cron := r.read()
	assert.Zero(r, cron.DueAt)
	assert.Zero(r, cron.RetryAt)
	assert.Zero(r, cron.MissedAt)
	assert.Empty(r, cron.MissedReason)
}

// told is what the API tells of the run missed: soon after it changed, as the
// rows are kept.
func (r *cronRig) told() *woodpecker.HeadMissed {
	r.Helper()
	heads, err := r.env.OwnerClient(r.T).Heads(woodpecker.HeadsOptions{Repos: []string{r.env.Fixtures.Repo.FullName}})
	require.NoError(r, err)
	for _, h := range heads.Items {
		if h.Kind == "cron" {
			return h.Missed
		}
	}
	return nil
}

func fails(err error) func() error { return func() error { return err } }

var errForgeDown = errors.New("get https://secret@forge.example.test: 500")

// The forge fails twice: the night has one pipeline, due when it was due.
func TestCronForgeFailsTwice(t *testing.T) {
	r := startCronAt(t, nightToCome, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	assert.Empty(t, r.runs())
	cron := r.read()
	assert.Equal(t, model.CronMissedForge, cron.MissedReason)
	assert.Equal(t, nightToCome.Unix(), cron.DueAt)
	assert.Equal(t, nightToCome.Add(24*time.Hour).Unix(), cron.NextExec)
	r.round(30 * time.Second)
	assert.Equal(t, 1, r.env.Remotes.Asked(), "not before its minute")
	require.Eventually(t, func() bool {
		missed := r.told()
		return missed != nil && missed.RetryAt != ""
	}, 5*time.Second, 50*time.Millisecond, "told at once, not when the rows kept grow old")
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
	r := startCronAt(t, nightToCome, "0 3 * * *", "when: {event: cron}")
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
	assert.Equal(t, 120, tried[len(tried)-1], "the last try, as the two hours end")

	cron := r.read()
	assert.Zero(t, cron.DueAt, "given up")
	assert.Equal(t, nightToCome.Unix(), cron.MissedAt)
	assert.Equal(t, model.CronMissedForge, cron.MissedReason)
	assert.Empty(t, r.runs())

	// what the forge said stays in the log
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, &woodpecker.HeadMissed{
			At: "2126-12-01T03:00:00Z", Code: "forge", Text: "the forge did not answer as it should",
		}, r.told())
	}, 5*time.Second, 50*time.Millisecond)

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
		{errors.Join(errForgeDown, forge_types.ErrRepoNotFound), model.CronMissedRepo},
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
	r.round(4 * 24 * time.Hour)
	assert.Equal(t, model.CronMissedNoConfig, r.read().MissedReason)
	assert.Zero(t, r.read().DueAt)
	assert.Empty(t, r.runs())

	// the user of the repo is gone
	repo, err := r.env.Store.GetRepo(r.env.Fixtures.Repo.ID)
	require.NoError(t, err)
	owner := repo.UserID
	repo.UserID = 4711
	require.NoError(t, r.env.Store.UpdateRepo(repo))
	r.round(5 * 24 * time.Hour)
	assert.Equal(t, model.CronMissedOwner, r.read().MissedReason)
	assert.NotZero(t, r.read().DueAt)
	repo.UserID = owner
	require.NoError(t, r.env.Store.UpdateRepo(repo))

	// a schedule nobody can read is looked at again later, not every minute
	cron := r.read()
	cron.Schedule = "0 0 30 2 *"
	require.NoError(t, r.env.Store.CronUpdate(repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	r.round(6 * 24 * time.Hour)
	cron = r.read()
	assert.Equal(t, model.CronMissedSchedule, cron.MissedReason)
	assert.Equal(t, cronNight.Add(6*24*time.Hour+time.Hour).Unix(), cron.NextExec)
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
	step := "\nskip_clone: true\nsteps: [{name: night, image: dummy, commands: [echo night]"
	for name, files := range map[string][]*forge_types.FileMeta{
		"no step": {{Name: ".woodpecker/night.yaml", Data: []byte(step + ", when: {event: push}}]\n")}},
		// the first has a warning of the linter, and goes as the other does not run
		"what it depends on": {
			{Name: ".woodpecker/night.yaml", Data: []byte("when: {event: cron}\ndepends_on: [build]\nruns_on: [success]" + step + "}]\n")},
			{Name: ".woodpecker/build.yaml", Data: []byte("when: {event: push}" + step + "}]\n")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := startCron(t, "0 3 * * *", "")
			r.env.Files.Set(files)
			r.round(0)
			assert.Equal(t, model.CronMissedFiltered, r.read().MissedReason)
		})
	}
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

// storeFails is a store that fails once the pipeline is stored.
type storeFails struct {
	store.Store
}

func (storeFails) ConfigPersist(*model.Config) (*model.Config, error) {
	return nil, errors.New("the database went away")
}

// A pipeline stored although its creation failed is the night's: it ends as
// failed, and there is no second one.
func TestCronStoredThoughFailed(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	for _, after := range []time.Duration{0, 2 * time.Minute, 10 * time.Minute} {
		cron_scheduler.RunDue(r.ctx(), storeFails{r.env.Store}, cronNight.Add(after))
		r.started(0)
		assert.Equal(t, model.StatusError, r.runs()[0].Status)
	}
}

// queueFails is a store that fails once the pipeline is pending, before any of
// its workflows is queued.
type queueFails struct{ store.Store }

func (queueFails) OrgGet(int64) (*model.Org, error) {
	return nil, errors.New("the database went away")
}

// ended asserts the only pipeline ended in error with none of its workflows, nor
// a task of them, left.
func (r *cronRig) ended() {
	r.Helper()
	runs := r.runs()
	require.Len(r, runs, 1)
	assert.Equal(r, model.StatusError, runs[0].Status)
	require.NotEmpty(r, runs[0].Errors)
	assert.Contains(r, runs[0].Errors[0].Message, "restart it")
	workflows, err := r.env.Store.WorkflowGetTree(runs[0])
	require.NoError(r, err)
	for _, w := range workflows {
		assert.Equal(r, model.StatusError, w.State, "a restart of the failed ones runs it")
		for _, step := range w.Children {
			assert.Equal(r, model.StatusCanceled, step.State)
		}
	}
	tasks, err := r.env.Store.TaskList()
	require.NoError(r, err)
	assert.Empty(r, tasks)
}

// A pipeline left pending that never reached the queue would wait for good: it
// ends, at once if the server is there, else by who looks for the run again.
func TestCronNeverQueued(t *testing.T) {
	t.Run("the server is there", func(t *testing.T) {
		r := startCron(t, "0 3 * * *", "when: {event: cron}")
		cron_scheduler.RunDue(r.ctx(), queueFails{r.env.Store}, cronNight)
		r.ended()
		r.started(0)
	})

	// nobody ends it
	t.Run("the server is gone as it fails", func(t *testing.T) {
		r := startCron(t, "0 3 * * *", "when: {event: cron}")
		cron_scheduler.RunDue(t.Context(), queueFails{r.env.Store}, cronNight)
		require.Equal(t, model.StatusPending, r.runs()[0].Status)
		assert.NotZero(t, r.read().DueAt, "still owed, as nobody ended it")
		r.round(6 * time.Minute)
		r.ended()
		r.started(0)
	})
}

// owe has the cron owe its first run again, as if the server ended before it
// wrote that the run was made.
func (r *cronRig) owe() {
	r.Helper()
	was := r.read()
	is := *was
	is.DueAt, is.RetryAt = r.night.Unix(), r.night.Add(5*time.Minute).Unix()
	is.RetryUntil = r.night.Add(2 * time.Hour).Unix()
	if is.NextExec == is.DueAt {
		is.NextExec += 24 * 60 * 60
	}
	set, err := r.env.Store.CronSetRun(was, &is)
	require.NoError(r, err)
	require.True(r, set)
}

// A pipeline that waits in the queue is left alone. One queued in part goes on
// with what runs, the rest ends with an error.
func TestCronQueued(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	step := "\nskip_clone: true\nwhen: {event: cron}\nsteps: [{name: s, image: dummy, commands: [echo s]}]\n"
	r.env.Files.Set([]*forge_types.FileMeta{
		{Name: ".woodpecker/a.yaml", Data: []byte(step)}, {Name: ".woodpecker/b.yaml", Data: []byte(step)},
	})
	r.round(0)
	r.owe()
	r.round(6 * time.Minute)
	r.started(0)
	p := r.runs()[0]
	assert.Equal(t, model.StatusPending, p.Status)
	states := func() (states []model.StatusValue) {
		workflows, err := r.env.Store.WorkflowGetTree(p)
		require.NoError(t, err)
		for _, w := range workflows {
			states = append(states, w.State)
		}
		return states
	}
	require.Equal(t, []model.StatusValue{model.StatusPending, model.StatusPending}, states())

	workflows, err := r.env.Store.WorkflowGetTree(p)
	require.NoError(t, err)
	workflows[0].State = model.StatusRunning
	require.NoError(t, r.env.Store.WorkflowUpdate(workflows[0]))
	require.NoError(t, r.env.Store.TaskDelete(fmt.Sprint(workflows[1].ID)))
	r.owe()
	r.round(12 * time.Minute)
	r.started(0)
	assert.Equal(t, []model.StatusValue{model.StatusRunning, model.StatusError}, states())
}

// A pipeline made before the run was due is not its, though it has its time.
func TestCronEarlierPipelineWithItsTime(t *testing.T) {
	r := startCronAt(t, nightToCome, "0 3 * * *", "when: {event: cron}")
	require.NoError(t, r.env.Store.CreatePipeline(&model.Pipeline{
		RepoID: r.cron.RepoID, Event: model.EventCron, Cron: "nightly", Branch: "main",
		Status: model.StatusSuccess, Timestamp: nightToCome.Unix(),
	}))
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	r.env.Remotes.Fail(nil)
	r.round(2 * time.Minute)
	assert.Len(t, r.runs(), 2)
}

// A run nobody could try again in time is not made later, and is told.
func TestCronTooLate(t *testing.T) {
	for _, tt := range []struct {
		fails error
		want  model.CronMissed
	}{{nil, model.CronMissedStopped}, {errForgeDown, model.CronMissedForge}} {
		// a server of its own for each: the one before has stopped then
		t.Run(string(tt.want), func(t *testing.T) {
			r := startCron(t, "0 3 * * *", "when: {event: cron}")
			if tt.fails == nil {
				r.owe()
			} else {
				r.env.Remotes.Fail(fails(tt.fails))
				r.round(0)
				r.env.Remotes.Fail(nil)
			}
			r.round(3 * time.Hour)
			assert.Empty(t, r.runs())
			assert.Zero(t, r.read().DueAt)
			assert.Equal(t, cronNight.Unix(), r.read().MissedAt)
			assert.Equal(t, tt.want, r.read().MissedReason)
		})
	}
}

// A server that ended after it stored the pipeline and before it said so: the
// next one finds it.
func TestCronServerEndedMeanwhile(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.owe()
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
	ctx, stop := context.WithCancelCause(r.ctx())
	r.env.Remotes.Fail(func() error { stop(nil); return ctx.Err() })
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
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
		}, 0},
		{"rescheduled", func(r *cronRig) {
			cron := r.read()
			cron.Schedule, cron.NextExec, cron.Rescheduled = "0 9 * * *", cronNight.Add(6*time.Hour).Unix(), true
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
		}, 0},
		{"renamed", func(r *cronRig) {
			cron := r.read()
			cron.Name, cron.Renamed = "weekly", true
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
		}, 0},
		{"deleted", func(r *cronRig) {
			require.NoError(r, r.env.Store.CronDelete(r.env.Fixtures.Repo, r.cron.ID, model.ChangedBy{}))
		}, 0},
		{"another branch", func(r *cronRig) {
			cron := r.read()
			cron.Branch = "next"
			require.NoError(r, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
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

// byHand runs the cron as a user does.
func (r *cronRig) byHand() {
	r.Helper()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		fmt.Sprintf("%s/api/repos/%d/cron/%d", r.env.APIURL(r.T), r.cron.RepoID, r.cron.ID), nil)
	require.NoError(r, err)
	req.Header.Set("Authorization", "Bearer "+r.env.OwnerToken(r.T))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(r, err)
	defer resp.Body.Close()
	require.Equal(r, http.StatusOK, resp.StatusCode)
}

// Run by hand while its run waits: that is the night's, also when a try ends
// meanwhile.
func TestCronByHandWhileWaiting(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	r.env.Remotes.Fail(nil)
	r.env.Files.OnRead(func() {
		was := r.read()
		is := *was
		is.RetryAt, is.Tries = was.RetryAt+120, was.Tries+1
		set, err := r.env.Store.CronSetRun(was, &is)
		assert.NoError(t, err)
		assert.True(t, set)
	})
	r.byHand()
	r.round(10 * time.Minute)
	require.Len(t, r.runs(), 1)
	assert.InDelta(t, time.Now().Unix(), r.runs()[0].Timestamp, 60)
	assert.Zero(t, r.read().DueAt)
	assert.Zero(t, r.read().MissedAt)
}

// Run by hand once its run was given up: none is missed any more.
func TestCronByHandAfterMissed(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Files.Set(nil)
	r.round(0)
	require.Equal(t, cronNight.Unix(), r.read().MissedAt)
	r.env.Files.Set([]*forge_types.FileMeta{{Name: ".woodpecker/night.yaml", Data: []byte("skip_clone: true\nsteps: [{name: n, image: dummy, commands: [echo n]}]\n")}})
	r.byHand()
	assert.Zero(t, r.read().MissedAt)
	assert.Empty(t, r.read().MissedReason)
}

// A server that stops while it reads the config leaves no failed night: the run
// is made once it is back.
func TestCronServerStopsAtTheConfig(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	ctx, stop := context.WithCancelCause(r.ctx())
	r.env.Files.OnRead(func() { stop(nil) })
	cron_scheduler.RunDue(ctx, r.env.Store, cronNight)
	assert.Empty(t, r.runs())
	cron := r.read()
	assert.Equal(t, cronNight.Unix(), cron.DueAt)
	assert.Zero(t, cron.Tries)
	assert.Zero(t, cron.MissedAt)
	r.round(time.Minute)
	r.started(0)
	assert.Equal(t, model.StatusPending, r.runs()[0].Status)
}

// The next run is due while the pipeline of the one before was left behind: that
// is ended first, unless another may still be making it.
func TestCronNextDueOverOneLeft(t *testing.T) {
	r := startCron(t, "*/5 * * * *", "when: {event: cron}")
	was := r.read()
	is := *was
	is.DueAt, is.NextExec = cronNight.Unix(), cronNight.Add(5*time.Minute).Unix()
	is.RetryAt, is.RetryUntil = cronNight.Add(7*time.Minute).Unix(), cronNight.Add(2*time.Hour).Unix()
	set, err := r.env.Store.CronSetRun(was, &is)
	require.NoError(t, err)
	require.True(t, set)
	require.NoError(t, r.env.Store.CreatePipeline(&model.Pipeline{
		RepoID: r.cron.RepoID, Event: model.EventCron, Cron: "nightly", Branch: "main",
		Status: model.StatusCreated, Timestamp: cronNight.Unix(),
	}))
	r.round(6 * time.Minute)
	require.Len(t, r.runs(), 1)
	assert.Equal(t, model.StatusCreated, r.runs()[0].Status)
	r.round(8 * time.Minute)
	r.started(5*time.Minute, 0)
	assert.Equal(t, model.StatusError, r.runs()[1].Status)
}

// A new schedule saved as the run starts: the run is not missed for that.
func TestCronRescheduledAsItStarts(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(fails(errForgeDown))
	r.round(0)
	r.env.Remotes.Fail(nil)
	next := cronNight.Add(6 * time.Hour).Unix()
	r.env.Files.OnRead(func() {
		cron := r.read()
		cron.Schedule, cron.NextExec, cron.Rescheduled = "0 9 * * *", next, true
		assert.NoError(t, r.env.Store.CronUpdate(r.env.Fixtures.Repo, cron.ID, model.ChangedBy{}, func(c *model.Cron) error { *c = *cron; return nil }))
	})
	r.round(2 * time.Minute)
	r.started(0)
	assert.Equal(t, next, r.read().NextExec)
}

// How long a round took counts for when a cron is tried again.
func TestCronSlowForge(t *testing.T) {
	r := startCron(t, "0 3 * * *", "when: {event: cron}")
	r.env.Remotes.Fail(func() error { time.Sleep(1100 * time.Millisecond); return errForgeDown })
	r.round(0)
	assert.GreaterOrEqual(t, r.read().RetryAt, cronNight.Add(61*time.Second).Unix())
}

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

package view

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
)

// What is told of a workflow is what the scheduler does with it: with places free none
// is told to wait that an agent takes, and each that no agent would take is. Once the
// places are taken, a free place helps exactly those told to wait for one.
func TestWaitingAsScheduled(t *testing.T) {
	told := make(map[string]int)
	for seed := range uint64(400) {
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec
			agents := randomAgents(rng)
			tasks := randomTasks(rng, len(agents))
			see := &Access{store: &agentRows{agents: agents}}

			ctx, stop := context.WithCancelCause(t.Context())
			defer synctest.Wait()
			defer stop(nil)
			q := queue.NewMemoryQueue(ctx)
			require.NoError(t, q.PushAtOnce(ctx, tasks))
			time.Sleep(time.Second)

			check := func(full bool) {
				for id := int64(1); id <= 3; id++ {
					p := &model.Pipeline{ID: id}
					waits := q.Waits(id)
					if waits == nil {
						continue
					}
					for _, w := range waits.Tasks {
						if w.Task.PipelineID == id {
							of, _ := strconv.ParseInt(w.Task.ID, 10, 64)
							p.Workflows = append(p.Workflows, &model.Workflow{ID: of, State: model.StatusPending})
						}
					}
					is := (&Service{AgentWaits: q}).waitingOf(see, &model.Repo{OrgID: 3, Owner: "acme"}, p, time.Now())
					for _, w := range waits.Tasks {
						if w.Task.PipelineID != id {
							continue
						}
						of, _ := strconv.ParseInt(w.Task.ID, 10, 64)
						reason := ""
						if is[of] != nil {
							reason = is[of].Reason
						}
						want := ""
						if full {
							want = WaitingAllBusy
						}
						told[reason]++
						if w.Task.Labels[pipeline.LabelFilterHostname] != "" && reason == WaitingHost {
							continue // which host an agent is it does not know
						}
						if takenAlone(ctx, w.Task, agents) {
							require.Equal(t, want, reason, "seed %d, task %+v", seed, w.Task)
						} else {
							require.NotEmpty(t, reason, "seed %d, task %+v", seed, w.Task)
							require.NotEqual(t, WaitingAllBusy, reason, "seed %d, task %+v", seed, w.Task)
						}
					}
				}
			}
			check(false)
			pollAll(ctx, q, agents, true)
			check(true)
		})
	}
	for _, reason := range []string{"", WaitingAllBusy, WaitingAgentsOffline, WaitingNoCapableAgent, WaitingNoMatchingAgent, WaitingOrgAgentsOnly, WaitingHost} {
		require.NotZero(t, told[reason], "no case of %q", reason)
	}
}

// Of a matrix that may run one at a time the others wait for their own siblings.
func TestWaitingLimitOfMatrix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancelCause(t.Context())
		defer synctest.Wait()
		defer stop(nil)
		q := queue.NewMemoryQueue(ctx)
		p := &model.Pipeline{ID: 1}
		var tasks []*model.Task
		for id := int64(1); id <= 3; id++ {
			tasks = append(tasks, &model.Task{
				ID: strconv.FormatInt(id, 10), PipelineID: 1, Data: []byte("{}"), RunOn: []string{"success"}, Labels: labels(), ConcurrencyGroup: "mtr", ConcurrencyLimit: 1,
			})
			p.Workflows = append(p.Workflows, &model.Workflow{ID: id, State: model.StatusPending})
		}
		require.NoError(t, q.PushAtOnce(ctx, tasks))
		agents := []*model.Agent{{ID: 1, OrgID: model.IDNotSet, Capacity: 3, LastContact: time.Now().Unix()}}
		pollAll(ctx, q, agents, true)
		p.Workflows[0].State = model.StatusRunning
		told := (&Service{AgentWaits: q}).waitingOf(&Access{store: &agentRows{agents: agents}}, &model.Repo{}, p, time.Now())
		require.Len(t, told, 2)
		for _, why := range told {
			require.Equal(t, WaitingLimit, why.Reason)
			require.Equal(t, "The file of the workflow sets the limit; others of its group run or come first.", why.Message)
		}
	})
}

// takenAlone tells whether one of the agents is given the task when it is the only one
// and all have a place.
func takenAlone(ctx context.Context, task *model.Task, agents []*model.Agent) bool {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	q := queue.NewMemoryQueue(ctx)
	alone := *task
	_ = q.PushAtOnce(ctx, []*model.Task{&alone})
	pollAll(ctx, q, agents, false)
	return q.Info(ctx).Stats.Pending == 0
}

// pollAll has the agents ask for work as they do: whole for as many as each has places,
// else for one.
func pollAll(ctx context.Context, q queue.Queue, agents []*model.Agent, whole bool) {
	s := scheduler.NewScheduler(ctx, nil, q, memory.New())
	for _, a := range agents {
		if a.NoSchedule {
			continue
		}
		polls := int32(1)
		if whole {
			polls = a.Capacity
		}
		// as the agent makes them, and the server enforces its own
		labels := map[string]string{
			pipeline.LabelFilterHostname: a.Name, pipeline.LabelFilterPlatform: a.Platform,
			pipeline.LabelFilterBackend: a.Backend, pipeline.LabelFilterRepo: "*",
		}
		maps.Copy(labels, a.CustomLabels)
		enforced, _ := a.GetServerLabels()
		maps.Copy(labels, enforced)
		for range polls {
			go func() {
				_, _ = s.Poll(ctx, a.ID, rpc.Filter{Labels: labels, Capabilities: a.Capabilities, Attempts: true},
					func() bool { return true }, func(*model.Task) error { return nil })
			}()
		}
	}
	time.Sleep(3 * time.Second)
	synctest.Wait()
}

func randomAgents(rng *rand.Rand) []*model.Agent {
	var agents []*model.Agent
	for i := range rng.IntN(5) {
		a := &model.Agent{
			ID: int64(i + 1), Name: fmt.Sprintf("box-%d", i+1), OrgID: model.IDNotSet, Backend: "docker",
			Platform: one(rng, "linux/amd64", "linux/arm64"), Capacity: 1 + rng.Int32N(2), LastContact: time.Now().Unix(),
			CustomLabels: one(rng, nil, nil, map[string]string{"gpu": "yes"}, map[string]string{"gpu": "*"}, map[string]string{"!gpu": "yes"}),
			Filters:      one(rng, nil, nil, nil, map[string]string{"repo": "acme/other"}, map[string]string{"!disk": "big"}),
			Capabilities: one(rng, nil, []string{"inputs"}),
			NoSchedule:   rng.IntN(5) == 0,
		}
		if rng.IntN(3) == 0 {
			a.OrgID = 3
		}
		agents = append(agents, a)
	}
	return agents
}

func randomTasks(rng *rand.Rand, agents int) []*model.Task {
	var tasks []*model.Task
	for i := range 1 + rng.IntN(8) {
		t := &model.Task{
			ID: strconv.Itoa(i + 1), PipelineID: 1 + rng.Int64N(3), Data: []byte("{}"), RunOn: []string{"success"},
			Labels: labels(
				pipeline.LabelFilterPlatform, one(rng, "", "linux/amd64", "linux/arm64"),
				pipeline.LabelFilterHostname, one(rng, "", "", "", "", "box-1"),
				"gpu", one(rng, "", "", "yes", "no"),
				"disk", one(rng, "", "", "", "big"),
				pipeline.LabelOrgAgentsOnly, one(rng, "false", "false", "true"),
			),
			Requires: one(rng, nil, nil, []string{"inputs"}),
		}
		if agents > 0 && rng.IntN(3) == 0 {
			t.Holders = []int64{1 + rng.Int64N(int64(agents))}
		}
		tasks = append(tasks, t)
	}
	return tasks
}

func one[T any](rng *rand.Rand, of ...T) T { return of[rng.IntN(len(of))] }

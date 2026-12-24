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
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// agentSilentAfter is how long an agent, which reports its health every ten
// seconds, may be silent and still be taken for one connected.
const agentSilentAfter = 2 * time.Minute

// waitingOf tells of the workflows whose labels fit agents that are connected, of
// which none is able to do what they need, by id. If none has the labels, as before
// one is started for them, nothing is told. The agents are read only if a workflow
// that could start requires something of its agent, and the tasks, for the labels,
// only if not every agent is able to.
func waitingOf(s store.Store, p *model.Pipeline, now time.Time) map[int64]*Waiting {
	var waiting map[int64]*Waiting
	var agents []*model.Agent
	for _, w := range p.Workflows {
		if w.State != model.StatusPending || len(w.Requires) == 0 || waitsForOthers(p, w) {
			continue
		}
		if waiting == nil {
			var err error
			if agents, err = s.AgentsConnected(now.Add(-agentSilentAfter).Unix()); err != nil {
				log.Warn().Err(err).Msg("view: cannot read which agents are connected")
				return nil
			}
			waiting = make(map[int64]*Waiting)
		}
		able := func(a *model.Agent) bool { return len(model.Lacks(w.Requires, a.Capabilities)) == 0 }
		if !slices.ContainsFunc(agents, func(a *model.Agent) bool { return !able(a) }) {
			continue
		}
		task, err := s.TaskGet(strconv.FormatInt(w.ID, 10))
		if err != nil {
			if !errors.Is(err, types.ErrRecordNotExist) { // else an agent took it just now
				log.Warn().Err(err).Int64("workflow", w.ID).Msg("view: cannot read the task")
			}
			continue
		}
		fit := slices.DeleteFunc(slices.Clone(agents), func(a *model.Agent) bool { return !scheduler.LabelsFit(task, a) })
		if len(fit) > 0 && !slices.ContainsFunc(fit, able) {
			waiting[w.ID] = &Waiting{Reason: WaitingNoCapableAgent, Message: fmt.Sprintf(
				"no agent with %s: of the %d connected with its labels none is able to: %s", strings.Join(w.Requires, ", "), len(fit), whyNot(w.Requires, fit),
			)}
		}
	}
	return waiting
}

// maxWhy is how many reasons of agents are told.
const maxWhy = 3

// whyNot gives why the agents lack what is required, each reason once.
func whyNot(required []string, agents []*model.Agent) string {
	var reasons []string
	for _, a := range agents {
		for _, lacks := range model.Lacks(required, a.Capabilities) {
			reasons = append(reasons, cmp.Or(a.Lacks[lacks], "one does not tell why"))
		}
	}
	slices.Sort(reasons)
	reasons = slices.Compact(reasons)
	if more := len(reasons) - maxWhy; more > 0 {
		reasons = append(reasons[:maxWhy], fmt.Sprintf("%d more reasons", more))
	}
	return strings.Join(reasons, "; ")
}

// waitsForOthers tells that a workflow it depends on did not end.
func waitsForOthers(p *model.Pipeline, w *model.Workflow) bool {
	return slices.ContainsFunc(p.Workflows, func(o *model.Workflow) bool {
		return o.Running() && slices.Contains(w.DependsOn, o.Name)
	})
}

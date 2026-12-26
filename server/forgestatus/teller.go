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

package forgestatus

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline/line"
)

// teller is the pipeline by which the check of the workflow is told, its own or the last
// restart that took it over, and whether the status is withheld for that of another.
//
// All pipelines of a commit and event share the check of a workflow. Those of one line
// (a branch, a pull request, a cron, a tag) take the place of each other: the newest that
// has the workflow, as it runs it or took it over before that ended, tells it, and an
// older one sends nothing. Those of two lines do not know of each other: the last to
// change tells. A deployment has a status of its own.
//
// Known gap: the restart of an older pipeline, after a newer one told a workflow, may take
// that over while it still runs or waits. The check shows what the newer one told until
// the state of the workflow changes.
//
// TestTheCheckInTheEnd holds this to what a line is to show, in any order of events.
func (s *Sender) teller(l *loaded, w *model.Workflow) (by *model.Pipeline, withheld bool) {
	if l.pipeline.Event == model.EventDeploy {
		return l.pipeline, false
	}
	told, since := *l.pipeline, l.pipeline.ID
	if r := model.TookOver(l.others, w.ID); r != nil {
		told.Status, told.CancelInfo, told.CanceledByToken = r.Status, r.CancelInfo, r.CanceledByToken
	}
	for _, o := range l.others {
		if !sameLine(o, l.pipeline) {
			continue
		}
		switch has, own := l.has(o, w); {
		case own:
			since = max(since, o.ID)
		case has && o.ID > since:
			return &told, true
		}
	}
	return &told, false
}

// sameLine is line.Same, but for two tags or releases, which that takes for one line.
func sameLine(a, b *model.Pipeline) bool {
	return line.Same(a, b) && (a.OfPull() || a.Ref == b.Ref)
}

// has tells whether the other pipeline has the workflow, and whether what it has is w
// itself, taken over.
func (l *loaded) has(other *model.Pipeline, w *model.Workflow) (has, own bool) {
	for _, o := range other.Workflows {
		if o.Name == w.Name && o.AxisID == w.AxisID {
			return true, false
		}
	}
	if other.EndedByError() { // it could not start
		return false, false
	}
	for _, r := range other.ReusedWorkflows {
		if r.TakenLive && (r.WorkflowID == w.ID || r.Name == w.Name && r.AxisID == w.AxisID) {
			return true, r.WorkflowID == w.ID
		}
	}
	return false, false
}

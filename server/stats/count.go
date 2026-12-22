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

package stats

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// ArchUnknown is the architecture of a workflow whose agent did not tell it,
// or is gone.
const ArchUnknown = "unknown"

// The longest names kept, in characters: the columns of the store.
const (
	maxText   = 255
	maxArch   = 100
	maxNumber = 50
)

// endedWhole tells that the pipeline ended and none of its own workflows runs
// any more: a cancel ends it before its agents stop. The workflows it took
// over from another pipeline are that one's.
func endedWhole(p *model.Pipeline) bool {
	return p.Status.IsDone() && !model.IsThereRunningStage(p.Workflows)
}

// count is what a pipeline that ended whole, its workflows with their steps
// loaded, adds to the statistics: its row, and rows of its day.
//
// Only the workflows with rows of their own count: one a restart took over
// counts in the pipeline it ran in, whichever of the two ends first.
func count(repo *model.Repo, p *model.Pipeline, archOf func(*model.Workflow) string) (*model.StatsPipeline, []*model.StatsDay) {
	row := &model.StatsPipeline{
		RepoID: p.RepoID, Day: model.StatsDayOf(p.Created), PipelineID: p.ID, Number: p.Number, Event: p.Event,
		PullRequest: cut(p.PullRequest, maxNumber), Author: cut(p.Author, maxText), Title: cut(titleOf(p), maxText),
		Superseded: p.CancelInfo != nil && p.CancelInfo.SupersededBy != 0,
		VerdictS:   model.StatsNoVerdict, Finished: p.Finished,
	}
	if row.PullRequest == "" {
		row.PullRequest = cut(model.PullRequestOf(p.Event, p.Ref), maxNumber)
	}

	days := newDays(row)
	ran := false
	for _, w := range p.Workflows {
		if !timed(w.Started, w.Finished) {
			continue
		}
		ran = true
		row.AgentS += max(w.Finished-w.Started, 0)
		days.add(&model.StatsDay{Scope: model.StatsWorkflows, Workflow: w.Name, Arch: cut(archOf(w), maxArch)},
			took(w.State, w.Started, w.Finished))
		for _, s := range w.Children {
			// a service, or a step detached, lasts as long as the others
			if !timed(s.Started, s.Finished) || s.State == model.StatusSkipped ||
				s.Type == model.StepTypeService || s.StallAfter == model.StallNever {
				continue
			}
			days.add(&model.StatsDay{Scope: model.StatsSteps(w.Name), Workflow: w.Name, Step: s.Name}, took(s.State, s.Started, s.Finished))
		}
	}

	// the outcome of the first run is the one people waited for, and saw: a
	// restart gives none
	if p.Parent == 0 && !row.Superseded && hasOutcome(p.Status) {
		if ran && (p.Event == model.EventPush || p.Event == model.EventPull) {
			row.VerdictS = max(p.Finished-max(p.Created, p.Reviewed), 0)
		}
		if p.Event == model.EventPush && repo.Branch != "" && p.Branch == repo.Branch {
			row.Trunk, row.Red = true, p.Status != model.StatusSuccess
		}
	}
	days.add(&model.StatsDay{Scope: model.StatsEvents, Event: p.Event}, run{seconds: row.AgentS, lasted: row.VerdictS})
	return row, days.rows()
}

// run is what a run took on agents, and how long it lasted for those who
// wait for it: noDuration for one that does not tell how long it takes.
type run struct{ seconds, lasted int64 }

const noDuration = model.StatsNoVerdict

// took is the run of a workflow or step that ended in the state: one stopped
// before its end does not tell how long it takes.
func took(state model.StatusValue, started, finished int64) run {
	r := run{seconds: max(finished-started, 0), lasted: noDuration} // the clocks of a server and an agent
	if state == model.StatusSuccess || state == model.StatusFailure {
		r.lasted = r.seconds
	}
	return r
}

func timed(started, finished int64) bool { return started > 0 && finished > 0 }

// hasOutcome tells that a pipeline of the status ended by itself.
func hasOutcome(s model.StatusValue) bool {
	switch s {
	case model.StatusSuccess, model.StatusFailure, model.StatusTimeout, model.StatusError:
		return true
	default:
		return false
	}
}

// days are the rows of a day a pipeline adds to, by key.
type days struct {
	of    *model.StatsPipeline
	byKey map[string]*model.StatsDay
}

func newDays(of *model.StatsPipeline) days {
	return days{of: of, byKey: make(map[string]*model.StatsDay)}
}

// add counts a run of the row's names.
func (d days) add(row *model.StatsDay, r run) {
	row.RepoID, row.Day = d.of.RepoID, d.of.Day
	row.Runs, row.AgentS = 1, r.seconds
	if d.of.Superseded {
		row.SupersededRuns, row.SupersededS = 1, r.seconds
	}
	if r.lasted != noDuration {
		h := model.Histogram{}
		h.Observe(r.lasted)
		row.Durations = h.Encode()
	}
	row.SetKey()
	key := row.Scope + "/" + row.KeyHash
	if was := d.byKey[key]; was != nil {
		was.Add(row)
		return
	}
	d.byKey[key] = row
}

func (d days) rows() []*model.StatsDay {
	rows := make([]*model.StatsDay, 0, len(d.byKey))
	for _, row := range d.byKey {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b *model.StatsDay) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.KeyHash, b.KeyHash))
	})
	return rows
}

// archOfPlatform is the architecture of the platform of an agent, linux/arm64.
func archOfPlatform(platform string) string {
	if parts := strings.Split(platform, "/"); len(parts) > 1 && parts[1] != "" {
		return parts[1]
	}
	return ArchUnknown
}

// titleOf is the first line of the title of a pipeline, or of its message.
func titleOf(p *model.Pipeline) string {
	title := p.Title
	if title == "" {
		title = p.Message
	}
	line, _, _ := strings.Cut(strings.TrimSpace(title), "\n")
	return strings.TrimSpace(line)
}

// cut cuts s to at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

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

package model

import (
	"fmt"
	"strings"
)

// MainBreakRuns are the runs of a default branch, at most, that are read to
// tell whether it is broken.
const MainBreakRuns = 20

// MainBreak is a default branch that is broken: its last run is red, and one
// before it since it was green failed one of the same steps. A single red run
// may be a flake.
type MainBreak struct {
	// Owner is who is to repair it, who pushed to it last: not always who broke
	// it, but somebody.
	Owner string
	// Since is when its last green run was made, or the oldest read: a pipeline
	// made before may have had none of it.
	Since int64
	// Failed are the steps its last run failed, by FailedStep.Key.
	Failed map[string]bool
}

// FailedStep is a step that failed, and not one whose failure is ignored.
type FailedStep struct {
	PipelineID int64             `xorm:"'pipeline_id'"`
	Workflow   string            `xorm:"'workflow'"`
	Environ    map[string]string `xorm:"json 'environ'"`
	Step       string            `xorm:"'step'"`
}

// Key names the step alike in every pipeline, by its workflow, of a matrix the
// one with the same variables.
func (s *FailedStep) Key() string {
	return fmt.Sprintf("%q %q %q", s.Workflow, s.Environ, s.Step)
}

// FailedByPipeline are the keys of the steps by their pipelines.
func FailedByPipeline(steps []*FailedStep) map[int64]map[string]bool {
	failed := make(map[int64]map[string]bool)
	for _, s := range steps {
		if failed[s.PipelineID] == nil {
			failed[s.PipelineID] = make(map[string]bool)
		}
		failed[s.PipelineID][s.Key()] = true
	}
	return failed
}

// RedRuns are the runs since the last green one, of those that ended green or
// red, the newest first.
func RedRuns(runs []*Pipeline) []*Pipeline {
	for i, p := range runs {
		if p.Status == StatusSuccess {
			return runs[:i]
		}
	}
	return runs
}

// NewMainBreak tells how a default branch is broken by its last runs that
// ended green or red, the newest first, MainBreakRuns at most, and the steps
// each of its RedRuns failed: nil when it is not, or nobody is to repair it.
func NewMainBreak(runs []*Pipeline, failed map[int64]map[string]bool) *MainBreak {
	red := RedRuns(runs)
	if len(red) < 2 { //nolint:mnd
		return nil
	}
	b := &MainBreak{Failed: failed[red[0].ID]}
	if len(red) < len(runs) {
		b.Since = runs[len(red)].Created
	} else if len(runs) == MainBreakRuns {
		b.Since = runs[len(runs)-1].Created
	}
	confirmed := false
	for i, p := range red {
		if i > 0 {
			for step := range failed[p.ID] {
				confirmed = confirmed || b.Failed[step]
			}
		}
		// a restart is no push, and a bot repairs nothing
		if b.Owner == "" && p.Parent == 0 && !strings.HasSuffix(p.Sender, "[bot]") {
			b.Owner = p.Sender
		}
	}
	if !confirmed || b.Owner == "" {
		return nil
	}
	return b
}

// Explains tells whether a red pipeline failed only what the default branch
// fails too, in a run that may have had that of it.
func (b *MainBreak) Explains(p *Pipeline, failed map[string]bool) bool {
	if b == nil || len(failed) == 0 || p.Created <= b.Since {
		return false
	}
	for step := range failed {
		if !b.Failed[step] {
			return false
		}
	}
	return true
}

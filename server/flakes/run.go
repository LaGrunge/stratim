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

package flakes

import (
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

// The longest texts kept, in characters: the columns of the store.
const (
	maxText   = 255
	maxCommit = 64
	maxNumber = 50
)

// runOf is a run of a workflow that ended, with those of its steps that failed
// or passed; its code, if that is known.
func runOf(p *model.Pipeline, w *model.Workflow, code string, known bool) *model.FlakeRun {
	pull := p.PullRequest
	if pull == "" {
		pull = model.PullRequestOf(p.Event, p.Ref)
	}
	run := &model.FlakeRun{Workflow: &model.FlakeWorkflow{
		WorkflowID: w.ID, RepoID: p.RepoID, Day: model.StatsDayOf(p.Created), Manual: p.Event == model.EventManual,
		NameHash: model.FlakeNameHash(w.Name), KeyHash: model.FlakeKeyHash(w.Name, w.Environ), Known: known, Code: code,
		PipelineID: p.ID, Number: p.Number, Parent: p.Parent, Event: p.Event, PullRequest: cut(pull, maxNumber),
		Branch: cut(p.Branch, maxText), Commit: cut(p.Commit, maxCommit), Started: w.Started, Finished: w.Finished,
	}}
	names := make(map[string]int, len(w.Children))
	for _, s := range w.Children {
		names[s.Name]++
	}
	for _, s := range w.Children {
		failed, ok := verdictOf(s)
		// two of one name cannot be told apart from one run to the next
		if !ok || names[s.Name] > 1 {
			continue
		}
		step := &model.FlakeStep{
			StepID: s.ID, Day: run.Workflow.Day, Manual: run.Workflow.Manual, Known: known, Failed: failed,
			WorkflowID: w.ID, RepoID: p.RepoID, Finished: s.Finished,
			Series: &model.FlakeSeries{
				RepoID: p.RepoID, KeyHash: model.FlakeKeyHash(w.Name, w.Environ, s.Name), Workflow: w.Name, Matrix: w.Environ, Step: s.Name,
			},
		}
		if s.Started > 0 {
			step.DurationS = max(s.Finished-s.Started, 0)
		}
		if step.Finished == 0 { // it could not run
			step.Finished = w.Finished
		}
		run.Steps = append(run.Steps, step)
	}
	run.Workflow.Verdicts = len(run.Steps)
	return run
}

// verdictOf tells whether the step failed, not ok if it did not end by itself:
// one killed, canceled or skipped, one that lasts as long as the others, and
// one whose failure is ignored, which nobody restarts for.
func verdictOf(s *model.Step) (failed, ok bool) {
	switch {
	case s.Type == model.StepTypeService, s.StallAfter == model.StallNever, s.Failure == model.FailureIgnore:
		return false, false
	case s.State == model.StatusSuccess:
		return false, true
	default:
		failed = summary.Failed(s.State)
		return failed, failed
	}
}

// codeOf is the model.BuiltCode of a run. Of one whose agent did not tell the
// commit it built, as none did before, the code is known only if its config
// shows that it was the pipeline's commit: the server's own clone, which
// takes that one, of a pull request too.
func (k *keeper) codeOf(p *model.Pipeline, w *model.Workflow, configs *configs) (code string, known bool, err error) {
	if w.BuiltCommit != "" {
		code, known = model.BuiltCode(p, w)
		return code, known, nil
	}
	if !utils.MatchImageDynamic(k.clonePlugin(), constant.TrustedClonePlugins...) || !clonedOnce(w) {
		return "", false, nil
	}
	plain, err := configs.plainClone(w.Name, len(p.Checkout) > 0)
	if err != nil || !plain {
		return "", false, err
	}
	built := *w
	built.BuiltCommit = p.Commit
	code, known = model.BuiltCode(p, &built)
	return code, known, nil
}

// clonedOnce tells that one step cloned, and passed.
func clonedOnce(w *model.Workflow) bool {
	clones, passed := 0, false
	for _, s := range w.Children {
		if s.Type == model.StepTypeClone {
			clones++
			passed = s.State == model.StatusSuccess
		}
	}
	return clones == 1 && passed
}

// configs are the configs of a pipeline, read once asked for.
type configs struct {
	store      Store
	pipelineID int64
	read       bool
	plain      map[string]clone
}

// clone is what the config of a workflow tells of its clone.
type clone struct{ plain, checkouts bool }

// plainClone tells whether the config of the workflow leaves the clone to the
// server. It does not for a config that is gone, or does not parse as it is
// stored; nor for one that checks out other repos whose revisions the pipeline
// does not have.
func (c *configs) plainClone(workflow string, checkouts bool) (bool, error) {
	if !c.read {
		stored, err := c.store.ConfigsForPipeline(c.pipelineID)
		if err != nil {
			return false, err
		}
		c.read, c.plain = true, make(map[string]clone, len(stored))
		for _, config := range stored {
			_, twice := c.plain[config.Name]
			parsed, err := yaml.ParseBytes(config.Data)
			if twice || err != nil {
				c.plain[config.Name] = clone{}
				continue
			}
			c.plain[config.Name] = clone{
				plain: len(parsed.Clone.ContainerList) == 0 && !parsed.SkipClone, checkouts: len(parsed.Checkout) > 0,
			}
		}
	}
	of := c.plain[workflow]
	return of.plain && (!of.checkouts || checkouts), nil
}

// cut cuts s to at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

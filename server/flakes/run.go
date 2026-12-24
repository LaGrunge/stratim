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
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
// or passed; its code, if that is known, and what it was asked to do.
func (k *keeper) runOf(of *told, w *model.Workflow) (*model.FlakeRun, error) {
	p := of.pipeline
	configs, err := of.configs()
	if err != nil {
		return nil, err
	}
	code, known := k.codeOf(p, w, configs)
	conditions, told := conditionsOf(p, configs)
	if !told {
		code, known = "", false
	}
	parent, err := of.restarted(w)
	if err != nil {
		return nil, err
	}
	pull := p.PullRequest
	if pull == "" {
		pull = model.PullRequestOf(p.Event, p.Ref)
	}
	run := &model.FlakeRun{Workflow: &model.FlakeWorkflow{
		WorkflowID: w.ID, RepoID: p.RepoID, Day: model.StatsDayOf(p.Created), Manual: p.Event == model.EventManual,
		NameHash: model.FlakeNameHash(w.Name), KeyHash: model.FlakeRunKey(w.Name, w.Environ, conditions), Known: known, Code: code,
		PipelineID: p.ID, Number: p.Number, Parent: parent, Event: p.Event, PullRequest: cut(pull, maxNumber),
		Branch: cut(p.Branch, maxText), Commit: cut(p.Commit, maxCommit), Started: w.Started, Finished: w.Finished,
	}}
	names := make(map[string]int, len(w.Children))
	for _, s := range w.Children {
		names[s.Name]++
	}
	for _, s := range w.Children {
		failed, ok := verdictOf(w, s)
		// two of one name cannot be told apart from one run to the next
		if !ok || names[s.Name] > 1 || mayBeDetached(w, s, configs) {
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
			step.DurationS = max(s.CommandsEnd()-s.Started, 0)
		}
		if step.Finished == 0 { // it could not run
			step.Finished = w.Finished
		}
		run.Steps = append(run.Steps, step)
	}
	run.Workflow.Verdicts = len(run.Steps)
	return run, nil
}

// verdictOf tells whether the step of the workflow failed, not ok if it did not
// end by itself: one killed, canceled or skipped, one the end of the workflow
// cut, one that lasts as long as the others, one that did not pass for its after, and one whose failure is ignored,
// which nobody restarts for.
func verdictOf(w *model.Workflow, s *model.Step) (failed, ok bool) {
	switch {
	case s.FailedPart() == model.PartAfter: // its commands passed, and it is to run again
		return false, false
	case s.Daemon(), s.Failure == model.FailureIgnore:
		return false, false
	case s.State == model.StatusSuccess:
		return false, !maybeCut(w, s)
	case s.State == model.StatusTimeout:
		own := ownTimeout(s)
		return own, own
	default:
		failed = summary.Failed(s.State)
		return failed, failed
	}
}

// maybeCut tells a success that may be none: a step left running by a workflow
// that was stopped, or broke, was once told to have passed, as of its end.
func maybeCut(w *model.Workflow, s *model.Step) bool {
	switch {
	case w.State == model.StatusKilled, w.State == model.StatusTimeout, w.State == model.StatusError, w.Error != "":
		return s.Finished == w.Finished
	default:
		return false
	}
}

// ownTimeout tells a step that ran longer than its own timeout from one the
// timeout of its workflow stopped, which tells nothing of the step. That of an
// on_finish step may be what was left to all of them.
func ownTimeout(s *model.Step) bool {
	return !s.Finalizer && s.ExitCode == pipeline_errors.TimeoutExitCode && strings.Contains(s.Error, "step timed out")
}

// mayBeDetached tells a step that may have been detached, unless its own row
// tells it was not: the server did not store it before the time it stored the
// commit a workflow built.
func mayBeDetached(w *model.Workflow, s *model.Step, configs *configs) bool {
	if w.BuiltCommit != "" || s.Type == model.StepTypeClone {
		return false
	}
	detached, found := configs.of(w.Name).steps[s.Name]
	return detached || !found
}

// codeOf is the model.BuiltCode of a run. Of one whose agent did not tell the
// commit it built, as none did before, the code is known only if its config
// shows that it was the pipeline's commit: the server's own clone, which
// takes that one, of a pull request too.
func (k *keeper) codeOf(p *model.Pipeline, w *model.Workflow, configs *configs) (code string, known bool) {
	if w.BuiltCommit != "" {
		return model.BuiltCode(p, w)
	}
	if !utils.MatchImageDynamic(k.clonePlugin(), constant.TrustedClonePlugins...) || !clonedOnce(w) {
		return "", false
	}
	// not one that checks out other repos whose revisions the pipeline does
	// not have
	if of := configs.of(w.Name); !of.plainClone || of.checkouts && len(p.Checkout) == 0 {
		return "", false
	}
	built := *w
	built.BuiltCommit = p.Commit
	return model.BuiltCode(p, &built)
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

// conditionsOf is what the workflows of a pipeline were asked to do, but for
// the code: their configs as stored, the variables of the run and what it
// deploys. A restart nobody changed has the same. It is not told without a
// config stored. All configs are of it, not only that of the workflow: one
// written in jsonnet may import any other.
func conditionsOf(p *model.Pipeline, configs *configs) (conditions string, told bool) {
	if len(configs.stored) == 0 {
		return "", false
	}
	files := make([][2]string, 0, len(configs.stored))
	for _, config := range configs.stored {
		sum := sha256.Sum256(config.Data)
		files = append(files, [2]string{config.Name, hex.EncodeToString(sum[:])})
	}
	slices.SortFunc(files, func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	variables := p.AdditionalVariables
	if len(variables) == 0 {
		variables = nil // none, stored one way or the other
	}
	// JSON keeps the values apart, and sorts the variables
	text, err := json.Marshal(struct {
		Files                [][2]string
		Variables            map[string]string
		DeployTo, DeployTask string
	}{files, variables, p.DeployTo, p.DeployTask})
	return string(text), err == nil
}

// told is what is read of a pipeline for its workflows, once asked for.
type told struct {
	store    Store
	pipeline *model.Pipeline
	read     *configs
	parent   *model.Pipeline
}

func (t *told) configs() (*configs, error) {
	if t.read == nil {
		stored, err := t.store.ConfigsForPipeline(t.pipeline.ID)
		if err != nil {
			return nil, err
		}
		t.read = &configs{stored: stored}
	}
	return t.read, nil
}

// restarted is the number of the pipeline with the run of the workflow that
// this one restarted, 0 if none: that restarted, or the one it took the
// workflow over from.
func (t *told) restarted(w *model.Workflow) (int64, error) {
	number := t.pipeline.Parent
	if number == 0 {
		return 0, nil
	}
	if t.parent == nil {
		parent, err := t.store.GetPipelineNumber(&model.Repo{ID: t.pipeline.RepoID}, number)
		if err != nil && !errors.Is(err, types.ErrRecordNotExist) {
			return 0, err
		}
		if err != nil { // deleted since
			parent = new(model.Pipeline)
		}
		t.parent = parent
	}
	for _, r := range t.parent.ReusedWorkflows {
		if r.PipelineNumber != 0 && r.Name == w.Name && maps.Equal(r.Environ, w.Environ) {
			return r.PipelineNumber, nil
		}
	}
	return number, nil
}

// configs are the configs of a pipeline as stored, parsed once asked for.
type configs struct {
	stored []*model.Config
	parsed map[string]config
}

// config is what the config of a workflow tells of its steps; nothing, if it is
// gone or does not parse as it is stored.
type config struct {
	// plainClone: it leaves the clone to the server.
	plainClone bool
	checkouts  bool
	// steps tells of each step whether it is detached.
	steps map[string]bool
}

func (c *configs) of(workflow string) config {
	if c.parsed == nil {
		c.parsed = make(map[string]config, len(c.stored))
		for _, stored := range c.stored {
			name := builder.SanitizePath(stored.Name)
			_, twice := c.parsed[name]
			parsed, err := yaml.ParseBytes(stored.Data)
			if twice || err != nil {
				c.parsed[name] = config{}
				continue
			}
			of := config{
				plainClone: len(parsed.Clone.ContainerList) == 0 && !parsed.SkipClone, checkouts: len(parsed.Checkout) > 0,
				steps: make(map[string]bool, len(parsed.Steps.ContainerList)),
			}
			for _, s := range parsed.Steps.ContainerList {
				of.steps[s.Name] = of.steps[s.Name] || s.Detached
			}
			c.parsed[name] = of
		}
	}
	return c.parsed[workflow]
}

// cut cuts s to at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

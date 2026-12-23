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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ranWorkflow is a workflow that is part of the outcome of a pipeline,
// together with the number of the pipeline it ran in.
type ranWorkflow struct {
	ID             int64
	Name           string
	Environ        map[string]string
	AxisID         int
	State          model.StatusValue
	PipelineNumber int64
	// Live: it has not ended, and its pipeline was not canceled: it runs on
	// there.
	Live bool
	// AwaitsRerun and SupersededBy are those of the reused workflow and of the
	// workflow.
	AwaitsRerun  bool
	SupersededBy int64
	// Gone: it was deleted with its pipeline.
	Gone bool
}

func (w ranWorkflow) key() string {
	return workflowKey(w.Name, w.Environ)
}

// outcome is what the workflow counts as, see model.ReusedWorkflow.Outcome.
func (w ranWorkflow) outcome() model.StatusValue { return w.reused().Outcome() }

func (w ranWorkflow) reused() *model.ReusedWorkflow {
	return &model.ReusedWorkflow{State: w.State, AwaitsRerun: w.AwaitsRerun}
}

// effectiveWorkflows returns the workflows that make up the outcome of a
// pipeline: its own workflows and, for a partial restart, the ones it took
// over, which were recorded when it was created. Their states are read again
// only of those not ended then, so deleting an earlier pipeline of a restart
// chain changes nothing once it ended.
func effectiveWorkflows(_store store.Store, pipeline *model.Pipeline) ([]ranWorkflow, error) {
	workflows, err := _store.WorkflowList(pipeline)
	if err != nil {
		return nil, err
	}

	effective := make([]ranWorkflow, 0, len(workflows)+len(pipeline.ReusedWorkflows))
	covered := make(map[string]struct{})
	for _, wf := range workflows {
		w := ranWorkflow{
			ID: wf.ID, Name: wf.Name, Environ: wf.Environ, AxisID: wf.AxisID,
			State: wf.State, PipelineNumber: pipeline.Number,
			Live:         wf.Running() && !canceled(pipeline),
			SupersededBy: wf.SupersededBy,
		}
		covered[w.key()] = struct{}{}
		effective = append(effective, w)
	}
	taken, err := refreshReused(_store, pipeline.ReusedWorkflows)
	if err != nil {
		return nil, err
	}
	// each may have been restarted since, one that passed too, as a dependent
	var ended []int64
	for _, r := range taken.workflows {
		if _, ok := taken.supersededBy[r.WorkflowID]; !ok && r.WorkflowID != 0 {
			ended = append(ended, r.WorkflowID)
		}
	}
	if len(ended) > 0 {
		rows, err := _store.WorkflowsByID(ended...)
		if err != nil {
			return nil, err
		}
		for id, row := range rows {
			taken.supersededBy[id] = row.SupersededBy
		}
	}
	for _, r := range taken.workflows {
		supersededBy, exists := taken.supersededBy[r.WorkflowID]
		w := ranWorkflow{
			ID: r.WorkflowID, Name: r.Name, Environ: r.Environ, AxisID: r.AxisID,
			State: r.State, PipelineNumber: r.PipelineNumber,
			Live: taken.live[r.WorkflowID], AwaitsRerun: r.AwaitsRerun,
			SupersededBy: supersededBy, Gone: !exists,
		}
		if _, ok := covered[w.key()]; ok {
			continue
		}
		covered[w.key()] = struct{}{}
		effective = append(effective, w)
	}
	return effective, nil
}

// canceled reports whether the pipeline was canceled: its workflows not ended
// are being stopped.
func canceled(pipeline *model.Pipeline) bool {
	return pipeline.CancelInfo != nil || pipeline.Status == model.StatusKilled || pipeline.Status == model.StatusCanceled
}

// takenOver are the workflows a pipeline took over, as they are now.
type takenOver struct {
	workflows []*model.ReusedWorkflow
	changed   bool  // a state is not the one recorded
	running   bool  // one has not ended
	finished  int64 // the latest end of those read
	// live, by workflow id, are the ones that run on in their pipeline, and
	// supersededBy which pipeline restarted it: of those that had not ended
	// when recorded only.
	live         map[int64]bool
	supersededBy map[int64]int64
}

// refreshReused reads the workflows recorded as not ended again; the others
// stay as recorded. One that is gone, its pipeline deleted, counts as killed,
// and one skipped by the cancel of its pipeline as canceled: neither passed.
func refreshReused(_store store.Store, reused []*model.ReusedWorkflow) (takenOver, error) {
	t := takenOver{workflows: reused, live: make(map[int64]bool), supersededBy: make(map[int64]int64)}
	var ids []int64
	for _, r := range reused {
		if !r.State.IsDone() {
			ids = append(ids, r.WorkflowID)
		}
	}
	if len(ids) == 0 {
		return t, nil
	}
	rows, err := _store.WorkflowsByID(ids...)
	if err != nil {
		return t, err
	}
	pipelines := make(map[int64]bool) // whether each was canceled
	ownerCanceled := func(id int64) (bool, error) {
		if was, ok := pipelines[id]; ok {
			return was, nil
		}
		p, err := _store.GetPipeline(id)
		if errors.Is(err, types.ErrRecordNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		pipelines[id] = canceled(p)
		return pipelines[id], nil
	}

	t.workflows = slices.Clone(reused)
	for i, r := range reused {
		if r.State.IsDone() {
			continue
		}
		now := *r
		if row := rows[r.WorkflowID]; row == nil {
			now.State = model.StatusKilled
		} else {
			now.State = row.State
			t.finished = max(t.finished, row.Finished)
			t.supersededBy[row.ID] = row.SupersededBy
			if row.Running() || row.State == model.StatusSkipped {
				was, err := ownerCanceled(row.PipelineID)
				if err != nil {
					return t, err
				}
				t.live[row.ID] = row.Running() && !was
				if was && row.State == model.StatusSkipped {
					now.State = model.StatusCanceled
				}
			}
		}
		t.running = t.running || !now.State.IsDone()
		if now.State != r.State {
			t.changed = true
			t.workflows[i] = &now
		}
	}
	return t, nil
}

// workflowKey identifies a workflow, or one variant of a matrix workflow,
// across the pipelines of a restart chain: its name and its matrix axis pairs
// sorted by key, each quoted, so no value can make two keys collide.
func workflowKey(name string, environ map[string]string) string {
	var key strings.Builder
	key.WriteString(strconv.Quote(name))
	for _, k := range slices.Sorted(maps.Keys(environ)) {
		key.WriteString(" " + strconv.Quote(k) + "=" + strconv.Quote(environ[k]))
	}
	return key.String()
}

// restartPlan is what a partial restart does with each workflow, decided once
// the config it runs with is parsed.
type restartPlan struct {
	// rerun holds the keys of the items that run again.
	rerun map[string]struct{}
	// reused are the workflows of the new config that are not run again,
	// with where they ran.
	reused []*model.ReusedWorkflow
	// depStatus holds per rerun workflow name the state of its dependencies
	// that are not run again, keyed by their workflow ID, see pipelineTasks.
	depStatus map[string]map[string]model.StatusValue
	// awaiting are the names of the reused workflows that await a rerun of
	// their own, see model.ReusedWorkflow.AwaitsRerun.
	awaiting []string
}

// planRestart decides which items of the parsed config a partial restart runs
// again, given the effective workflows of the pipeline it restarts:
//   - the workflows that did not pass: failed, errored, timed out or killed
//     ones, and skipped ones, as canceling a pipeline skips all workflows that
//     did not start yet; and the ones of a canceled pipeline still running
//     their finalizers. Matrix variants are matched one by one.
//   - the workflows that did not exist when the pipeline ran, as they never
//     passed.
//   - every workflow depending on a rerun one, directly or transitively, in
//     the dependency graph of the parsed config. All of its variants are
//     rerun, as depends_on refers to a workflow by name.
//
// But a workflow that runs on in its pipeline (live) is taken over, never run
// twice; and one that depends on a live one, directly or transitively, cannot
// run yet: it is taken over too, awaiting its rerun if it depends on one that
// runs again or did not pass.
//
// The other items are reused. Workflows of the old pipeline that are not in
// the parsed config any more are neither rerun nor reused.
//
// A workflow variant is identified by its name and matrix axis (workflowKey)
// throughout: two items of the config with the same identity are an error, as
// they could not be told apart in an earlier or a later pipeline.
func planRestart(old []ranWorkflow, items []*builder.Item) (*restartPlan, error) {
	oldByKey := make(map[string]ranWorkflow, len(old))
	for _, wf := range old {
		oldByKey[wf.key()] = wf
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("the config has workflow %q twice with the same matrix values", item.Workflow.Name)
		}
		seen[key] = struct{}{}
	}

	skipDoomed(old, oldByKey, items)

	plan := &restartPlan{
		rerun:     make(map[string]struct{}),
		depStatus: make(map[string]map[string]model.StatusValue),
	}
	// affected are the items to run again, live ones included if they depend on
	// one; names has their names, for their dependents
	affected, names := make(map[string]struct{}), make(map[string]struct{})
	// held are the names of the workflows not to be waited for in the new
	// pipeline: live, or awaiting
	held := make(map[string]struct{})
	for _, item := range items {
		key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
		wf, existed := oldByKey[key]
		if wf.Live {
			held[item.Workflow.Name] = struct{}{}
			if wf.AwaitsRerun {
				// since an earlier restart: it will be skipped where it is, or
				// runs on what failed there
				affected[key] = struct{}{}
				names[item.Workflow.Name] = struct{}{}
			}
			continue
		}
		if !existed || wf.State != model.StatusSuccess || wf.AwaitsRerun {
			affected[key] = struct{}{}
			names[item.Workflow.Name] = struct{}{}
		}
	}

	// the dependents, in the graph of the config that runs now
	for changed := true; changed; {
		changed = false
		for _, item := range items {
			key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
			if _, ok := affected[key]; ok || !dependsOnAny(item, names) {
				continue
			}
			affected[key] = struct{}{}
			names[item.Workflow.Name] = struct{}{}
			changed = true
		}
	}

	awaiting := make(map[string]struct{})
	for changed := true; changed; {
		changed = false
		for _, item := range items {
			key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
			if _, ok := affected[key]; !ok {
				continue
			}
			if _, ok := awaiting[key]; ok {
				continue
			}
			if oldByKey[key].Live || dependsOnAny(item, held) {
				awaiting[key] = struct{}{}
				held[item.Workflow.Name] = struct{}{}
				plan.awaiting = append(plan.awaiting, item.Workflow.Name)
				changed = true
			}
		}
	}
	for key := range affected {
		if _, ok := awaiting[key]; !ok {
			plan.rerun[key] = struct{}{}
		}
	}

	reusedByName := make(map[string][]ranWorkflow)
	for _, item := range items {
		key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
		if _, ok := plan.rerun[key]; ok {
			continue
		}
		wf, existed := oldByKey[key]
		if !existed { // new in the config, it could not run yet
			wf = ranWorkflow{Name: item.Workflow.Name, Environ: item.Workflow.Environ, State: model.StatusSkipped}
		}
		_, awaits := awaiting[key]
		plan.reused = append(plan.reused, &model.ReusedWorkflow{
			Name:        wf.Name,
			Environ:     wf.Environ,
			AwaitsRerun: awaits,
			// the position in this config's matrix, like the forge status
			// of the variant in this pipeline
			AxisID:         item.Workflow.AxisID,
			PipelineNumber: wf.PipelineNumber,
			WorkflowID:     wf.ID,
			State:          wf.State,
		})
		reusedByName[wf.Name] = append(reusedByName[wf.Name], wf)
	}

	for _, item := range items {
		if _, ok := plan.rerun[workflowKey(item.Workflow.Name, item.Workflow.Environ)]; !ok {
			continue
		}
		for _, dep := range item.DependsOn {
			for _, wf := range reusedByName[dep.Name] {
				if plan.depStatus[item.Workflow.Name] == nil {
					plan.depStatus[item.Workflow.Name] = make(map[string]model.StatusValue)
				}
				plan.depStatus[item.Workflow.Name][fmt.Sprint(wf.ID)] = wf.State
			}
		}
	}

	return plan, nil
}

// skipDoomed takes the workflows still pending in their pipeline that will
// never run there for skipped, not live: all they depend on ended, and not so
// that they run. The queue tells so only once an agent asks for work, which
// may be long after, when all are busy.
func skipDoomed(old []ranWorkflow, byKey map[string]ranWorkflow, items []*builder.Item) {
	for changed := true; changed; {
		changed = false
		for _, item := range items {
			key := workflowKey(item.Workflow.Name, item.Workflow.Environ)
			wf := byKey[key]
			if !wf.Live || wf.State != model.StatusPending || len(item.DependsOn) == 0 {
				continue
			}
			task := model.Task{RunOn: item.RunsOn, DepStatus: make(map[string]model.StatusValue)}
			known := true
			for _, dep := range item.DependsOn {
				found := false
				for _, o := range old {
					if o.Name != dep.Name {
						continue
					}
					o = byKey[o.key()]
					found = true
					// one of another pipeline is not what its queue waits for
					known = known && !o.Live && o.State.IsDone() && o.PipelineNumber == wf.PipelineNumber
					task.DepStatus[o.key()] = o.State
				}
				known = known && found
			}
			if known && !task.ShouldRun() {
				wf.Live, wf.State = false, model.StatusSkipped
				byKey[key] = wf
				changed = true
			}
		}
	}
}

// awaitingWarning tells the workflows that await a rerun of their own; nil
// for none.
func (p *restartPlan) awaitingWarning() *pipeline_errors.PipelineError {
	if len(p.awaiting) == 0 {
		return nil
	}
	return &pipeline_errors.PipelineError{
		Type:      pipeline_errors.PipelineErrorTypeGeneric,
		IsWarning: true,
		Message: fmt.Sprintf("not run again yet, as they wait for workflows still running in the pipeline restarted: %s. Restart the failed workflows once more when this pipeline ended",
			strings.Join(slices.Compact(slices.Sorted(slices.Values(p.awaiting))), ", ")),
	}
}

// dependsOnAny reports whether the item depends on a workflow with one of the
// names.
func dependsOnAny(item *builder.Item, names map[string]struct{}) bool {
	for _, dep := range item.DependsOn {
		if _, ok := names[dep.Name]; ok {
			return true
		}
	}
	return false
}

// filter keeps the items that run again. The queue only links the tasks of
// the kept items, so the dependencies on reused workflows are gated on
// depStatus instead.
func (p *restartPlan) filter(items []*builder.Item) []*builder.Item {
	return slices.DeleteFunc(slices.Clone(items), func(item *builder.Item) bool {
		_, ok := p.rerun[workflowKey(item.Workflow.Name, item.Workflow.Environ)]
		return !ok
	})
}

// errCannotRestart is a restart of the failed workflows whose config parsed
// but leaves nothing it can run: the restarted pipeline ends with the cause
// as its error and is returned, not failed.
type errCannotRestart struct{ cause error }

func (e *errCannotRestart) Error() string { return e.cause.Error() }

// createPartialRestartItems is createPipelineItems for a restart of the failed
// workflows of a pipeline whose effective workflows are old: it plans the
// restart on the parsed config (see planPartialRestart), records the reused
// workflows with the pipeline and persists the workflows that run again. It
// returns them with the state of their dependencies that do not run again,
// for the queue tasks. Its errors are those of createPipelineItems, and an
// *errCannotRestart when there is nothing to run.
func createPartialRestartItems(ctx context.Context, forge forge.Forge, store store.Store,
	pipeline *model.Pipeline, user *model.User, repo *model.Repo,
	yamls []*forge_types.FileMeta, envs map[string]string, old []ranWorkflow,
) (_ *model.Pipeline, _ []*builder.Item, _ map[string]map[string]model.StatusValue, parseErr, err error) {
	items, depStatus, parseErr, planErr := planPartialRestart(ctx, forge, store, pipeline, user, repo, yamls, envs, old)
	switch {
	case pipeline_errors.HasBlockingErrors(parseErr):
		return pipeline, nil, nil, parseErr, nil
	case planErr != nil:
		return pipeline, nil, nil, parseErr, &errCannotRestart{cause: planErr}
	case len(items) == 0:
		return pipeline, nil, nil, parseErr, &errCannotRestart{cause: errors.New("none of the failed workflows is part of the pipeline config anymore")}
	}

	// record what was taken over, for the API and for a restart of this one
	if err := store.UpdatePipeline(pipeline); err != nil {
		return pipeline, nil, nil, parseErr, fmt.Errorf("save the reused workflows: %w", err)
	}
	saved, err := persistPipelineItems(store, pipeline, repo, items, false)
	if err != nil {
		return pipeline, nil, nil, parseErr, err
	}
	return saved, items, depStatus, parseErr, nil
}

// planPartialRestart parses the config of a restart of the failed workflows
// of a pipeline whose effective workflows are old, and plans it: it returns
// the items that run again and the state of their dependencies that do not
// (see pipelineTasks), and records the reused workflows on the pipeline.
//
// The config is parsed twice: once to plan, and again with the reused
// workflows known to the pipeline, so it sees CI_PIPELINE_REUSED_WORKFLOWS.
// The second parse decides what runs. Like parsePipeline, it returns the
// diagnostics of the config as parseErr; planErr is a config the restart
// can't be planned for.
func planPartialRestart(ctx context.Context, forge forge.Forge, store store.Store,
	pipeline *model.Pipeline, user *model.User, repo *model.Repo,
	yamls []*forge_types.FileMeta, envs map[string]string, old []ranWorkflow,
) (items []*builder.Item, depStatus map[string]map[string]model.StatusValue, parseErr, planErr error) {
	items, parseErr = parsePipeline(ctx, forge, store, pipeline, user, repo, yamls, envs)
	if pipeline_errors.HasBlockingErrors(parseErr) {
		return nil, nil, parseErr, nil
	}
	first, err := planRestart(old, items)
	if err != nil {
		return nil, nil, parseErr, err
	}
	pipeline.ReusedWorkflows = first.reused

	items, parseErr = parsePipeline(ctx, forge, store, pipeline, user, repo, yamls, envs)
	if pipeline_errors.HasBlockingErrors(parseErr) {
		return nil, nil, parseErr, nil
	}
	plan, err := planRestart(old, items)
	if err != nil {
		return nil, nil, parseErr, err
	}
	if !slices.EqualFunc(plan.reused, first.reused, sameReusedWorkflow) {
		// only if the workflows of the config depend on the variable itself
		log.Warn().Str("repo", repo.FullName).Int64("pipeline", pipeline.Number).
			Msg("the workflows of the config depend on CI_PIPELINE_REUSED_WORKFLOWS, which may not match the workflows that run")
	}
	pipeline.ReusedWorkflows = plan.reused
	if w := plan.awaitingWarning(); w != nil {
		pipeline.Errors = append(pipeline.Errors, w)
	}
	return plan.filter(items), plan.depStatus, parseErr, nil
}

func sameReusedWorkflow(a, b *model.ReusedWorkflow) bool {
	return a.Name == b.Name && a.AxisID == b.AxisID && maps.Equal(a.Environ, b.Environ) &&
		a.PipelineNumber == b.PipelineNumber && a.WorkflowID == b.WorkflowID
}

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

package outputs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/ran"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// How long after the end of a step its files are waited for by one that has
	// them as input.
	inputWait = proto.InputWait
	// How long one call of Inputs waits of that, and how often it looks.
	inputHold  = 20 * time.Second
	inputLooks = time.Second
	// The files of a page: with a link each they are one message.
	inputFiles = 500
	// GetsOfAgent are the most reads of inputs through the server of an agent at
	// a time: others wait.
	GetsOfAgent = PutsOfAgent
)

// Input is an input the config of a step has: an output of another.
type Input struct {
	Step, Output string
	// Workflow is that of the Step, "" for the one of the step that has the
	// input, and Environ tells which of its matrix.
	Workflow string
	Environ  map[string]string
	// Dir is the working directory of the workflow, and Path the one the files
	// are put in, both relative to the base of the workspace. Without a Path they
	// are where they were.
	Path, Dir string
	// InWorkspace tells that the files are where they are to be already.
	InWorkspace bool
}

// ErrNoFiles are the files of an input that are not kept any more.
var ErrNoFiles = errors.New("the files of the input are not kept any more")

// Inputs tells where the inputs of the step are from, each kept from then on:
// asked again it is the same. An output its agent still sends it waits for, but
// not long: it gives its name then, and no inputs. That it is waited for is kept
// for people to see.
func (s *Service) Inputs(ctx context.Context, step Step) (inputs []*model.StepInput, waitsFor string, err error) {
	if !step.Workflow.Running() {
		return nil, "", fmt.Errorf("%w: its workflow ended", ErrOver)
	}
	if step.Inputs == nil {
		return nil, "", nil
	}
	declared, err := step.Inputs()
	if err != nil || len(declared) == 0 {
		return nil, "", err
	}
	had, err := s.store.InputsOfStep(step.ID)
	if err != nil {
		return nil, "", err
	}
	if err := s.recheck(ctx, step, had); err != nil {
		return nil, "", err
	}
	timeout := time.NewTimer(inputHold)
	defer timeout.Stop()
	look := &looker{Service: s, step: step, steps: ran.New(s.steps), outputs: make(map[int64][]*model.StepOutput)}
	for {
		found, waitsFor, err := look.inputs(declared, had)
		if err != nil {
			return nil, "", err
		}
		if len(found) > 0 || waitsFor == "" {
			if had, err = s.store.InputsKeep(ctx, step.ID, step.Attempt, found); err != nil {
				return nil, "", overOf(err)
			}
		}
		if waitsFor == "" {
			return had, "", nil
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-timeout.C:
			return nil, waitsFor, nil
		case <-time.After(inputLooks):
		}
	}
}

// overOf is the error of a write about a step for its agent.
func overOf(err error) error {
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		return fmt.Errorf("%w: it was deleted", ErrOver)
	case errors.Is(err, types.ErrStepAttemptOver):
		return fmt.Errorf("%w: %w", ErrOver, err)
	}
	return err
}

// recheck fails those of the inputs, found before, whose files are gone since.
func (s *Service) recheck(ctx context.Context, step Step, inputs []*model.StepInput) error {
	var gone []*model.InputResult
	for _, in := range inputs {
		if in.State != model.InputPending {
			continue
		}
		o, err := s.outputOf(in)
		if err != nil {
			return err
		}
		if reason := s.lack(o); reason != "" {
			gone = append(gone, &model.InputResult{Position: in.Position, State: model.InputFailed, Reason: reason})
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return overOf(s.store.InputsSettle(ctx, step.ID, step.Attempt, gone, s.now().Unix()))
}

// outputOf is the output an input is tied to, nil if it was deleted.
func (s *Service) outputOf(in *model.StepInput) (*model.StepOutput, error) {
	o, err := s.store.OutputGet(in.OutputID)
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, nil //nolint:nilnil // see above
	}
	return o, err
}

// lack tells why there are no files of an output that is told of; "" if there
// are.
func (s *Service) lack(o *model.StepOutput) string {
	switch {
	case o == nil:
		return "the pipeline that made it was deleted"
	case o.State == model.OutputEmpty:
		return "the step left no files for it"
	case o.State == model.OutputSkipped:
		return "it is not kept after the outcome the step had"
	case o.State != model.OutputKept:
		return "its files could not be kept: " + o.Reason
	case o.Expires <= s.now().Unix():
		return fmt.Sprintf("its files expired on %s: restart the whole pipeline to make them again",
			time.Unix(o.Expires, 0).UTC().Format("2006-01-02 15:04 UTC"))
	}
	return ""
}

// looker looks for the inputs of a step, reading once what several are of and
// again what is waited for.
type looker struct {
	*Service
	step      Step
	workflows []*model.Workflow
	steps     *ran.Steps
	outputs   map[int64][]*model.StepOutput // by the step
}

// inputs finds those of the declared inputs the step has not yet, or waits for. It
// gives those that are not as they were, and the name of the first to wait for.
func (l *looker) inputs(declared []*Input, had []*model.StepInput) (found []*model.StepInput, waitsFor string, err error) {
	waiting := make(map[int64]bool) // the steps whose outputs are read again
	for i, in := range declared {
		var was *model.StepInput
		if at := slices.IndexFunc(had, func(h *model.StepInput) bool { return h.Position == i }); at >= 0 {
			if was = had[at]; was.State != model.InputWaiting {
				continue
			}
		}
		row, err := l.input(in)
		if err != nil {
			return nil, "", err
		}
		row.Position = i
		if row.State == model.InputWaiting {
			waiting[row.FromStepID] = true
			if waitsFor == "" {
				waitsFor = fmt.Sprintf("%s/%s of workflow %s", in.Step, in.Output, row.FromWorkflow)
			}
			if was != nil {
				continue
			}
		}
		found = append(found, row)
	}
	for step := range waiting {
		delete(l.outputs, step)
	}
	return found, waitsFor, nil
}

func (l *looker) outputsOf(step int64) ([]*model.StepOutput, error) {
	if outputs, read := l.outputs[step]; read {
		return outputs, nil
	}
	outputs, err := l.store.OutputsOfStep(step)
	if err == nil {
		l.outputs[step] = outputs
	}
	return outputs, err
}

// input finds an input. One whose files are still sent has the state waiting.
func (l *looker) input(in *Input) (*model.StepInput, error) {
	now := l.now()
	row := &model.StepInput{
		PipelineID: l.step.PipelineID, StepID: l.step.ID, Name: in.Output, FromWorkflow: in.Workflow, FromStep: in.Step,
		State: model.InputFailed, Created: now.Unix(), Updated: now.Unix(),
	}
	if in.Workflow == "" {
		row.FromWorkflow = l.step.Workflow.Name
	}
	workflow, number, reason, err := l.workflow(in)
	if err != nil {
		return nil, err
	}
	row.FromPipeline = number
	if workflow == nil {
		row.Reason = reason
		return row, nil
	}
	from, err := l.steps.Find(workflow, number, in.Step)
	if err != nil {
		return nil, err
	}
	if from == nil {
		row.FromPipelineID = workflow.PipelineID
		row.Reason = "the workflow ran without the step"
		return row, nil
	}
	row.FromPipelineID, row.FromPipeline = from.PipelineID, from.PipelineNumber
	row.FromStepID, row.FromAttempt = from.ID, from.Attempt
	outputs, err := l.outputsOf(from.ID)
	if err != nil {
		return nil, err
	}
	var o *model.StepOutput
	for _, made := range outputs {
		if made.Name == in.Output && made.Attempt == from.Attempt {
			o = made
		}
	}
	if in.InWorkspace {
		row.State = model.InputLocal
		if o != nil {
			row.OutputID = o.ID
		}
		return row, nil
	}
	switch {
	case from.State == model.StatusSkipped || from.State == model.StatusCanceled:
		row.Reason = "the step did not run"
		return row, nil
	case o == nil:
		row.Reason = "the server was not told of it"
		return row, nil
	case o.State == model.OutputPending:
		ended := max(from.Finished, workflow.Finished)
		if ended == 0 || now.Before(time.Unix(ended, 0).Add(inputWait)) {
			row.State = model.InputWaiting
			return row, nil
		}
		row.OutputID = o.ID
		row.Reason = fmt.Sprintf("the agent of the step did not send its files within %d minutes", int(inputWait.Minutes()))
		return row, nil
	}
	row.OutputID = o.ID
	if row.Reason = l.lack(o); row.Reason != "" {
		return row, nil
	}
	row.State = model.InputPending
	row.Digest, row.Files, row.Size = o.Digest, o.Files, o.Size
	switch {
	case in.Path == ".":
	case in.Path != "":
		row.Path = in.Path
	case !o.FromBase:
		row.Path = in.Dir
	}
	return row, nil
}

// workflow gives the workflow an input is of, as it ran, and the number of its
// pipeline: that is another one if a restart took the workflow over. Without
// one it tells why.
func (l *looker) workflow(in *Input) (w *model.Workflow, number int64, reason string, err error) {
	number = l.step.Pipeline.Number
	if in.Workflow == "" {
		return l.step.Workflow, number, "", nil
	}
	is := func(name string, environ map[string]string) bool {
		return name == in.Workflow && maps.Equal(environ, in.Environ)
	}
	if l.workflows == nil {
		if l.workflows, err = l.Service.steps.WorkflowList(l.step.Pipeline); err != nil {
			return nil, 0, "", err
		}
	}
	for _, w := range l.workflows {
		if is(w.Name, w.Environ) {
			return w, number, "", nil
		}
	}
	for _, r := range l.step.Pipeline.ReusedWorkflows {
		if !is(r.Name, r.Environ) {
			continue
		}
		if r.WorkflowID == 0 {
			return nil, 0, "the workflow did not run", nil
		}
		w, err := l.Service.steps.WorkflowLoad(r.WorkflowID)
		if errors.Is(err, types.ErrRecordNotExist) {
			return nil, r.PipelineNumber, fmt.Sprintf("pipeline #%d that made it was deleted", r.PipelineNumber), nil
		}
		return w, r.PipelineNumber, "", err
	}
	return nil, 0, "the workflow did not run in this pipeline", nil
}

// InputFile is a file of an input. Its Link reads it for a while, and is as
// secret as the file: it is told to the agent alone. It is "" if the store has
// none.
type InputFile struct {
	*model.StoredFile
	Link string
}

// InputFiles gives files of an input of the step, by path, after the one with the
// ID, and the ID to go on after, 0 if these are the last.
func (s *Service) InputFiles(ctx context.Context, step Step, position int, after int64) (files []InputFile, next int64, err error) {
	in, set, err := s.inputSet(step, position)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.store.FileSetFiles(set, after, inputFiles+1)
	if err != nil {
		return nil, 0, err
	}
	// again: what expired meanwhile may have been deleted in part
	if err := s.isKept(in); err != nil {
		return nil, 0, err
	}
	if len(rows) > inputFiles {
		rows = rows[:inputFiles]
		next = rows[inputFiles-1].ID
	}
	files = make([]InputFile, len(rows))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(statsAtOnce)
	for i, row := range rows {
		group.Go(func() error {
			link, err := s.ReadLink(ctx, row)
			if err != nil && !errors.Is(err, blob.ErrUnsupported) {
				return err
			}
			files[i] = InputFile{StoredFile: row, Link: link}
			return nil
		})
	}
	return files, next, group.Wait()
}

// inputSet gives an input of the step whose files may be read, and their set.
func (s *Service) inputSet(step Step, position int) (*model.StepInput, int64, error) {
	if !step.Workflow.Running() {
		return nil, 0, fmt.Errorf("%w: its workflow ended", ErrOver)
	}
	inputs, err := s.store.InputsOfStep(step.ID)
	if err != nil {
		return nil, 0, err
	}
	for _, in := range inputs {
		if in.Position != position || (in.State != model.InputPending && in.State != model.InputDelivered) {
			continue
		}
		o, err := s.outputOf(in)
		if err != nil {
			return nil, 0, err
		}
		if reason := s.lack(o); reason != "" {
			return nil, 0, fmt.Errorf("%w: %s", ErrNoFiles, reason)
		}
		return in, o.SetID, nil
	}
	return nil, 0, fmt.Errorf("%w: the step has no input %d to deliver", ErrInvalid, position)
}

func (s *Service) isKept(in *model.StepInput) error {
	o, err := s.outputOf(in)
	if err != nil {
		return err
	}
	if reason := s.lack(o); reason != "" {
		return fmt.Errorf("%w: %s", ErrNoFiles, reason)
	}
	return nil
}

// OpenInput opens the file at the path of an input of the step, for as long as
// ctx, from the offset on. There are as many at a time as there are Puts, the
// others wait for a while. The caller calls done after it.
func (s *Service) OpenInput(ctx context.Context, step Step, position int, path string, offset int64) (file *File, done func(), err error) {
	_, set, err := s.inputSet(step, position)
	if err != nil {
		return nil, nil, err
	}
	stored, err := s.store.FileSetFile(set, path)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		return nil, nil, fmt.Errorf("%w: input %d has no file %q", ErrInvalid, position, path)
	case err != nil:
		return nil, nil, err
	case offset < 0 || offset > 0 && offset >= stored.Size:
		return nil, nil, fmt.Errorf("%w: offset %d of %d", ErrInvalid, offset, stored.Size)
	}
	leave, err := s.gets.take(ctx, step.AgentID, step.OrgID)
	if err != nil {
		return nil, nil, err
	}
	file, err = s.openAt(ctx, stored, offset)
	if err != nil {
		leave()
		return nil, nil, err
	}
	return file, func() { file.Close(); leave() }, nil
}

// InputsDone tells what became of inputs of the step, all of them or none. The
// same told again is well.
func (s *Service) InputsDone(ctx context.Context, step Step, results []*model.InputResult) error {
	for _, r := range results {
		if r.State != model.InputDelivered && r.State != model.InputFailed {
			return fmt.Errorf("%w: input %d is %q", ErrInvalid, r.Position, r.State)
		}
		r.Reason, r.TookMS = cleanReason(strings.TrimSpace(r.Reason)), max(r.TookMS, 0)
	}
	return overOf(s.store.InputsSettle(ctx, step.ID, step.Attempt, results, s.now().Unix()))
}

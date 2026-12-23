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

// Package outputs keeps the files the steps of an agent leave: it has them
// taken when a step ended, and sends them to the server beside the steps after.
package outputs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

const (
	// EndWait is how long the end of a workflow waits for its files to be sent.
	endWait = time.Minute
	// LateFor is how long after that they are sent on: the server takes them for
	// an hour.
	lateFor = time.Hour
	// LogFor is how long after it a line is still written to the log of a step:
	// the server takes them for five minutes.
	logFor = 4 * time.Minute
	// LimitsWait is how long a step waits for the server to tell the limits.
	limitsWait = 10 * time.Second
	// LinksAtOnce are the files an agent sends by links at a time.
	linksAtOnce = 8
)

// The limits of a server that does not answer now: it checks its own again.
var defaultLimits = proto.OutputLimitsResponse{
	MaxStepBytes: 5 << 30, MaxFileBytes: 5 << 30, MaxFiles: 2000, MaxPathBytes: 1000, MaxPathsBytes: 2 << 20, //nolint:mnd
	ReadTimeoutMs: (2 * time.Minute).Milliseconds(), MaxPuts: 3, MaxContents: 100, //nolint:mnd
}

// Keeper keeps the outputs of all workflows of an agent.
type Keeper struct {
	ctx     context.Context //nolint:containedctx // the agent's: what is not sent when it ends is dropped
	api     proto.StratimOutputsClient
	backend backend_types.Backend
	disk    *snapshot.Disk
	http    *http.Client
	links   chan struct{}
	endWait time.Duration

	mu sync.Mutex
	// limits are those the server told last.
	limits *proto.OutputLimitsResponse
	puts   chan struct{}
	// sending are the steps whose files are not sent yet.
	sending sync.WaitGroup
}

// New makes the keeper of an agent that runs until ctx is done.
func New(ctx context.Context, conn grpc.ClientConnInterface, backend backend_types.Backend, disk *snapshot.Disk) *Keeper {
	return &Keeper{
		ctx: ctx, api: proto.NewStratimOutputsClient(conn), backend: backend, disk: disk, http: linkClient(),
		links: make(chan struct{}, linksAtOnce), endWait: endWait,
	}
}

// Wait waits until all files are sent or given up, or the agent ends.
func (k *Keeper) Wait() { k.sending.Wait() }

// errTooOld is a server without outputs.
var errTooOld = errors.New("the server is of a version that keeps no outputs")

// ask gives the limits of the server, the last known if it does not answer.
func (k *Keeper) ask(ctx context.Context) (*proto.OutputLimitsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, limitsWait)
	defer cancel()
	limits, err := k.api.Limits(ctx, new(proto.OutputLimitsRequest))
	if status.Code(err) == codes.Unimplemented {
		return nil, errTooOld
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err != nil {
		log.Warn().Err(err).Msg("outputs: the server does not tell its limits now")
		if limits = k.limits; limits == nil {
			limits = &defaultLimits
		}
	} else {
		k.limits = limits
	}
	if most := int(max(limits.GetMaxPuts(), 1)); k.puts == nil || cap(k.puts) != most {
		k.puts = make(chan struct{}, most)
	}
	return limits, nil
}

func (k *Keeper) putTurns() chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.puts
}

// Workflow keeps the outputs of a workflow the agent runs.
type Workflow struct {
	keeper *Keeper
	ctx    context.Context //nolint:containedctx // until its files are not taken any more
	cancel context.CancelCauseFunc
	id     string
	// attempt is the one of the workflow.
	attempt int32
	// uuid gives the UUID the server knows a step by.
	uuid func(*backend_types.Step) string
	run  string
	line func(step *backend_types.Step, line string)

	mu sync.Mutex
	// steps are those whose files are taken.
	steps []*step
	// ended is when the workflow did.
	ended time.Time
	// sending are those of the keeper that are of this workflow.
	sending sync.WaitGroup
}

// Config is what a Workflow is made of.
type Config struct {
	Workflow *rpc.Workflow
	// TaskUUID is that of the run at the backend.
	TaskUUID string
	// StepUUID gives the UUID the server knows a step by.
	StepUUID func(*backend_types.Step) string
	// Line adds a line to the log of a step.
	Line func(step *backend_types.Step, line string)
}

// Workflow makes what keeps the outputs of a workflow. End is to be called.
func (k *Keeper) Workflow(c Config) *Workflow {
	w := &Workflow{
		keeper: k, id: c.Workflow.ID, attempt: int32(c.Workflow.Attempt), //nolint:gosec // attempts are few
		uuid: c.StepUUID, run: c.TaskUUID, line: c.Line,
	}
	w.ctx, w.cancel = context.WithCancelCause(k.ctx)
	return w
}

// step is one whose files are taken or sent.
type step struct {
	*backend_types.Step
	ref *proto.OutputStep
	// reading is how long it took to take the files.
	reading time.Duration
	// wanted are the outputs kept after how it ended.
	wanted []*backend_types.Output
	taken  snapshot.Snapshot
	// told are the outputs that need no files sent.
	told []*proto.OutputResult
	// results are what was taken, once that is known.
	results []*snapshot.Result
	done    bool
}

func (w *Workflow) step(s *backend_types.Step) *step {
	return &step{Step: s, ref: &proto.OutputStep{WorkflowId: w.id, StepUuid: w.uuid(s), Attempt: w.attempt}}
}

// The states of an output, as the server knows them.
const (
	stateKept    = "kept"
	stateEmpty   = "empty"
	stateSkipped = "skipped"
	stateFailed  = "failed"
)

// Keep implements runtime.OutputKeeper: it returns once the files are taken, and
// sends them after.
func (w *Workflow) Keep(ctx context.Context, of *backend_types.Step, succeeded bool) {
	if ctx.Err() != nil || w.ctx.Err() != nil {
		return // the agent stops, or another has the workflow
	}
	s := w.step(of)
	w.mu.Lock()
	w.steps = append(w.steps, s)
	w.mu.Unlock()

	outcome := "success"
	if !succeeded {
		outcome = "failure"
	}
	for _, o := range of.Outputs {
		if o.When == "" || o.When == outcome {
			s.wanted = append(s.wanted, o)
		} else {
			s.told = append(s.told, &proto.OutputResult{Name: o.Name, State: stateSkipped})
		}
	}
	if len(s.wanted) > 0 {
		if err := w.take(ctx, s); errors.Is(err, errTooOld) {
			w.allFailed(s, s.wanted, err)
			w.finish(s)
			return
		} else if err != nil {
			w.allFailed(s, s.wanted, err)
		}
	}
	w.send(s) //nolint:contextcheck // its files are sent on once the step is over
}

// take takes the files of a step that was stopped.
func (w *Workflow) take(ctx context.Context, s *step) error {
	began := time.Now()
	limits, err := w.keeper.ask(ctx)
	if err != nil {
		return err
	}
	if limits.GetRefused() != "" {
		return errors.New(limits.GetRefused())
	}
	files, ok := w.keeper.backend.(snapshot.Backend)
	if !ok {
		return fmt.Errorf("the %s backend cannot keep the files of steps yet", w.keeper.backend.Name())
	}
	s.taken, err = files.Snapshot(ctx, s.Step, w.run, snapshot.Request{
		Outputs: s.wanted, Disk: w.keeper.disk,
		Limits: snapshot.Limits{
			StepBytes: limits.GetMaxStepBytes(), FileBytes: limits.GetMaxFileBytes(), Files: int(limits.GetMaxFiles()),
			PathBytes: int(limits.GetMaxPathBytes()), PathsBytes: int(limits.GetMaxPathsBytes()),
			Time: time.Duration(limits.GetReadTimeoutMs()) * time.Millisecond,
		},
	})
	s.reading = time.Since(began)
	return err
}

// allFailed has the outputs not kept for one reason.
func (w *Workflow) allFailed(s *step, outputs []*backend_types.Output, err error) {
	for _, o := range outputs {
		w.failed(s, o.Name, err.Error())
	}
}

func (w *Workflow) failed(s *step, name, reason string) {
	s.told = append(s.told, &proto.OutputResult{Name: name, State: stateFailed, Reason: reason})
	w.logf(s, "%s: not kept: %s", name, reason)
}

// logf adds a line about an output to the log of its step, as long as one is
// taken.
func (w *Workflow) logf(s *step, format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.write(s, fmt.Sprintf(format, args...))
}

func (w *Workflow) write(s *step, text string) {
	if w.ended.IsZero() || time.Since(w.ended) < logFor {
		w.line(s.Step, "outputs: "+text)
	}
}

// finish frees the files of a step.
func (w *Workflow) finish(s *step) {
	w.mu.Lock()
	s.done = true
	w.mu.Unlock()
	if s.taken == nil {
		return
	}
	if err := s.taken.Close(); err != nil {
		log.Warn().Err(err).Msg("outputs: cannot remove the files sent")
	}
}

// send sends what was taken of a step, beside the steps after it.
func (w *Workflow) send(s *step) {
	w.keeper.sending.Add(1)
	w.sending.Go(func() {
		defer w.keeper.sending.Done()
		defer w.finish(s)
		w.sendStep(s)
	})
}

// End tells of the outputs of the steps that did not run, and waits for the
// files to be sent, for a minute or until ctx is done. What is left then is
// sent on, and the logs of its steps say so.
func (w *Workflow) End(ctx context.Context, config *backend_types.Config) {
	w.mu.Lock()
	ran := slices.Clone(w.steps)
	w.mu.Unlock()
	for _, stage := range config.Stages {
		for _, of := range stage.Steps {
			if len(of.Outputs) == 0 || slices.ContainsFunc(ran, func(s *step) bool { return s.Step == of }) {
				continue
			}
			s := w.step(of)
			for _, o := range of.Outputs {
				s.told = append(s.told, &proto.OutputResult{Name: o.Name, State: stateSkipped})
			}
			w.send(s) //nolint:contextcheck // on the workflow's own
		}
	}

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		w.sending.Wait()
	}()
	timer := time.NewTimer(w.keeper.endWait)
	defer timer.Stop()
	select {
	case <-sent:
		w.cancel(nil)
		return
	case <-timer.C:
	case <-ctx.Done():
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.steps {
		for _, r := range s.results {
			if !s.done && len(r.Files) > 0 {
				w.write(s, fmt.Sprintf("%s: %s are still being sent: the outputs of the step tell when they are kept", r.Output.Name, filesText(r)))
			}
		}
	}
	w.ended = time.Now()
	late := time.AfterFunc(lateFor, func() { w.cancel(errors.New("too late to send files")) })
	context.AfterFunc(w.ctx, func() { late.Stop() }) //nolint:contextcheck // the workflow's own
	go func() {
		<-sent
		w.cancel(nil)
	}()
}

// Abandon ends all at once: another agent has the workflow, or it is run again.
func (w *Workflow) Abandon(err error) { w.cancel(err) }

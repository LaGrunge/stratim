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
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// world is a commit with two lines and up to four pipelines, each of two workflows: w,
// which may be skipped, and x, whose failure alone lets a restart take w over. Its events
// change the store as the server does and mark what the server marks; a mark is taken up
// at once or after later events, or is lost as the server stops.
type world struct {
	r     *rand.Rand
	st    *fakeStore
	ff    *fakeForge
	s     *Sender
	stop  func()
	marks []func(*Sender)
	due   map[int64]bool // the pipelines whose first status was due
	// back are the workflows that run and count again, as a restart took them over after
	// a newer pipeline had them, with their state then: the known gap, see teller. Nothing
	// is due until that changes.
	back  map[int64]model.StatusValue
	sent  []sentCheck
	log   []string
	wrong string
}

// sentCheck is a status the forge took.
type sentCheck struct {
	name     string
	workflow int64
	by       int64 // the pipeline it was told by
	state    model.StatusValue
}

const worldPipelines = 4

var worldPolicy = Policy{
	Attempt: time.Minute, FirstWait: time.Second, MaxWait: time.Second, Window: time.Minute, Senders: 2,
	ResendSince: time.Hour, ResendMax: 100, ResendEvery: time.Nanosecond,
}

func (w *world) logf(format string, args ...any) { w.log = append(w.log, fmt.Sprintf(format, args...)) }

func (w *world) failf(format string, args ...any) {
	if w.wrong == "" {
		w.wrong = fmt.Sprintf(format, args...)
	}
}

// start starts a server on the store. The marks not taken up yet are lost.
func (w *world) start() {
	if w.stop != nil {
		w.stop()
		w.logf("the server stops, %d marks lost", len(w.marks))
	}
	w.marks = nil
	w.s, w.stop = startWorldSender(w.st, w.ff)
	for id := range w.st.pipelines {
		w.due[id] = true
	}
	w.s.Resend(w.s.ctx)
	w.idle()
	w.checkNow()
}

func (w *world) idle() { w.s.wg.Wait() }

func (w *world) mark(m func(*Sender)) { w.marks = append(w.marks, m) }

func (w *world) deliver(i int) {
	m := w.marks[i]
	w.marks = slices.Delete(w.marks, i, i+1)
	m(w.s)
	w.idle()
	w.checkNow()
}

// takers are the restarts that took the workflow over, live only or not, and could
// start, newest first.
func (w *world) takers(id int64, live bool) (takers []*model.Pipeline) {
	for n := int64(len(w.st.pipelines)); n > 0; n-- {
		p := w.st.pipelines[n]
		if len(p.Errors) == 0 && slices.ContainsFunc(p.ReusedWorkflows, func(r *model.ReusedWorkflow) bool {
			return r.WorkflowID == id && (r.TakenLive || !live)
		}) {
			takers = append(takers, p)
		}
	}
	return takers
}

// took records what the forge took, and that no newer one told its end.
func (w *world) took(p *model.Pipeline, wf *model.Workflow) {
	c := sentCheck{wf.Name, wf.ID, wf.PipelineID, model.ToldState(wf.State, p.Status)}
	if takers := w.takers(wf.ID, true); len(takers) > 0 {
		c.by = takers[0].ID
	}
	w.logf("    sent: %s of #%d, by #%d: %s", c.name, wf.PipelineID, c.by, c.state)
	for _, before := range w.sent {
		if before.name == c.name && before.by > c.by && before.state.IsDone() {
			w.failf("#%d sent %s after #%d told %s", c.by, c.state, before.by, before.state)
		}
	}
	w.sent = append(w.sent, c)
}

func (w *world) add(p *model.Pipeline, names ...string) {
	p.ID = int64(len(w.st.pipelines) + 1)
	p.RepoID, p.Number, p.Commit, p.Event, p.Created = 1, p.ID, "c", model.EventPush, time.Now().Unix()
	w.st.pipelines[p.ID] = p
	for i, name := range names {
		state := model.StatusPending
		if p.Status == model.StatusBlocked {
			state = model.StatusBlocked
		}
		w.st.workflows[p.ID] = append(w.st.workflows[p.ID], &model.Workflow{ID: p.ID*100 + int64(i), PipelineID: p.ID, Name: name, State: state})
	}
	w.mark(func(s *Sender) { w.due[p.ID] = true; s.Pipeline(p.ID) })
}

func (w *world) row(id int64) *model.Workflow {
	for _, wf := range w.st.workflows[id/100] {
		if wf.ID == id {
			return wf
		}
	}
	return nil
}

// rows are the workflows that make up the outcome of the pipeline, and which it took over.
func (w *world) rows(p *model.Pipeline) (rows []*model.Workflow) {
	rows = slices.Clone(w.st.workflows[p.ID])
	for _, r := range p.ReusedWorkflows {
		rows = append(rows, w.row(r.WorkflowID))
	}
	return rows
}

func worldPassed(state model.StatusValue) bool { return state == model.StatusSuccess }

// restart restarts what did not pass of the pipeline, and takes over what passed or has
// not ended. It tells whether it could.
func (w *world) restart(p *model.Pipeline) bool {
	if p.Status == model.StatusBlocked || p.Status == model.StatusDeclined || w.r.IntN(2) == 0 && !p.Status.IsDone() {
		return false
	}
	var again []*model.Workflow
	var back []int64
	next := &model.Pipeline{Status: model.StatusPending, PartialRestart: true}
	for _, wf := range w.rows(p) {
		if wf.SupersededBy != 0 {
			return false
		}
		if wf.State.IsDone() && !worldPassed(wf.State) {
			again = append(again, wf)
			continue
		}
		if newest, _ := w.newest(wf.Name); newest != wf && !wf.State.IsDone() {
			back = append(back, wf.ID)
		}
		next.ReusedWorkflows = append(next.ReusedWorkflows, &model.ReusedWorkflow{
			Name: wf.Name, WorkflowID: wf.ID, PipelineNumber: wf.PipelineID, State: wf.State, TakenLive: !wf.State.IsDone(),
		})
	}
	if len(again) == 0 {
		return false
	}
	var names []string
	for _, wf := range again {
		names = append(names, wf.Name)
	}
	w.add(next, names...)
	w.logf("#%d restarts %s of #%d", next.ID, strings.Join(names, ", "), p.ID)
	if w.r.IntN(8) == 0 {
		w.logf("#%d cannot start", next.ID)
		next.Status, next.Errors = model.StatusError, []*pipeline_errors.PipelineError{{Message: "cannot start"}}
		for _, wf := range w.st.workflows[next.ID] {
			wf.State = model.StatusError
		}
		return true // what it restarts is given back
	}
	for _, wf := range again {
		wf.SupersededBy = next.ID
	}
	for _, id := range back {
		w.back[id] = w.row(id).State
	}
	return true
}

// ends ends the pipeline if all of it ended, and then the restarts that wait for it.
func (w *world) ends(p *model.Pipeline) {
	for _, r := range p.ReusedWorkflows {
		r.State = w.row(r.WorkflowID).State
	}
	if !p.Status.IsDone() {
		status, passed := model.StatusSkipped, false
		for _, wf := range w.rows(p) {
			switch {
			case !wf.State.IsDone():
				return
			case wf.State == model.StatusKilled || wf.State == model.StatusFailure && status != model.StatusKilled:
				status = wf.State
			case wf.State == model.StatusSkipped && w.st.pipelines[wf.PipelineID].Status == model.StatusKilled:
				status = model.StatusKilled
			case wf.State == model.StatusSuccess:
				passed = true
			}
		}
		if status == model.StatusSkipped && passed {
			status = model.StatusSuccess
		}
		p.Status = status
		w.logf("  #%d ends: %s", p.ID, status)
		w.mark(func(s *Sender) { s.Ended(p.ID) })
	}
}

func (w *world) endTakers(p *model.Pipeline) {
	for id := p.ID + 1; id <= int64(len(w.st.pipelines)); id++ {
		if r := w.st.pipelines[id]; len(r.Errors) == 0 && slices.ContainsFunc(r.ReusedWorkflows, func(r *model.ReusedWorkflow) bool { return r.PipelineNumber == p.ID }) {
			w.ends(r)
		}
	}
}

// advance has a workflow of the pipeline start or end.
func (w *world) advance(p *model.Pipeline) bool {
	if p.Status.IsDone() || p.Status == model.StatusBlocked {
		return false
	}
	rows := w.st.workflows[p.ID]
	wf := rows[w.r.IntN(len(rows))]
	switch {
	case wf.State == model.StatusRunning:
		wf.State = []model.StatusValue{model.StatusSuccess, model.StatusFailure}[w.r.IntN(2)]
	case wf.State != model.StatusPending:
		return false
	case wf.Name == "w" && w.r.IntN(2) == 0:
		wf.State = model.StatusSkipped
	default:
		wf.State, p.Status = model.StatusRunning, model.StatusRunning
	}
	w.logf("%s of #%d: %s", wf.Name, p.ID, wf.State)
	if wf.State.IsDone() {
		w.ends(p)
	}
	if wf.State != model.StatusSkipped || p.Status.IsDone() {
		w.mark(func(s *Sender) { w.goesOn(wf); s.Workflow(p.ID, wf.ID) })
	}
	if wf.State.IsDone() {
		w.endTakers(p)
	}
	return true
}

func (w *world) cancel(p *model.Pipeline) bool {
	if p.Status.IsDone() {
		return false
	}
	w.logf("#%d is canceled", p.ID)
	p.Status, p.CancelInfo = model.StatusKilled, &model.CancelInfo{CanceledByUser: "ann"}
	for _, wf := range w.st.workflows[p.ID] {
		switch wf.State {
		case model.StatusPending:
			wf.State = model.StatusSkipped
		case model.StatusRunning:
			wf.State = model.StatusKilled
		}
	}
	w.mark(func(s *Sender) { s.Pipeline(p.ID) })
	w.endTakers(p)
	return true
}

func (w *world) decide(p *model.Pipeline) bool {
	if p.Status != model.StatusBlocked {
		return false
	}
	p.Status = []model.StatusValue{model.StatusPending, model.StatusPending, model.StatusDeclined}[w.r.IntN(3)]
	for _, wf := range w.st.workflows[p.ID] {
		wf.State = p.Status
	}
	w.logf("#%d is decided: %s", p.ID, p.Status)
	w.mark(func(s *Sender) { s.Pipeline(p.ID) })
	return true
}

// step is one event.
func (w *world) step() {
	n := len(w.st.pipelines)
	some := func() *model.Pipeline { return w.st.pipelines[int64(w.r.IntN(n)+1)] }
	did := false
	switch k := w.r.IntN(24); {
	case n == 0 || k < 2 && n < worldPipelines:
		p := &model.Pipeline{Status: model.StatusPending}
		if w.r.IntN(5) == 0 {
			p.Status = model.StatusBlocked
		}
		w.add(p, "w", "x")
		w.logf("#%d is made: %s", p.ID, p.Status)
		did = true
	case k < 7 && n < worldPipelines:
		did = w.restart(some())
	case k < 8:
		did = w.cancel(some())
	case k < 10:
		did = w.decide(some())
	case k < 22:
		did = w.advance(some())
	case k == 22 && w.r.IntN(3) == 0:
		w.start()
	}
	if did && w.r.IntN(3) != 0 {
		for len(w.marks) > 0 {
			w.deliver(0)
		}
	} else if len(w.marks) > 0 && w.r.IntN(4) == 0 {
		w.deliver(w.r.IntN(len(w.marks)))
	}
}

// newest is what the newest pipeline that has the workflow tells of it.
func (w *world) newest(name string) (*model.Workflow, model.StatusValue) {
	for n := int64(len(w.st.pipelines)); n > 0; n-- {
		p := w.st.pipelines[n]
		rows := slices.Clone(w.st.workflows[n])
		for _, r := range p.ReusedWorkflows {
			if r.TakenLive && len(p.Errors) == 0 {
				rows = append(rows, w.row(r.WorkflowID))
			}
		}
		for _, wf := range rows {
			if wf.Name == name {
				by := w.st.pipelines[wf.PipelineID]
				if takers := w.takers(wf.ID, false); len(takers) > 0 {
					by = takers[0]
				}
				return wf, model.ToldState(wf.State, by.Status)
			}
		}
	}
	return nil, ""
}

// last is the state the check of the workflow shows.
func (w *world) last(name string) (state model.StatusValue) {
	for _, c := range w.sent {
		if c.name == name {
			state = c.state
		}
	}
	return state
}

// checkNow holds the checks to what is to be shown at every moment: no success while the
// newest pipeline has not ended.
func (w *world) checkNow() {
	for _, name := range []string{"w", "x"} {
		wf, state := w.newest(name)
		if worldPassed(w.last(name)) && !state.IsDone() && w.due[wf.PipelineID] && w.back[wf.ID] == "" {
			w.failf("the check of %s is a success, and #%d is %s", name, wf.PipelineID, state)
		}
	}
}

// goesOn tells that a status of the workflow is due, if it is not the one it came back with.
func (w *world) goesOn(wf *model.Workflow) {
	by := w.st.pipelines[wf.PipelineID]
	if takers := w.takers(wf.ID, false); len(takers) > 0 {
		by = takers[0]
	}
	if model.ToldState(wf.State, by.Status) != w.back[wf.ID] {
		delete(w.back, wf.ID)
	}
}

// check holds the checks to what is to be shown once all ended: how the newest did.
func (w *world) check() {
	for _, name := range []string{"w", "x"} {
		if wf, state := w.newest(name); w.last(name) != state {
			w.failf("the check of %s is %q, and #%d, the newest, is %s", name, w.last(name), wf.PipelineID, state)
		}
	}
}

// worldForge is a forge of nothing but statuses: a mock takes most of the time.
type worldForge struct {
	forge.Forge
	ff *fakeForge
}

func (f worldForge) Status(ctx context.Context, u *model.User, r *model.Repo, p *model.Pipeline, w *model.Workflow) error {
	return f.ff.status(ctx, u, r, p, w)
}

// startWorldSender is startSender that can be stopped.
func startWorldSender(st *fakeStore, ff *fakeForge) (*Sender, func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	s := New(ctx, st, func(*model.Repo) (forge.Forge, error) { return worldForge{ff: ff}, nil }, func(context.Context, forge.Forge, *model.User) {}, worldPolicy)
	return s, func() {
		cancel(nil)
		s.Wait()
	}
}

// play plays the world of the seed to its end, and tells what is wrong with it, or "".
func play(seed uint64) string {
	w := &world{due: make(map[int64]bool), back: make(map[int64]model.StatusValue), r: rand.New(rand.NewPCG(seed, 0)), st: newFakeStore(), ff: &fakeForge{}} //nolint:gosec // to be repeated
	w.ff.onTaken = w.took
	w.start()
	for range 10 + w.r.IntN(50) {
		w.step()
	}
	for ended := false; !ended; {
		ended = true
		for id := int64(1); id <= int64(len(w.st.pipelines)); id++ {
			if p := w.st.pipelines[id]; !p.Status.IsDone() {
				ended = false
				if !w.decide(p) {
					w.advance(p)
				}
			}
		}
	}
	if w.r.IntN(4) != 0 { // else they are lost
		for len(w.marks) > 0 {
			w.deliver(w.r.IntN(len(w.marks)))
		}
		w.check()
	}
	w.start()
	w.check()
	calls := w.ff.calls
	w.start()
	if w.ff.calls != calls {
		w.failf("a start sends again what the forge has")
	}
	w.stop()
	if w.wrong == "" {
		return ""
	}
	return fmt.Sprintf("seed %d: %s\n%s", seed, w.wrong, strings.Join(w.log, "\n"))
}

// Whatever the order of the events of a line, the check is at no moment a success while the
// newest pipeline that has the workflow has not ended, but for the known gap, see teller;
// no older one sends anything after a newer told its end; once all ended the check shows
// how the newest did; and a stop of the server at any point changes nothing of that.
//
// STRATIM_TEST_WORLDS is how many to play, for a change of the rule.
func TestTheCheckInTheEnd(t *testing.T) {
	worlds := uint64(3000)
	if n, err := strconv.ParseUint(os.Getenv("STRATIM_TEST_WORLDS"), 10, 64); err == nil {
		worlds = n
	}
	var next, wrong atomic.Uint64
	var shortest string
	var mu sync.Mutex
	var players sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		players.Go(func() {
			for seed := next.Add(1); seed <= worlds; seed = next.Add(1) {
				if told := play(seed); told != "" {
					wrong.Add(1)
					mu.Lock()
					if shortest == "" || strings.Count(told, "\n") < strings.Count(shortest, "\n") {
						shortest = told
					}
					mu.Unlock()
				}
			}
		})
	}
	players.Wait()
	require.Zero(t, wrong.Load(), "of %d worlds, the shortest: %s", worlds, shortest)
}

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
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// A tree changes with the events of its pipeline, which make it stale:
	// treeStale only bounds how long a change without an event goes unseen.
	treeStale = 5 * time.Minute
	// At most treeSteps steps are kept in the trees of all pipelines; the
	// trees asked for least lately are forgotten first.
	treeSteps = 200_000
	// Up to sharedReads trees of pipelines that ended are read each on its own, so that
	// requests at the same time share the reads.
	sharedReads = 4
)

// treeEntry is the workflows tree kept of a pipeline: its workflows, each
// with its steps. The trees kept are shared by the requests: read only.
type treeEntry struct {
	asked time.Time
	tree  kept[[]*model.Workflow]
	steps int
	// hasEnd: the tree was read after the end of its pipeline, for the version endVer, and
	// something in it runs all the same: no read will tell its end.
	hasEnd bool
	endVer uint64
}

// asOfNow is the event bound of what was read of the store just now: it
// lowers no event_id it is taken the min with.
const asOfNow int64 = math.MaxInt64

// treeReader reads the workflows trees of pipelines, as WorkflowTrees
// does, and tells the newest event they all have the changes of: asOfNow
// if they are as of now.
type treeReader func(ids ...int64) (map[int64][]*model.Workflow, int64, error)

// treesOf reads the trees kept by the board, a stale one read within the
// lag too; without a board, of st. For a request's view, which lowers its
// event_id to the bound told.
func (b *Board) treesOf(st store.Store) treeReader {
	return func(ids ...int64) (map[int64][]*model.Workflow, int64, error) { return b.heldTrees(st, true, ids...) }
}

// treesFor reads the trees of the pipelines as treesOf does. The steps of a pipeline are
// written before its end: where a tree kept is from before that, it is read again, once for
// an event, as else a pipeline that ended would be told with steps that run. One that was
// canceled ended before its steps.
func (b *Board) treesFor(st store.Store, pipelines ...*model.Pipeline) (map[int64][]*model.Workflow, int64, error) {
	ids := make([]int64, len(pipelines))
	for i, p := range pipelines {
		ids[i] = p.ID
	}
	trees, upTo, err := b.treesOf(st)(ids...)
	if err != nil || b == nil {
		return trees, upTo, err
	}
	before := make(map[int64]uint64)
	b.mu.Lock()
	for _, p := range pipelines {
		if !p.Status.IsDone() || p.CancelInfo != nil || !runs(trees[p.ID]) {
			continue
		}
		if e, ok := b.trees[p.ID]; !ok || !e.hasEnd || e.endVer != e.tree.want {
			before[p.ID] = 0
			if ok {
				before[p.ID] = e.tree.want
			}
		}
	}
	b.mu.Unlock()
	// The first read may be one that began before the end, which others wait for too. Those
	// who ask for a few ended pipelines share the reads; one for many is each its own.
	for range 2 {
		ids := slices.DeleteFunc(slices.Sorted(maps.Keys(before)), func(id int64) bool { return !runs(trees[id]) })
		if len(ids) == 0 {
			break
		}
		n := 1
		if len(ids) > sharedReads {
			n = len(ids)
		}
		for some := range slices.Chunk(ids, n) {
			ended, _, err := b.readTrees(some...)
			if err != nil {
				return nil, 0, err
			}
			for _, id := range some {
				trees[id] = ended[id]
			}
		}
	}
	b.mu.Lock()
	for id, ver := range before {
		if e, ok := b.trees[id]; ok && runs(trees[id]) {
			e.hasEnd, e.endVer = true, ver
		}
	}
	b.mu.Unlock()
	return trees, upTo, nil
}

// runs tells whether a workflow or step of the tree did not end.
func runs(tree []*model.Workflow) bool {
	return slices.ContainsFunc(tree, func(w *model.Workflow) bool {
		return w.Running() || slices.ContainsFunc(w.Children, (*model.Step).Running)
	})
}

// freshTrees reads the trees kept by the board, none stale: for the rows the
// board keeps, which answer as of the newest event while their version is
// the newest, so they may not be made of a tree behind it.
func (b *Board) freshTrees() treeReader {
	return func(ids ...int64) (map[int64][]*model.Workflow, int64, error) {
		return b.heldTrees(b.st, false, ids...)
	}
}

// heldTrees are the workflows trees of the pipelines: those kept, or read
// now and kept, with the newest event they all have the changes of; as of
// now if read of st, without a board or while it takes no events. A stale
// tree read within the lag answers if behind says so. A pipeline that runs
// and was asked for lately is read again in the background after its
// events, so that a request for it reads none of its steps.
func (b *Board) heldTrees(st store.Store, behind bool, ids ...int64) (map[int64][]*model.Workflow, int64, error) {
	if b == nil {
		trees, err := st.WorkflowTrees(ids...)
		return trees, asOfNow, err
	}
	trees := make(map[int64][]*model.Workflow, len(ids))
	var missing []int64
	b.mu.Lock()
	now, live, upTo := b.now(), b.live, b.seen
	for _, id := range ids {
		k := &b.treeEntry(id, now).tree
		switch {
		case live && k.fresh("", now, treeStale):
			trees[id] = k.rows
		case live && behind && k.behind("", now, b.lag):
			trees[id] = k.rows
			upTo = min(upTo, k.seen)
		case !slices.Contains(missing, id):
			missing = append(missing, id)
		}
	}
	b.mu.Unlock()
	if len(missing) > 0 {
		read, seen, err := b.readTrees(missing...)
		if err != nil {
			return nil, 0, err
		}
		for _, id := range missing {
			trees[id] = read[id]
		}
		upTo = min(upTo, seen)
	}
	if !live {
		upTo = asOfNow
	}
	return trees, upTo, nil
}

// treeEntry is the entry of a pipeline's tree, made when first asked for;
// asked for at now.
func (b *Board) treeEntry(id int64, now time.Time) *treeEntry {
	e, ok := b.trees[id]
	if !ok {
		e = &treeEntry{}
		b.trees[id] = e
	}
	e.asked = now
	return e
}

// readTrees reads the trees of the pipelines and keeps them, as keep does
// rows: unless a tree of a newer version is kept already. One pipeline is
// read once at a time per version; several, in one read. It tells the
// newest event taken before the read began: the trees have its changes.
func (b *Board) readTrees(ids ...int64) (map[int64][]*model.Workflow, int64, error) {
	type result struct {
		trees map[int64][]*model.Workflow
		vers  map[int64]uint64
		seen  int64
		at    time.Time
	}
	read := func() (any, error) {
		r := result{vers: make(map[int64]uint64, len(ids))}
		b.mu.Lock()
		for _, id := range ids {
			if e, ok := b.trees[id]; ok {
				r.vers[id] = e.tree.want
			}
		}
		r.seen = b.seen
		b.mu.Unlock()
		r.at = b.now()
		var err error
		r.trees, err = b.st.WorkflowTrees(ids...)
		return r, err
	}
	var v any
	var err error
	if len(ids) == 1 {
		b.mu.Lock()
		var ver uint64
		if e, ok := b.trees[ids[0]]; ok {
			ver = e.tree.want
		}
		b.mu.Unlock()
		v, err, _ = b.reads.Do("tree/"+strconv.FormatInt(ids[0], 10)+"/"+strconv.FormatUint(ver, 10), read)
	} else {
		v, err = read()
	}
	if err != nil {
		return nil, 0, err
	}
	r, _ := v.(result)
	b.mu.Lock()
	for _, id := range ids {
		e, ok := b.trees[id]
		if !ok {
			continue
		}
		k, ver := &e.tree, r.vers[id]
		if k.has && ver <= k.ver && (ver != k.ver || r.at.Before(k.at)) {
			continue
		}
		tree := r.trees[id]
		k.rows, k.has, k.ver, k.at, k.seen = tree, true, ver, r.at, r.seen
		b.treeSteps += stepsOf(tree) - e.steps
		e.steps = stepsOf(tree)
	}
	if b.treeSteps > b.maxTreeSteps {
		b.forgetTrees()
	}
	b.mu.Unlock()
	return r.trees, r.seen, nil
}

// stepsOf counts the workflows and steps of a tree.
func stepsOf(tree []*model.Workflow) int {
	n := len(tree)
	for _, w := range tree {
		n += len(w.Children)
	}
	return n
}

// forgetTrees forgets the trees asked for least lately until the steps kept
// are within maxTreeSteps; b.mu is held.
func (b *Board) forgetTrees() {
	type aged struct {
		id    int64
		asked time.Time
	}
	all := make([]aged, 0, len(b.trees))
	for id, e := range b.trees {
		all = append(all, aged{id, e.asked})
	}
	slices.SortFunc(all, func(x, y aged) int { return x.asked.Compare(y.asked) })
	for _, a := range all {
		if b.treeSteps <= b.maxTreeSteps {
			return
		}
		b.forgetTree(a.id)
	}
}

func (b *Board) forgetTree(id int64) {
	if e, ok := b.trees[id]; ok {
		b.treeSteps -= e.steps
		delete(b.trees, id)
		delete(b.dirtyTrees, id)
	}
}

// readTreeAgain reads again the tree kept of a pipeline.
func (b *Board) readTreeAgain(id int64) {
	defer recoverRead("a tree of the board", id)
	b.mu.Lock()
	e, ok := b.trees[id]
	has := ok && e.tree.has
	b.mu.Unlock()
	if !has {
		return
	}
	if _, _, err := b.readTrees(id); err != nil {
		log.Warn().Err(err).Int64("pipeline", id).Msg("view: cannot read the tree of a pipeline again")
	}
}

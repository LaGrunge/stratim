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
	"cmp"
	"slices"
)

// JudgedRun is a run of what JudgeFlakes judges, with the results in it: each
// of a thing of a key K that failed or passed.
type JudgedRun[K comparable] struct {
	// Number is that of its pipeline, Parent that of the run this one is a
	// restart of, 0 if none.
	Number, Parent int64
	ID             int64
	Started        int64
	// TookS is how long it ran, in seconds.
	TookS   int64
	Results []JudgedResult[K]
}

// JudgedResult is how a thing did in a run.
type JudgedResult[K comparable] struct {
	Of     K
	ID     int64
	Failed bool
}

// FlakeJudgment is what the runs tell of a result that failed.
type FlakeJudgment struct {
	// Outcome is FlakeOutcomeFlake or FlakeOutcomeReal.
	Outcome FlakeOutcome
	// Run is which of the runs of the thing it was, from 1.
	Run int
	// Passed is the id of the result that passed, of the run PassedRun: the
	// first one after it, else the last before; 0 if none did.
	Passed, PassedRun int64
	// LostS is how long the restarts of its run took that only chased flakes.
	LostS int64
}

// JudgeFlakes tells of each result that failed in the runs, which are all those
// of the same code under the same conditions, what it was, by its id. It sorts
// the runs by when they started.
func JudgeFlakes[K comparable](runs []JudgedRun[K]) map[int64]*FlakeJudgment {
	slices.SortFunc(runs, func(a, b JudgedRun[K]) int {
		return cmp.Or(cmp.Compare(a.Started, b.Started), cmp.Compare(a.ID, b.ID))
	})
	type past struct {
		runs              int
		passed, passedRun int64            // the last pass so far
		waiting           []*FlakeJudgment // for the first pass after them
	}
	pasts := make(map[K]*past)
	judged := make(map[int64]*FlakeJudgment)
	for _, r := range runs {
		for _, result := range r.Results {
			of := pasts[result.Of]
			if of == nil {
				of = new(past)
				pasts[result.Of] = of
			}
			of.runs++
			if result.Failed {
				j := &FlakeJudgment{Outcome: FlakeOutcomeReal, Run: of.runs}
				if of.passedRun != 0 {
					j.passed(of.passed, of.passedRun)
				}
				judged[result.ID] = j
				of.waiting = append(of.waiting, j)
				continue
			}
			for _, j := range of.waiting {
				j.passed(result.ID, r.ID)
			}
			of.passed, of.passedRun, of.waiting = result.ID, r.ID, nil
		}
	}

	// onlyFlakes gives the judgments of what failed in a run, nil if any was
	// no flake
	onlyFlakes := func(r *JudgedRun[K]) (failed []*FlakeJudgment, only bool) {
		for _, result := range r.Results {
			if !result.Failed {
				continue
			}
			j := judged[result.ID]
			if j.Outcome != FlakeOutcomeFlake {
				return nil, false
			}
			failed = append(failed, j)
		}
		return failed, true
	}
	byNumber := make(map[int64]*JudgedRun[K], len(runs))
	for i := range runs {
		r := &runs[i]
		// a restart of a run judged elsewhere, or not known, lost no time here
		if before := byNumber[r.Parent]; r.Parent != 0 && before != nil {
			if _, only := onlyFlakes(r); only {
				failed, _ := onlyFlakes(before)
				for _, j := range failed {
					j.LostS += max(r.TookS, 0)
				}
			}
		}
		byNumber[r.Number] = r
	}
	return judged
}

func (j *FlakeJudgment) passed(id, run int64) {
	j.Outcome, j.Passed, j.PassedRun = FlakeOutcomeFlake, id, run
}

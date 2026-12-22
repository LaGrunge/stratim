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
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// FlakeFailuresQuery asks for a page of the failures of a step.
type FlakeFailuresQuery struct {
	ID   int64
	Days int
	// Day is the only day told of, as 2006-01-02, "" for all.
	Day    string
	Manual bool
	// Outcome is the only one told of, "" for all.
	Outcome string
	// Cursor is the NextCursor of the page before.
	Cursor string
	// Limit is DefaultFlakeFailures when 0.
	Limit int
}

// FlakeFailures are the failures of a step the user may read, in the days up
// to today, the last first, with their causes.
func (s *Service) FlakeFailures(a *Access, q FlakeFailuresQuery) (*FlakeFailurePage, error) {
	window, err := flakesWindow(a, q.Days, q.Manual, s.clock())
	if err != nil {
		return nil, err
	}
	find := model.FlakeFailuresQuery{
		SeriesID: q.ID, From: window.from, To: window.to, Manual: q.Manual, Outcome: model.FlakeOutcome(q.Outcome), Limit: q.Limit,
	}
	switch find.Outcome {
	case "", model.FlakeOutcomeFlake, model.FlakeOutcomeReal, model.FlakeOutcomeUnknown:
	default:
		return nil, InvalidError("outcome: want flake, real or unknown")
	}
	switch {
	case find.Limit == 0:
		find.Limit = DefaultFlakeFailures
	case find.Limit < 0 || find.Limit > MaxFlakeFailures:
		return nil, InvalidError("limit: want 1 to %d", MaxFlakeFailures)
	}
	if q.Day != "" {
		day, err := time.Parse(time.DateOnly, q.Day)
		if err != nil {
			return nil, InvalidError("day: want a day as 2006-01-02")
		}
		find.From, find.To = max(find.From, day.Unix()), min(find.To, day.Unix()+model.DaySeconds)
	}
	if q.Cursor != "" {
		finished, stepID, _ := strings.Cut(q.Cursor, "-")
		var err1, err2 error
		find.BeforeFinished, err1 = strconv.ParseInt(finished, 10, 64)
		find.BeforeStepID, err2 = strconv.ParseInt(stepID, 10, 64)
		if err1 != nil || err2 != nil || find.BeforeStepID <= 0 {
			return nil, InvalidError("cursor: want the next_cursor of the page before")
		}
	}
	series, repo, err := flakyStep(a, q.ID)
	if err != nil {
		return nil, err
	}
	find.Limit++ // one more, to tell whether there is a next page
	failures, err := a.Store().FlakeFailures(find)
	if err != nil {
		return nil, err
	}
	page := &FlakeFailurePage{RepoID: repo.ID}
	if len(failures) == find.Limit {
		failures = failures[:find.Limit-1]
		last := failures[len(failures)-1]
		page.NextCursor = fmt.Sprintf("%d-%d", last.Finished, last.StepID)
	}
	ids := make([]int64, 0, len(failures))
	for _, f := range failures {
		ids = append(ids, f.StepID)
	}
	causes, err := a.Store().StepCausesOf(ids, false)
	if err != nil {
		return nil, err
	}
	page.Items, err = s.flakeFailures(a.Store(), failures, map[int64]*model.FlakeSeries{q.ID: series}, map[int64]*model.Repo{repo.ID: repo}, causes)
	return page, err
}

// flakeFailures tells of the failures, of steps of the series and the repos
// given, with the causes given, if any.
func (s *Service) flakeFailures(from store.Store, failures []*model.FlakeFailure, series map[int64]*model.FlakeSeries,
	repos map[int64]*model.Repo, causes Causes,
) ([]FlakeFailureView, error) {
	pipelines := make(map[int64]bool)
	for _, f := range failures {
		pipelines[f.PipelineID] = true
		if f.PassedStepID != 0 {
			pipelines[f.PassedPipelineID] = true
		}
	}
	kept, err := from.PipelinesKept(slices.Sorted(maps.Keys(pipelines))...)
	if err != nil {
		return nil, err
	}
	runs, err := from.FlakeRunsOf(failures)
	if err != nil {
		return nil, err
	}
	views := make([]FlakeFailureView, 0, len(failures))
	for _, f := range failures {
		of, repo := series[f.SeriesID], repos[f.RepoID]
		if of == nil || repo == nil {
			continue
		}
		v := FlakeFailureView{
			FlakyStepID: f.SeriesID, RepoID: repo.ID, Repo: repo.FullName, Workflow: of.Workflow, Matrix: of.Matrix, Name: of.Step, Outcome: string(f.Outcome),
			FailedAt: TimeAt(f.Finished), Trigger: string(f.Event), PullRequest: f.PullRequest, Branch: f.Branch, Commit: f.Commit,
			Run: runs[f.StepID].Run, Runs: runs[f.StepID].Runs,
		}
		line := 0
		if cause := causes[f.StepID]; cause != nil {
			v.Cause, line = causeView(cause), cause.Line
		}
		v.Failed = s.flakeRunRef(repo, f.StepID, f.PipelineID, f.Number, line, kept)
		if f.PassedStepID != 0 {
			v.Passed = new(s.flakeRunRef(repo, f.PassedStepID, f.PassedPipelineID, f.PassedNumber, 0, kept))
			v.PassedAt = TimeAt(f.PassedFinished)
		}
		views = append(views, v)
	}
	return views, nil
}

// flakeRunRef is a run of a step, its log open at the line unless that is 0.
func (s *Service) flakeRunRef(repo *model.Repo, stepID, pipelineID, number int64, line int, kept map[int64]bool) FlakeRunRef {
	ref := FlakeRunRef{StepID: stepID, PipelineID: pipelineID, PipelineNumber: number, Deleted: !kept[pipelineID]}
	if ref.Deleted {
		return ref
	}
	l := repoLinks{host: s.Host, old: s.OldUI != nil && s.OldUI()} // its links to the forge are not told
	ref.URL = pipelineURL(l, repo, number)
	if !l.old {
		ref.URL += fmt.Sprintf("?step=%d", stepID)
		if line > 0 {
			ref.URL += fmt.Sprintf("&L=%d", line)
		}
	}
	return ref
}

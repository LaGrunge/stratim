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
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// CronList are the crons of a repo.
type CronList struct {
	Repo string `json:"repo"`
	// DefaultBranch is the one crons without a branch run on.
	DefaultBranch string `json:"default_branch"`
	// CanChange: who asks may make, change and delete them.
	CanChange bool `json:"can_change"`
	// Items are sorted by name.
	Items []CronView `json:"items"`
} //	@name	CronList

// CronView is a cron as it is set up. How its runs went is told by /v2/heads.
type CronView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Managed: it comes from the config of the default branch. It can only be
	// turned on and off here.
	Managed bool `json:"managed"`
	// File is the one of the config it is written in, by its path; "" of one that
	// is managed here. An extension may name files the repo does not have.
	File string `json:"file,omitempty"`
	// Key is its name there, under crons.
	Key      string `json:"key,omitempty"`
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	// Branch is "" for the default one, whichever that is.
	Branch string `json:"branch"`
	// Workflow is the one it runs, with those that one needs, whatever their
	// when says of what starts them; "" for all whose when lets it.
	Workflow string `json:"workflow"`
	// VariableNames are the names of the variables it gives, sorted.
	VariableNames []string `json:"variable_names,omitempty"`
	// Variables are their values, for who may run it.
	Variables map[string]string `json:"variables,omitempty"`
	// Problems keep it from running, though it is set up as it should.
	Problems []CronProblem `json:"problems,omitempty"`
	// NextAt is when it runs next; none of one that is off, or of a repo that is.
	NextAt string `json:"next_at,omitempty"`
	// Missed is the last run that could not start, until one does.
	Missed *HeadMissed `json:"missed,omitempty"`
} //	@name	CronView

// CronPreview is what a cron would do, set up as asked for.
type CronPreview struct {
	// Problems are what is wrong with it.
	Problems []CronProblem `json:"problems"`
	// Next are its next runs; none of one that is off.
	Next []string `json:"next"`
	// Skipped are the runs of the next year that do not come, as the clocks of the
	// timezone skip their time: by those clocks, as "2027-03-28 02:30".
	Skipped []string `json:"skipped,omitempty"`
	// Repeated are those that come twice, as the clocks are set back over them.
	Repeated []string `json:"repeated,omitempty"`
	// CancelsLast: a run cancels the last one of the cron on the same branch if
	// that still goes on. Else both go on.
	CancelsLast bool `json:"cancels_last"`
	// Run is what it would start now; absent when that was not asked for, or when
	// a problem keeps it from being told.
	Run *RunPreview `json:"run,omitempty"`
	// VariablesHidden: the cron has variables whose values who asks is not told.
	// Run is worked out without them: the cron may start others.
	VariablesHidden bool `json:"variables_hidden,omitempty"`
	// Names are the names of crons the config of the branch asks for.
	Names []CronNameUse `json:"names,omitempty"`
} //	@name	CronPreview

// CronProblem is a field of a cron that is wrong.
type CronProblem struct {
	// Field is one of the request, or repo when it is about none of them.
	Field string `json:"field"`
	// Part is the one of a schedule that is wrong, if one is: minute, hour,
	// day_of_month, month or day_of_week.
	Part    string `json:"part,omitempty"`
	Message string `json:"message"`
	// Blocks: the cron cannot be saved so. Else it can, and does not start.
	Blocks bool `json:"blocks"`
} //	@name	CronProblem

// CronNameUse is a name of a cron that a when asks for.
type CronNameUse struct {
	// Name is as it is written: it may be a pattern, as nightly-*.
	Name     string `json:"name"`
	Workflow string `json:"workflow"`
	// Steps are those of the workflow that ask for it; none if the workflow does.
	Steps []string `json:"steps,omitempty"`
} //	@name	CronNameUse

// NewCronList tells the crons of a repo to one who may push to it; may tells
// that they may change them, and values that they may be told the values of the
// variables.
func NewCronList(repo *model.Repo, crons []*model.Cron, may, values bool, now time.Time) *CronList {
	list := &CronList{Repo: repo.FullName, DefaultBranch: repo.Branch, CanChange: may, Items: make([]CronView, 0, len(crons))}
	for _, c := range crons {
		list.Items = append(list.Items, *NewCronView(repo, c, values, now))
	}
	return list
}

// NewCronView tells a cron, see NewCronList.
func NewCronView(repo *model.Repo, c *model.Cron, values bool, now time.Time) *CronView {
	v := &CronView{
		ID: c.ID, Name: c.Name, Managed: c.Managed, File: c.File, Enabled: c.Enabled, Schedule: c.Schedule, Timezone: c.Timezone,
		Branch: c.Branch, Workflow: c.Workflow, VariableNames: slices.Sorted(maps.Keys(c.Variables)), Missed: newHeadMissed(repo, c, now),
	}
	if !repo.IsActive {
		v.Problems = CronRepoProblems(repo)
	}
	if values {
		v.Variables = c.Variables
	}
	if c.Managed {
		v.Key = strings.TrimPrefix(c.Name, c.Workflow+"/")
	}
	if c.Enabled && repo.IsActive {
		v.NextAt = TimeAt(c.NextExec)
	}
	return v
}

// CronRepoProblems are what keeps all crons of the repo from running.
func CronRepoProblems(repo *model.Repo) []CronProblem {
	if repo.IsActive {
		return []CronProblem{}
	}
	return []CronProblem{{Field: "repo", Message: "the repository is turned off: its crons do not run"}}
}

// CronNames are the names of crons the workflows ask for.
func CronNames(outlines []*builder.Outline) []CronNameUse {
	var names []CronNameUse
	for _, o := range outlines {
		for _, c := range o.Crons {
			names = append(names, CronNameUse{Name: c.Name, Workflow: o.Name, Steps: c.Steps})
		}
	}
	return names
}

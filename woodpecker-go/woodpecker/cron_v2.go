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

package woodpecker

import "fmt"

const (
	pathCronsV2       = "%s/api/v2/repos/%d/crons"
	pathCronV2        = "%s/api/v2/repos/%d/crons/%d"
	pathCronPreviewV2 = "%s/api/v2/repos/%d/crons/preview"
)

// CronView is a cron as it is set up: the twin of the server's view.CronView.
type CronView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Managed: it comes from the config, and can only be turned on and off.
	Managed bool `json:"managed"`
	// File is the one of the config it is written in.
	File string `json:"file,omitempty"`
	// Key is its name there, under crons.
	Key      string `json:"key,omitempty"`
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	// Branch is "" for the default one.
	Branch string `json:"branch"`
	// Workflow is the one it runs, with those that one needs; "" for all.
	Workflow      string            `json:"workflow"`
	VariableNames []string          `json:"variable_names,omitempty"`
	Variables     map[string]string `json:"variables,omitempty"`
	// Problems keep it from running, though it is set up as it should.
	Problems []CronProblem `json:"problems,omitempty"`
	// NextAt is when it runs next; "" of one that is off.
	NextAt string `json:"next_at,omitempty"`
	// Missed is the last run that could not start, until one does.
	Missed *HeadMissed `json:"missed,omitempty"`
}

// CronList are the crons of a repo, by name.
type CronList struct {
	Repo          string     `json:"repo"`
	DefaultBranch string     `json:"default_branch"`
	CanChange     bool       `json:"can_change"`
	Items         []CronView `json:"items"`
}

// CronRequest is a cron to make, or what to change of one: what is nil stays.
type CronRequest struct {
	Name     *string `json:"name,omitempty"`
	Schedule *string `json:"schedule,omitempty"`
	// Timezone is read as UTC when it is empty, Branch as the default one,
	// Workflow as all.
	Timezone *string `json:"timezone,omitempty"`
	Branch   *string `json:"branch,omitempty"`
	Workflow *string `json:"workflow,omitempty"`
	// Variables are changed by name: a value is set, nil removes the variable, and
	// one that is not named stays.
	Variables map[string]*string `json:"variables,omitempty"`
	Enabled   *bool              `json:"enabled,omitempty"`
}

// CronPreviewRequest is a cron, or a change of the one of the ID, to be told of.
type CronPreviewRequest struct {
	CronRequest
	ID int64 `json:"id,omitempty"`
	// ScheduleOnly tells the next runs alone.
	ScheduleOnly bool `json:"schedule_only,omitempty"`
}

// CronPreview is what a cron would do: its problems, its next runs, those the
// clocks skip or repeat, whether a run cancels the last one that still goes on,
// and what it would start now.
type CronPreview struct {
	Problems    []CronProblem `json:"problems"`
	Next        []string      `json:"next"`
	Skipped     []string      `json:"skipped,omitempty"`
	Repeated    []string      `json:"repeated,omitempty"`
	CancelsLast bool          `json:"cancels_last"`
	Run         *RunPreview   `json:"run,omitempty"`
	Names       []CronNameUse `json:"names,omitempty"`
	// VariablesHidden: Run is worked out without the values of its variables,
	// which who asks is not told.
	VariablesHidden bool `json:"variables_hidden,omitempty"`
}

// CronProblem is a field of a cron that is wrong.
type CronProblem struct {
	Field string `json:"field"`
	// Part is the one of a schedule that is wrong, if one is: minute, hour,
	// day_of_month, month or day_of_week.
	Part    string `json:"part,omitempty"`
	Message string `json:"message"`
	// Blocks: the cron cannot be saved so. Else it can, and does not start.
	Blocks bool `json:"blocks"`
}

// CronNameUse is a name of a cron, or a pattern, that a when of the config asks for.
type CronNameUse struct {
	Name     string   `json:"name"`
	Workflow string   `json:"workflow"`
	Steps    []string `json:"steps,omitempty"`
}

// RunPreview is what a pipeline would run on the newest commit of a branch.
type RunPreview struct {
	Branch    string        `json:"branch"`
	Commit    string        `json:"commit"`
	CommitURL string        `json:"commit_url,omitempty"`
	Workflow  string        `json:"workflow,omitempty"`
	Starts    bool          `json:"starts"`
	NoConfig  bool          `json:"no_config,omitempty"`
	Workflows []RunWorkflow `json:"workflows"`
	Params    []RunParam    `json:"params"`
	Cancels   []int64       `json:"cancels,omitempty"`
	// Targets are those of the deployments of the repo before, of a deployment.
	Targets     []string            `json:"targets,omitempty"`
	Errors      []PipelineErrorView `json:"errors,omitempty"`
	ErrorsTotal int                 `json:"errors_total,omitempty"`
}

// RunWorkflow is a workflow of a RunPreview: State is runs, not_picked, left_out
// or unread.
type RunWorkflow struct {
	Name  string      `json:"name"`
	State string      `json:"state"`
	Count int         `json:"count,omitempty"`
	After []string    `json:"after,omitempty"`
	Why   *RunLeftOut `json:"why,omitempty"`
}

// RunLeftOut is why a workflow does not run.
type RunLeftOut struct {
	Kind   string   `json:"kind"`
	Want   []string `json:"want,omitempty"`
	Except []string `json:"except,omitempty"`
}

// RunParam is a parameter of the workflows of a RunPreview.
type RunParam struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Default     string            `json:"default"`
	Defaults    []RunParamDefault `json:"defaults,omitempty"`
	Options     []string          `json:"options,omitempty"`
	Required    bool              `json:"required,omitempty"`
	Workflows   []string          `json:"workflows"`
}

// RunParamDefault is the default of a parameter in one workflow.
type RunParamDefault struct {
	Workflow string `json:"workflow"`
	Default  string `json:"default"`
}

// Crons lists the crons of a repo.
func (c *client) Crons(repoID int64) (*CronList, error) {
	out := new(CronList)
	return out, c.get(fmt.Sprintf(pathCronsV2, c.addr, repoID), out)
}

// CronCreate makes a cron in a repo.
func (c *client) CronCreate(repoID int64, cron *CronRequest) (*CronView, error) {
	out := new(CronView)
	return out, c.post(fmt.Sprintf(pathCronsV2, c.addr, repoID), cron, out)
}

// CronUpdate changes what is given of a cron.
func (c *client) CronUpdate(repoID, cronID int64, change *CronRequest) (*CronView, error) {
	out := new(CronView)
	return out, c.patch(fmt.Sprintf(pathCronV2, c.addr, repoID, cronID), change, out)
}

// CronDelete deletes a cron.
func (c *client) CronDelete(repoID, cronID int64) error {
	return c.delete(fmt.Sprintf(pathCronV2, c.addr, repoID, cronID))
}

// CronPreview tells what a cron, or a change of one, would do.
func (c *client) CronPreview(repoID int64, cron *CronPreviewRequest) (*CronPreview, error) {
	out := new(CronPreview)
	return out, c.post(fmt.Sprintf(pathCronPreviewV2, c.addr, repoID), cron, out)
}

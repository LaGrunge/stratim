// Copyright 2022 Woodpecker Authors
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
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// pipelineTasks builds the queue tasks for a pipeline's workflow items.
// Enqueuing happens via the scheduler (see scheduler.StartPipeline).
//
// The depStatus argument holds, per workflow name, the state of dependencies
// that already finished outside of this pipeline (see RestartFailed). They are
// added to the task up front, so the task is gated on them as if they had just
// finished.
func pipelineTasks(repo *model.Repo, repoTimeout int64, org *model.Org, activePipeline *model.Pipeline, pipelineItems []*builder.Item, depStatus map[string]map[string]model.StatusValue) ([]*model.Task, error) {
	var tasks []*model.Task
	for _, item := range pipelineItems {
		task := &model.Task{
			ID:         fmt.Sprint(item.Workflow.ID),
			PID:        item.Workflow.PID,
			Name:       item.Workflow.Name,
			Labels:     make(map[string]string),
			PipelineID: activePipeline.ID,
			RepoID:     repo.ID,
			Created:    activePipeline.Created,
		}
		// fall back to the current time if the pipeline has no creation
		// timestamp, so the queue always has a defined ordering key.
		if task.Created == 0 {
			task.Created = time.Now().Unix()
		}
		maps.Copy(task.Labels, item.Labels)
		err := task.ApplyLabelsFromRepo(repo)
		if err != nil {
			return nil, err
		}
		task.ApplyLabelsFromOrg(org)
		task.Dependencies = getTaskDependencies(item.DependsOn.Names(), pipelineItems)
		task.RunOn = item.RunsOn
		task.DepStatus = make(map[string]model.StatusValue)
		maps.Copy(task.DepStatus, depStatus[item.Workflow.Name])

		// Set up the concurrency limit if the workflow opted in.
		if item.ConcurrencyLimit > 0 {
			task.ConcurrencyLimit = item.ConcurrencyLimit

			// If no group assigned, each workflow is it's own unique group,
			// else we use defined group unique per repo.
			if item.ConcurrencyGroup == "" {
				task.ConcurrencyGroup = fmt.Sprintf("%d/%s/", repo.ID, item.Workflow.Name)
			} else {
				task.ConcurrencyGroup = fmt.Sprintf("%d//%s", repo.ID, item.ConcurrencyGroup)
			}
		}

		// the linter fails a workflow out of range: a bound for any other way in
		task.Priority = min(max(item.Priority, yaml_types.MinPriority), yaml_types.MaxPriority)

		timeout := limitTimes(item, repoTimeout)
		if item.Config != nil {
			task.Requires = requiredCapabilities(item)
			task.FinalizeTimeout = int64(item.Config.FinalizeTimeout / time.Second)
		}
		task.Data, err = json.Marshal(rpc.Workflow{
			ID:      fmt.Sprint(item.Workflow.ID),
			Config:  item.Config,
			Timeout: timeout,
		})
		if err != nil {
			return nil, err
		}

		tasks = append(tasks, task)
	}
	return tasks, nil
}

func getTaskDependencies(dependsOn []string, items []*builder.Item) (taskIDs []string) {
	for _, dep := range dependsOn {
		for _, pipelineItem := range items {
			if pipelineItem.Workflow.Name == dep {
				taskIDs = append(taskIDs, fmt.Sprint(pipelineItem.Workflow.ID))
			}
		}
	}
	return taskIDs
}

// finalizeTimeout is the time a workflow's finalizers have in all, the
// compiler's, at most the workflow's own timeout (timeout, in minutes; zero
// is none set): finalizers run after the workflow's time is up, so counting
// theirs in it would leave none, but the repository's limit, set within the
// server's, bounds how long they hold an agent too. A workflow thus holds
// one for at most twice its timeout.
func finalizeTimeout(compiled time.Duration, timeout int64) time.Duration {
	if timeout <= 0 {
		return compiled
	}
	return min(compiled, time.Duration(timeout)*time.Minute)
}

// limitTimes has the workflow run no longer than the repository lets it, and what is left
// to do once it was stopped no longer than that. It gives its timeout, in minutes. Done
// again it changes nothing.
func limitTimes(item *builder.Item, repoTimeout int64) int64 {
	timeout := workflowTimeout(item.Timeout, repoTimeout)
	item.Timeout = time.Duration(timeout) * time.Minute
	if item.Config == nil || item.Config.FinalizeTimeout <= 0 {
		return timeout
	}
	compiled := item.Config.FinalizeTimeout
	item.Config.FinalizeTimeout = finalizeTimeout(compiled, timeout)
	// cut as the whole is
	share := float64(item.Config.FinalizeTimeout) / float64(compiled)
	item.Config.AfterTimeout = time.Duration(float64(item.Config.AfterTimeout) * share)
	return timeout
}

// workflowTimeout is the timeout of a workflow, in minutes: its own,
// rounded up, or the repository's, which is also the most its own can be. A
// config shortens the time an agent is held, never lengthens it: raising the
// limit is for whoever sets the repository's timeout.
func workflowTimeout(own time.Duration, repoTimeout int64) int64 {
	if own <= 0 {
		return repoTimeout
	}
	minutes := int64(own / time.Minute)
	if own%time.Minute != 0 {
		minutes++
	}
	if repoTimeout > 0 && minutes > repoTimeout {
		return repoTimeout
	}
	return minutes
}

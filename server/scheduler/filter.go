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

package scheduler

import (
	"maps"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// createFilterFunc builds a FilterFn that matches queue tasks against the
// labels an agent advertises in its poll filter, and whether it may run the
// attempt they stand for.
func createFilterFunc(agentID int64, agentFilter rpc.Filter) FilterFn {
	return func(task *model.Task) (bool, int) {
		// one to skip runs on no agent
		if task.ShouldRun() && (!task.MayRun(agentID, agentFilter.Attempts) || len(model.Lacks(task.Requires, agentFilter.Capabilities)) > 0) {
			return false, 0
		}

		return labelsFit(task, agentFilter.Labels)
	}
}

// LabelsFit tells whether a connected agent is given the task as far as its labels
// and its organization tell. The host name an agent has as a label is not known
// here: it is taken to be the one the task asks for.
func LabelsFit(task *model.Task, agent *model.Agent) bool {
	labels := maps.Clone(agent.CustomLabels)
	if labels == nil {
		labels = make(map[string]string)
	}
	for name, value := range map[string]string{
		pipeline.LabelFilterHostname: task.Labels[pipeline.LabelFilterHostname],
		pipeline.LabelFilterPlatform: agent.Platform,
		pipeline.LabelFilterBackend:  agent.Backend,
		pipeline.LabelFilterRepo:     "*",
	} {
		if _, custom := labels[name]; !custom {
			labels[name] = value
		}
	}
	enforced, err := agent.GetServerLabels()
	if err != nil {
		return false
	}
	maps.Copy(labels, enforced)
	fit, _ := labelsFit(task, labels)
	return fit
}

// labelsFit matches a task against the labels of an agent, and tells how well.
func labelsFit(task *model.Task, agentLabels map[string]string) (bool, int) {
	// Create a copy of the labels for filtering to avoid modifying the original task
	labels := maps.Clone(task.Labels)

	if requiredLabelsMissing(labels, agentLabels) {
		return false, 0
	}

	// tasks of orgs requiring org agents only match agents of that exact org,
	// the agent org-id label is always enforced by the server
	if labels[pipeline.LabelOrgAgentsOnly] == "true" {
		taskOrgID := labels[pipeline.LabelFilterOrg]
		if taskOrgID == "" || agentLabels[pipeline.LabelFilterOrg] != taskOrgID {
			return false, 0
		}
	}

	// ignore internal labels for filtering
	for k := range labels {
		if strings.HasPrefix(k, pipeline.InternalLabelPrefix) {
			delete(labels, k)
		}
	}

	score := 0
	for taskLabel, taskLabelValue := range labels {
		// if a task label is empty it will be ignored
		if taskLabelValue == "" {
			continue
		}

		// all task labels are required to be present for an agent to match
		agentLabelValue, ok := agentLabels[taskLabel]
		if !ok {
			// Check for required label
			agentLabelValue, ok = agentLabels["!"+taskLabel]
			if !ok {
				return false, 0
			}
		}

		switch agentLabelValue {
		// if agent label has a wildcard
		case "*":
			score++
		// if agent label has an exact match
		case taskLabelValue:
			score += 10
		// agent doesn't match
		default:
			return false, 0
		}
	}
	return true, score
}

func requiredLabelsMissing(taskLabels, agentLabels map[string]string) bool {
	for label, value := range agentLabels {
		if len(label) > 0 && label[0] == '!' {
			val, ok := taskLabels[label[1:]]
			if !ok || val != value {
				return true
			}
		}
	}
	return false
}

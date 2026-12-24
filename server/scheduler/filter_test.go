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
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestLabelsFit(t *testing.T) {
	task := func(labels ...string) *model.Task {
		t := &model.Task{Labels: map[string]string{"repo": "a/b", "org-id": "3"}}
		for i := 0; i < len(labels); i += 2 {
			t.Labels[labels[i]] = labels[i+1]
		}
		return t
	}
	agent := &model.Agent{OrgID: model.IDNotSet, Platform: "linux/arm64", Backend: "docker", CustomLabels: map[string]string{"gpu": "yes"}}
	fits := func(task *model.Task, agent *model.Agent) bool {
		polls, err := FilterOf(agent)
		assert.NoError(t, err)
		return LabelsFit(task, polls)
	}
	assert.True(t, fits(task(), agent))
	assert.True(t, fits(task("platform", "linux/arm64", "backend", "docker", "gpu", "yes"), agent))
	assert.True(t, fits(task("hostname", "box"), agent), "which one it has is not known")
	assert.False(t, fits(task("platform", "linux/amd64"), agent))
	assert.False(t, fits(task("disk", "big"), agent))
	assert.False(t, fits(task(), &model.Agent{OrgID: 4}), "of another organization")
	assert.True(t, fits(task(), &model.Agent{OrgID: 3}))
	assert.False(t, fits(task(), &model.Agent{OrgID: model.IDNotSet, Filters: map[string]string{"repo": "a/c"}}))
	assert.False(t, fits(task(), &model.Agent{OrgID: model.IDNotSet, CustomLabels: map[string]string{"!gpu": "yes"}}))
	assert.Equal(t, map[string]string{"gpu": "yes"}, agent.CustomLabels)
}

func TestCreateFilterFunc(t *testing.T) {
	tests := []struct {
		name        string
		agentFilter rpc.Filter
		task        *model.Task
		wantMatched bool
		wantScore   int
	}{
		{
			name: "Two exact matches",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			wantMatched: true,
			wantScore:   20,
		},
		{
			name: "Wildcard and exact match",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "*", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			wantMatched: true,
			wantScore:   11,
		},
		{
			name: "Partial match",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "windows"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "No match",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "456", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "windows"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Missing required label on agent",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"needed": "some"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Empty task labels",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			task: &model.Task{
				Labels: make(map[string]string),
			},
			wantMatched: true,
			wantScore:   0,
		},
		{
			name: "Agent with additional label",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "123", "platform": "linux", "extra": "value"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", "empty": ""},
			},
			wantMatched: true,
			wantScore:   20,
		},
		{
			name: "Two wildcard matches",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "*", "platform": "*"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			wantMatched: true,
			wantScore:   2,
		},
		{
			name: "Required label matches without shebang",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"!org-id": "123", "platform": "linux", "extra": "value"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", "empty": ""},
			},
			wantMatched: true,
			wantScore:   20,
		},
		{
			name: "Two different labels",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true"},
			},
			task: &model.Task{
				Labels: map[string]string{"hello": "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Exact match",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true"},
			},
			task: &model.Task{
				Labels: map[string]string{"docker": "true"},
			},
			wantMatched: true,
			wantScore:   10,
		},
		{
			name: "Agent without labels",
			agentFilter: rpc.Filter{
				Labels: make(map[string]string),
			},
			task: &model.Task{
				Labels: map[string]string{"docker": "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Task without labels",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true"},
			},
			task: &model.Task{
				Labels: make(map[string]string),
			},
			wantMatched: true,
			wantScore:   0,
		},
		{
			name: "Agent and task without labels",
			agentFilter: rpc.Filter{
				Labels: make(map[string]string),
			},
			task: &model.Task{
				Labels: make(map[string]string),
			},
			wantMatched: true,
			wantScore:   0,
		},
		{
			name: "Multiple matching labels",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true", "shell": "true", "gpu": "true"},
			},
			task: &model.Task{
				Labels: map[string]string{"docker": "true", "shell": "true", "gpu": "true"},
			},
			wantMatched: true,
			wantScore:   30,
		},
		{
			name: "Additional label in agent",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true", "shell": "true", "gpu": "true"},
			},
			task: &model.Task{
				Labels: map[string]string{"docker": "true", "shell": "true"},
			},
			wantMatched: true,
			wantScore:   20,
		},
		{
			name: "Additional label in task",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"docker": "true", "shell": "true"},
			},
			task: &model.Task{
				Labels: map[string]string{"docker": "true", "shell": "true", "gpu": "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Required label (shebang) missing on task is filtered out",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"!org-id": "123", "platform": "linux"},
			},
			task: &model.Task{
				// no org-id label, so the required !org-id can't be satisfied
				Labels: map[string]string{"platform": "linux"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Internal labels are ignored for scoring",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{
					"platform":                            "linux",
					pipeline.InternalLabelPrefix + "repo": "some/repo",
				},
			},
			// only the platform label contributes; the internal label is dropped
			wantMatched: true,
			wantScore:   10,
		},
		{
			name: "Org agents only matches agent of the same org",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "123", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", pipeline.LabelOrgAgentsOnly: "true"},
			},
			wantMatched: true,
			wantScore:   20,
		},
		{
			name: "Org agents only rejects system agent",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "*", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", pipeline.LabelOrgAgentsOnly: "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Org agents only rejects agent of other org",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"org-id": "456", "platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", pipeline.LabelOrgAgentsOnly: "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
		{
			name: "Org agents only rejects agent without org label",
			agentFilter: rpc.Filter{
				Labels: map[string]string{"platform": "linux"},
			},
			task: &model.Task{
				Labels: map[string]string{"org-id": "123", "platform": "linux", pipeline.LabelOrgAgentsOnly: "true"},
			},
			wantMatched: false,
			wantScore:   0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filterFunc := createFilterFunc(1, tt.agentFilter)
			gotMatched, gotScore := filterFunc(tt.task)

			assert.Equal(t, tt.wantMatched, gotMatched, "Matched result")
			assert.Equal(t, tt.wantScore, gotScore, "Score")
		})
	}
}

func TestMissingRequiredLabels(t *testing.T) {
	t.Parallel()

	testdata := []struct {
		taskLabels     map[string]string
		requiredLabels map[string]string
		want           bool
	}{
		// Required label present and matches
		{
			taskLabels:     map[string]string{"os": "linux"},
			requiredLabels: map[string]string{"!os": "linux", "platform": "arm64"},
			want:           false,
		},
		// Required label present but does not match
		{
			taskLabels:     map[string]string{"os": "windows"},
			requiredLabels: map[string]string{"!os": "linux", "platform": "amd64"},
			want:           true,
		},
		// Required label missing
		{
			taskLabels:     map[string]string{"arch": "amd64"},
			requiredLabels: map[string]string{"!os": "linux"},
			want:           true,
		},
		// No agent labels
		{
			taskLabels:     map[string]string{"os": "linux"},
			requiredLabels: make(map[string]string),
			want:           false,
		},
	}

	for _, tt := range testdata {
		if got := requiredLabelsMissing(tt.taskLabels, tt.requiredLabels); got != tt.want {
			t.Errorf("requiredLabelsMissing(%v, %v) = %v, want %v", tt.taskLabels, tt.requiredLabels, got, tt.want)
		}
	}
}

// An agent that names no attempt does not get a workflow it held before; one
// that does may, and so does any other.
func TestFilterHeldBefore(t *testing.T) {
	task := &model.Task{Labels: map[string]string{"repo": "a"}, Attempt: 3, Holders: []int64{1, 2}}
	labels := map[string]string{"repo": "*"}
	for _, tc := range []struct {
		agent int64
		named bool
		want  bool
	}{{1, false, false}, {2, false, false}, {3, false, true}, {1, true, true}} {
		got, _ := createFilterFunc(tc.agent, rpc.Filter{Labels: labels, Attempts: tc.named})(task)
		assert.Equal(t, tc.want, got, "agent %d, named %t", tc.agent, tc.named)
	}
}

// A workflow that requires something of its agent is given to none without; one
// to skip runs on none, so any may take it.
func TestFilterCapabilities(t *testing.T) {
	filter := func(capabilities ...string) FilterFn {
		return createFilterFunc(1, rpc.Filter{Labels: map[string]string{"repo": "*"}, Capabilities: capabilities})
	}
	task := &model.Task{Labels: map[string]string{"repo": "a"}, Requires: []string{rpc.CapabilityInputs}}
	for _, tc := range []struct {
		capabilities []string
		want         bool
	}{{nil, false}, {[]string{rpc.CapabilityOutputs}, false}, {[]string{rpc.CapabilityOutputs, rpc.CapabilityInputs}, true}} {
		got, _ := filter(tc.capabilities...)(task)
		assert.Equal(t, tc.want, got, "%v", tc.capabilities)
	}
	task.Dependencies, task.DepStatus = []string{"1"}, map[string]model.StatusValue{"1": model.StatusFailure}
	got, _ := filter()(task)
	assert.True(t, got, "it is skipped")
	task.Requires, task.Dependencies = nil, nil
	got, _ = filter()(task)
	assert.True(t, got)
}

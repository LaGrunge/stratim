// Copyright 2026 Woodpecker Authors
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

package builder

import (
	"sort"
	"time"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

type Item struct {
	Workflow         *Workflow
	Labels           map[string]string
	DependsOn        constraint.DependsOn
	RunsOn           []string
	ConcurrencyLimit int
	ConcurrencyGroup string
	// Priority orders the workflow among its repository's queued ones,
	// higher first.
	Priority int
	// Timeout is the workflow's own timeout, 0 if it sets none.
	Timeout time.Duration
	Config  *backend_types.Config
	// Steps are those the config has run, services and clones not among them. The
	// Config may lack some that ran before.
	Steps []SelectedStep
	// LeftOut are those its conditions leave out.
	LeftOut []SelectedStep
}

// SelectedStep is a step of a workflow, by what others may name of it.
type SelectedStep struct {
	Name string
	// Outputs are the names of its outputs.
	Outputs []string
}

// GoesOn is how a workflow goes on from an earlier run of it.
type GoesOn struct {
	// Volume is the one the earlier run left, "" to have one of its own.
	Volume string
	// Runs tells the steps that run; the others count as done.
	Runs func(compiler.StepRef) bool
}

type Workflow struct {
	ID      int64             `json:"id"`
	PID     int               `json:"pid"`
	Name    string            `json:"name"`
	Environ map[string]string `json:"environ,omitempty"`
	AxisID  int               `json:"-"`
}

// YamlFile is a config file; jsonnet configs among them are expanded first.
type YamlFile = jsonnet.File

type yamlFileList []*YamlFile

func (a yamlFileList) Len() int           { return len(a) }
func (a yamlFileList) Less(i, j int) bool { return a[i].Name < a[j].Name }
func (a yamlFileList) Swap(i, j int)      { a[i], a[j] = a[j], a[i] }

func SortYamlFilesByName(fm []*YamlFile) []*YamlFile {
	l := yamlFileList(fm)
	sort.Sort(l)
	return l
}

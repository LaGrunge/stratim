// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package types

import (
	"fmt"

	"go.yaml.in/yaml/v4"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types/base"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
)

// Container defines a container.
type Container struct {
	// common
	Name        string             `yaml:"name,omitempty"`
	Image       string             `yaml:"image,omitempty"`
	Pull        bool               `yaml:"pull,omitempty"`
	Commands    base.StringOrSlice `yaml:"commands,omitempty"`
	Entrypoint  base.StringOrSlice `yaml:"entrypoint,omitempty"`
	Directory   string             `yaml:"directory,omitempty"`
	Settings    map[string]any     `yaml:"settings,omitempty"`
	Environment map[string]any     `yaml:"environment,omitempty"`
	// flow control
	DependsOn constraint.DependsOn `yaml:"depends_on,omitempty"`
	When      constraint.When      `yaml:"when,omitempty"`
	Failure   string               `yaml:"failure,omitempty"`
	Detached  bool                 `yaml:"detach,omitempty"`
	// Timeout ends the step when it runs longer, if set.
	Timeout base.Timeout `yaml:"timeout,omitempty"`
	// StallAfter is how long the step may write nothing to its log before
	// the server tells it stalled, in place of the server's default.
	StallAfter base.Timeout `yaml:"stall_after,omitempty"`
	// OnFinish makes a step a finalizer, run after all other steps whatever
	// their outcome.
	OnFinish bool `yaml:"on_finish,omitempty"`
	// After are commands to run once those of the step ended, however they did.
	After *After `yaml:"after,omitempty"`
	// OnRestart tells that a restart of the failed workflow runs the step again
	// though it passed.
	OnRestart OnRestart `yaml:"on_restart,omitempty"`
	// Outputs are the files of the step to keep once it ended.
	Outputs Outputs `yaml:"outputs,omitempty"`
	// Inputs are outputs of other steps whose files it has before it starts. An
	// empty list is not the same as none: it tells that there is nothing it needs.
	Inputs Inputs `yaml:"inputs,omitempty"`
	// state
	Volumes Volumes `yaml:"volumes,omitempty"`
	// network
	Ports     []string           `yaml:"ports,omitempty"`
	DNS       base.StringOrSlice `yaml:"dns,omitempty"`
	DNSSearch base.StringOrSlice `yaml:"dns_search,omitempty"`
	// backend specific
	BackendOptions map[string]any `yaml:"backend_options,omitempty"`

	// ACTIVE DEVELOPMENT BELOW

	// Docker and Kubernetes Specific
	Privileged bool `yaml:"privileged,omitempty"`

	// Undocumented
	Devices     []string `yaml:"devices,omitempty"`
	ExtraHosts  []string `yaml:"extra_hosts,omitempty"`
	NetworkMode string   `yaml:"network_mode,omitempty"`
	Tmpfs       []string `yaml:"tmpfs,omitempty"`
}

// After are commands that run once those of the step ended, however they did.
type After struct {
	Commands base.StringOrSlice `yaml:"commands"`
	// Timeout ends them when they run longer.
	Timeout base.Timeout `yaml:"timeout,omitempty"`
}

// UnmarshalYAML implements the Unmarshaler interface.
func (a *After) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: `after` has `commands` and a `timeout`; to run a step after another use `depends_on`", value.Line)
	}
	type plain After
	return value.Decode((*plain)(a))
}

func (c *Container) IsPlugin() bool {
	return len(c.Commands) == 0 &&
		len(c.Entrypoint) == 0 &&
		len(c.Environment) == 0
}

func (c *Container) IsTrustedCloneImage(trustedClonePlugins []string) bool {
	return c.IsPlugin() && utils.MatchImageDynamic(c.Image, trustedClonePlugins...)
}

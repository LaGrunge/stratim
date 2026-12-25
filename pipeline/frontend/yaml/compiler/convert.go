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

package compiler

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler/settings"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
)

const (
	// The pluginWorkspaceBase should not be changed, only if you are sure what you do.
	pluginWorkspaceBase = "/woodpecker"
	// DefaultWorkspaceBase is set if not altered by the user.
	DefaultWorkspaceBase = pluginWorkspaceBase
)

func (c *Compiler) createProcess(container *yaml_types.Container, workflow *yaml_types.Workflow, stepType backend_types.StepType) (*backend_types.Step, error) {
	var (
		uuid = ulid.Make()

		detached   bool
		workingDir string

		privileged  = container.Privileged
		networkMode = container.NetworkMode
	)

	workspaceBase := c.workspaceBase
	if container.IsPlugin() {
		// plugins have a predefined workspace base to not tamper with entrypoint executables
		workspaceBase = pluginWorkspaceBase
	}
	workspaceVolume := fmt.Sprintf("%s_default:%s", c.prefix, workspaceBase)

	networks := []backend_types.Conn{
		{
			Name:    fmt.Sprintf("%s_default", c.prefix),
			Aliases: []string{container.Name},
		},
	}
	for _, network := range c.networks {
		networks = append(networks, backend_types.Conn{
			Name: network,
		})
	}

	extraHosts := make([]backend_types.HostAlias, len(container.ExtraHosts))
	for i, extraHost := range container.ExtraHosts {
		name, ip, ok := strings.Cut(extraHost, ":")
		if !ok {
			return nil, &ErrExtraHostFormat{host: extraHost}
		}
		extraHosts[i].Name = name
		extraHosts[i].IP = ip
	}

	// always mount the workspace volume: it references config.Volume, which the
	// backend provisions, so steps mount the volume the backend actually creates
	volumes := []string{workspaceVolume}
	volumes = append(volumes, c.volumes...)
	for _, volume := range container.Volumes.Volumes {
		volumes = append(volumes, volume.String())
	}

	// append default environment variables
	environment := make(map[string]string)
	maps.Copy(environment, c.env)

	if !container.IsPlugin() {
		maps.Copy(environment, c.nonPluginEnv)
		// the revisions the server resolved are what the checkouts hold: a
		// variable of a manual run or a cron does not name others
		for k, v := range c.env {
			if strings.HasPrefix(k, "CI_CHECKOUT_") {
				environment[k] = v
			}
		}
	}

	workspaceDir := path.Join(workspaceBase, c.workspacePath)
	environment["CI_WORKSPACE"] = workspaceDir

	// a finalizer is never detached
	if stepType == backend_types.StepTypeService || container.Detached && !isFinalizer(container, stepType) {
		detached = true
	}

	workingDir = c.stepWorkingDir(container)

	getSecretValue := func(name string) (string, error) {
		name = strings.ToLower(name)
		secret, ok := c.secrets[name]
		if !ok {
			return "", fmt.Errorf("secret %q not found", name)
		}

		event := c.metadata.Curr.Event
		err := secret.Available(event, container)
		if err != nil {
			return "", err
		}

		return secret.Value, nil
	}

	secretMapping := make(map[string]string)

	if err := settings.ParamsToEnv(container.Settings, environment, "PLUGIN_", true, getSecretValue, secretMapping); err != nil {
		return nil, err
	}

	if err := settings.ParamsToEnv(container.Environment, environment, "", false, getSecretValue, secretMapping); err != nil {
		return nil, err
	}

	if utils.MatchImageDynamic(container.Image, c.escalated...) && container.IsPlugin() {
		privileged = true
	}

	authConfig := backend_types.Auth{}
	for _, registry := range c.registries {
		if utils.MatchHostname(container.Image, registry.Hostname) {
			authConfig.Username = registry.Username
			authConfig.Password = registry.Password
			break
		}
	}

	var ports []backend_types.Port
	for _, portDef := range container.Ports {
		port, err := convertPort(portDef)
		if err != nil {
			return nil, err
		}
		ports = append(ports, port)
	}

	whenEnv := make(map[string]string)
	maps.Copy(whenEnv, c.env)
	maps.Copy(whenEnv, c.nonPluginEnv)

	runOn := stepRunOn(container, stepType, c.metadata, whenEnv)
	// for agents from before RunOn, and all a step needs when it lists only
	// those: failure covers timeout and killed there
	onSuccess := slices.Contains(runOn, pipeline.StatusSuccess)
	onFailure := slices.Contains(runOn, pipeline.StatusFailure)
	if !slices.ContainsFunc(runOn, func(status string) bool {
		return status != pipeline.StatusSuccess && status != pipeline.StatusFailure
	}) {
		runOn = nil
	}

	outputs, err := stepOutputs(container, workspaceBase, workspaceDir)
	if err != nil {
		return nil, err
	}

	inputs, err := stepInputs(container, workspaceBase, workspaceDir)
	if err != nil {
		return nil, err
	}

	failure := container.Failure
	if container.Failure == "" {
		failure = string(metadata.FailureFail)
	}

	// TODO: remove with version 4.x
	if c.forceIgnoreServiceFailure && detached {
		failure = string(metadata.FailureIgnore)
	}

	var after *backend_types.After
	if container.After != nil {
		after = &backend_types.After{
			Commands: container.After.Commands,
			Timeout:  min(cmp.Or(time.Duration(container.After.Timeout), DefaultAfterTimeout), MaxAfterTimeout),
		}
	}

	return &backend_types.Step{
		Name:           container.Name,
		UUID:           uuid.String(),
		Type:           stepType,
		Image:          container.Image,
		Pull:           container.Pull,
		Detached:       detached,
		Timeout:        time.Duration(container.Timeout),
		StallAfter:     time.Duration(container.StallAfter),
		Privileged:     privileged,
		WorkingDir:     workingDir,
		WorkspaceBase:  workspaceBase,
		Environment:    environment,
		SecretMapping:  secretMapping,
		Commands:       container.Commands,
		Entrypoint:     container.Entrypoint,
		ExtraHosts:     extraHosts,
		Volumes:        volumes,
		Tmpfs:          container.Tmpfs,
		Devices:        container.Devices,
		Networks:       networks,
		DNS:            container.DNS,
		DNSSearch:      container.DNSSearch,
		AuthConfig:     authConfig,
		OnSuccess:      onSuccess,
		OnFailure:      onFailure,
		RunOn:          runOn,
		Failure:        failure,
		NetworkMode:    networkMode,
		Ports:          ports,
		BackendOptions: container.BackendOptions,
		WorkflowLabels: workflow.Labels,
		After:          after,
		Outputs:        outputs,
		NoOutputs:      container.Outputs.None(),
		Inputs:         inputs,
		InputsDeclared: container.Inputs != nil,
		OnRestart:      string(container.OnRestart),
	}, nil
}

// stepOutputs are the outputs of a step whose workspace is at base, with the
// workflow's working directory dir in it.
func stepOutputs(container *yaml_types.Container, base, dir string) ([]*backend_types.Output, error) {
	if len(container.Outputs) == 0 {
		return nil, nil
	}
	base = path.Clean(base)
	below := belowBase(base, dir)
	var outputs []*backend_types.Output
	for _, o := range container.Outputs {
		if err := o.Check(); err != nil {
			return nil, fmt.Errorf("step %q: %w", container.Name, err)
		}
		globs, fromBase, err := o.Resolve(base, dir)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", container.Name, err)
		}
		when := o.When
		if when == yaml_types.OutputAlways {
			when = ""
		}
		outputs = append(outputs, &backend_types.Output{Name: o.Name, Paths: globs, Dir: below, FromBase: fromBase, When: when, Keep: time.Duration(o.Keep)})
	}
	return outputs, nil
}

func belowBase(base, dir string) string {
	return strings.TrimPrefix(strings.TrimPrefix(dir, strings.TrimSuffix(base, "/")), "/")
}

// stepInputs are the inputs of a step, base and dir as in stepOutputs. Which of
// a matrix those of another workflow are of is not known here.
func stepInputs(container *yaml_types.Container, base, dir string) ([]*backend_types.Input, error) {
	if err := container.Inputs.CheckAll(); err != nil {
		return nil, fmt.Errorf("step %q: %w", container.Name, err)
	}
	base = path.Clean(base)
	var inputs []*backend_types.Input
	for _, in := range container.Inputs {
		at, err := in.Resolve(base, dir)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", container.Name, err)
		}
		inputs = append(inputs, &backend_types.Input{
			Step: in.Step, Output: in.Output, Workflow: in.Workflow, Path: at, Dir: belowBase(base, dir), Optional: in.Optional, Default: in.Default,
		})
	}
	return inputs, nil
}

// isFinalizer reports whether container is a finalizer: on_finish is for
// steps, a service or a clone step ignores it.
func isFinalizer(container *yaml_types.Container, stepType backend_types.StepType) bool {
	return container.OnFinish && (stepType == backend_types.StepTypeCommands || stepType == backend_types.StepTypePlugin)
}

// stepRunOn lists the outcomes so far a step runs after, from its
// when.status: success when no status filters it, any outcome for a
// finalizer then (failure covers timeout and killed).
func stepRunOn(container *yaml_types.Container, stepType backend_types.StepType, m metadata.Metadata, whenEnv map[string]string) []string {
	statuses, unfiltered := container.When.MatchingStatuses(m, false, whenEnv)
	if unfiltered {
		defaults := []string{pipeline.StatusSuccess}
		if isFinalizer(container, stepType) {
			defaults = append(defaults, pipeline.StatusFailure)
		}
		for _, status := range defaults {
			if !slices.Contains(statuses, status) {
				statuses = append(statuses, status)
			}
		}
	}
	return statuses
}

func (c *Compiler) stepWorkingDir(container *yaml_types.Container) string {
	if path.IsAbs(container.Directory) {
		return container.Directory
	}
	base := c.workspaceBase
	if container.IsPlugin() {
		base = pluginWorkspaceBase
	}
	return path.Join(base, c.workspacePath, container.Directory)
}

func convertPort(portDef string) (backend_types.Port, error) {
	var err error
	var port backend_types.Port

	number, protocol, _ := strings.Cut(portDef, "/")
	port.Protocol = protocol

	portNumber, err := strconv.ParseUint(number, 10, 16)
	if err != nil {
		return port, err
	}
	port.Number = uint16(portNumber)

	return port, nil
}

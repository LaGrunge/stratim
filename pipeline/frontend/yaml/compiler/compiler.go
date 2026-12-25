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
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"time"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

const (
	defaultCloneName = "clone"
)

// Registry represents registry credentials.
type Registry struct {
	Hostname string
	Username string
	Password string
}

type Secret struct {
	Name           string
	Value          string
	AllowedPlugins []string
	Events         []metadata.Event
}

func (s *Secret) Available(event metadata.Event, container *yaml_types.Container) error {
	onlyAllowSecretForPlugins := len(s.AllowedPlugins) > 0
	if onlyAllowSecretForPlugins && !container.IsPlugin() {
		return fmt.Errorf("secret %q is only allowed to be used by plugins (a filter has been set on the secret). Note: Image filters do not work for normal steps", s.Name)
	}

	if onlyAllowSecretForPlugins && !utils.MatchImageDynamic(container.Image, s.AllowedPlugins...) {
		return fmt.Errorf("secret %q is not allowed to be used with image %q by step %q", s.Name, container.Image, container.Name)
	}

	if !s.Match(event) {
		return fmt.Errorf("secret %q is not allowed to be used with pipeline event %q", s.Name, event)
	}

	return nil
}

// Match returns true if an image and event match the restricted list.
// Note that EventPullClosed are treated as EventPull.
func (s *Secret) Match(event metadata.Event) bool {
	// if there is no filter set secret matches all webhook events
	if len(s.Events) == 0 {
		return true
	}
	// treat all pull events the same way
	if event.IsPull() {
		event = metadata.EventPull
	}
	// one match is enough
	return slices.Contains(s.Events, event)
}

// Compiler compiles the yaml.
type Compiler struct {
	local                   bool
	escalated               []string
	prefix                  string
	volumes                 []string
	networks                []string
	env                     map[string]string
	nonPluginEnv            map[string]string
	cloneEnv                map[string]string
	workspaceBase           string
	workspacePath           string
	metadata                metadata.Metadata
	registries              []Registry
	secrets                 map[string]Secret
	defaultClonePlugin      string
	trustedClonePlugins     []string
	securityTrustedPipeline bool
	// runs, if set, tells which steps to compile, see WithSteps.
	runs func(StepRef) bool
	// TODO: remove with version 4.x
	forceIgnoreServiceFailure bool
}

// New creates a new Compiler with options.
func New(opts ...Option) *Compiler {
	compiler := &Compiler{
		env:                 make(map[string]string),
		nonPluginEnv:        make(map[string]string),
		cloneEnv:            make(map[string]string),
		secrets:             make(map[string]Secret),
		defaultClonePlugin:  constant.DefaultClonePlugin,
		trustedClonePlugins: constant.TrustedClonePlugins,
	}
	for _, opt := range opts {
		opt(compiler)
	}
	return compiler
}

// Compile compiles the YAML configuration to the pipeline intermediate
// representation configuration format.
func (c *Compiler) Compile(conf *yaml_types.Workflow) (*backend_types.Config, error) {
	config := new(backend_types.Config)

	whenEnv := c.whenEnv()

	if match, err := conf.When.Match(c.metadata, true, whenEnv); !match && err == nil {
		// This pipeline does not match the configured filter so return an empty config and stop further compilation.
		// An empty pipeline will just be skipped completely.
		return config, nil
	} else if err != nil {
		return nil, err
	}

	// create a default volume
	config.Volume = fmt.Sprintf("%s_default", c.prefix)

	// create a default network
	config.Network = fmt.Sprintf("%s_default", c.prefix)

	// create secrets for mask
	for _, sec := range c.secrets {
		config.Secrets = append(config.Secrets, &backend_types.Secret{
			Name:  sec.Name,
			Value: sec.Value,
		})
	}

	// overrides the default workspace paths when specified
	// in the YAML file.
	if len(conf.Workspace.Base) != 0 {
		c.workspaceBase = path.Clean(conf.Workspace.Base)
	}
	if len(conf.Workspace.Path) != 0 {
		c.workspacePath = path.Clean(conf.Workspace.Path)
	}

	// the checkouts with a path come first: the workflow's own repository
	// may be cloned inside one
	checkouts, err := c.checkoutStage(conf)
	if err != nil {
		return nil, err
	}
	place := make(places)
	if checkouts != nil {
		for _, step := range checkouts.Steps {
			step.N = place.next(KindOf(step, false), step.Name)
		}
		config.Stages = append(config.Stages, checkouts)
	}

	// add default clone step
	if !c.local && len(conf.Clone.ContainerList) == 0 && !conf.SkipClone && len(c.defaultClonePlugin) != 0 {
		cloneSettings := map[string]any{"depth": "0"}
		if c.metadata.Curr.Event == metadata.EventTag {
			cloneSettings["tags"] = "true"
		}
		container := &yaml_types.Container{
			Name:        defaultCloneName,
			Image:       c.defaultClonePlugin,
			Settings:    cloneSettings,
			Environment: make(map[string]any),
		}
		step, err := c.createProcess(container, conf, backend_types.StepTypeClone)
		if err != nil {
			return nil, err
		}

		maps.Copy(step.Environment, c.cloneEnv)

		stage := new(backend_types.Stage)
		stage.Steps = append(stage.Steps, step)

		config.Stages = append(config.Stages, stage)
	} else if !c.local && !conf.SkipClone {
		for _, container := range conf.Clone.ContainerList {
			n := place.next(StepKindClone, container.Name)
			if match, err := container.When.Match(c.metadata, false, whenEnv); !match && err == nil {
				continue
			} else if err != nil {
				return nil, err
			}

			stage := new(backend_types.Stage)

			step, err := c.createProcess(container, conf, backend_types.StepTypeClone)
			if err != nil {
				return nil, err
			}
			step.N = n

			// only inject netrc if it's a trusted repo or a trusted plugin
			if c.securityTrustedPipeline || (container.IsPlugin() && container.IsTrustedCloneImage(c.trustedClonePlugins)) {
				maps.Copy(step.Environment, c.cloneEnv)
			}

			stage.Steps = append(stage.Steps, step)

			config.Stages = append(config.Stages, stage)
		}
	}

	// add services steps
	if len(conf.Services.ContainerList) != 0 {
		stage := new(backend_types.Stage)

		for _, container := range conf.Services.ContainerList {
			n := place.next(StepKindService, container.Name)
			if match, err := container.When.Match(c.metadata, false, whenEnv); !match && err == nil {
				continue
			} else if err != nil {
				return nil, err
			}

			step, err := c.createProcess(container, conf, backend_types.StepTypeService)
			if err != nil {
				return nil, err
			}
			step.N = n

			stage.Steps = append(stage.Steps, step)
		}
		config.Stages = append(config.Stages, stage)
	}

	// add pipeline steps
	stepNames := make(map[string]struct{}, len(conf.Steps.ContainerList))
	finalizerNames := make(map[string]struct{})
	for _, container := range conf.Steps.ContainerList {
		stepNames[container.Name] = struct{}{}
		if container.OnFinish {
			finalizerNames[container.Name] = struct{}{}
		}
	}

	// finalizers run after all other steps, so they are staged apart: a
	// dependency of one on another step is met by then
	steps := make([]*dagCompilerStep, 0, len(conf.Steps.ContainerList))
	var finalizers []*dagCompilerStep
	placeOf := make(map[*yaml_types.Container]int, len(conf.Steps.ContainerList))
	for _, container := range conf.Steps.ContainerList {
		kind := StepKindStep
		if container.OnFinish {
			kind = StepKindFinalizer
		}
		placeOf[container] = place.next(kind, container.Name)
	}
	selected, err := c.Selected(conf)
	if err != nil {
		return nil, err
	}
	offers := yaml_types.OffersOf(selected.Steps)
	given := make(map[string]yaml_types.Inputs, len(selected.Steps))
	for pos, container := range selected.Steps {
		n := placeOf[container]
		if all := container.Inputs.Expand(container.Name, offers); len(all) > yaml_types.MaxInputs {
			return nil, fmt.Errorf("step '%s' has more than %d inputs, with all that */<output> is of: have one step put the files of some together", container.Name, yaml_types.MaxInputs)
		} else if container.Inputs != nil {
			with := *container
			with.Inputs = all
			container = &with
			given[container.Name] = all
		}
		stepType := backend_types.StepTypeCommands
		if container.IsPlugin() {
			stepType = backend_types.StepTypePlugin
		}
		step, err := c.createProcess(container, conf, stepType)
		if err != nil {
			return nil, err
		}
		step.N = n

		// only inject netrc if it's a trusted repo or a trusted plugin
		if c.securityTrustedPipeline || (container.IsPlugin() && container.IsTrustedCloneImage(c.trustedClonePlugins)) {
			maps.Copy(step.Environment, c.cloneEnv)
		}

		dagStep := &dagCompilerStep{
			step:      step,
			position:  pos,
			name:      container.Name,
			dependsOn: container.DependsOn,
		}
		if !container.OnFinish {
			for _, dep := range container.DependsOn {
				if _, ok := finalizerNames[dep.Name]; ok {
					return nil, &ErrStepDependsOnFinalizer{name: container.Name, dep: dep.Name}
				}
			}
			steps = append(steps, dagStep)
			continue
		}
		var ownDeps constraint.DependsOn
		for _, dep := range container.DependsOn {
			if _, isStep := stepNames[dep.Name]; isStep {
				if _, isFinalizer := finalizerNames[dep.Name]; !isFinalizer {
					step.Finishes = append(step.Finishes, dep.Name)
					continue
				}
			}
			ownDeps = append(ownDeps, dep)
		}
		dagStep.dependsOn = ownDeps
		finalizers = append(finalizers, dagStep)
	}

	stepStages, finalizerStages, err := c.stagesOf(steps, finalizers, stepNames, finalizerNames)
	if err != nil {
		return nil, explainInputs(err, given, selected.Unfed)
	}
	for _, stage := range finalizerStages {
		stage.Finalizer = true
	}
	stepStages = append(stepStages, finalizerStages...)
	for _, stage := range stepStages {
		for _, step := range stage.Steps {
			if step.After != nil { // those of a stage run beside one another
				config.AfterTimeout = max(config.AfterTimeout, step.After.Timeout)
			}
		}
	}
	config.FinalizeTimeout = config.AfterTimeout
	if len(finalizers) > 0 {
		config.FinalizeTimeout += min(finalizeTimeout(finalizers), MaxFinalizeTimeout-config.AfterTimeout)
	}

	if c.runs != nil {
		config.Stages = keptStages(config.Stages, c.runs) // clones and services
	}
	config.Stages = append(config.Stages, stepStages...)

	return config, nil
}

// stagesOf stages the steps and, apart, the finalizers: each runs after those it has
// the inputs of.
func (c *Compiler) stagesOf(steps, finalizers []*dagCompilerStep, stepNames, finalizerNames map[string]struct{}) (stepStages, finalizerStages []*backend_types.Stage, err error) {
	if err := orderByInputs(steps, nil, stepNames, finalizerNames); err != nil {
		return nil, nil, err
	}
	if err := orderByInputs(finalizers, steps, stepNames, nil); err != nil {
		return nil, nil, err
	}
	if stepStages, err = compileStages(steps, stepNames, c.runsOf(false)); err != nil {
		return nil, nil, err
	}
	finalizerStages, err = compileStages(finalizers, stepNames, c.runsOf(true))
	return stepStages, finalizerStages, err
}

const (
	// DefaultFinalizeTimeout is how long a workflow's finalizers may run in
	// all, unless their own timeouts add up to more.
	DefaultFinalizeTimeout = 10 * time.Minute
	// MaxFinalizeTimeout caps that, with the `after` of steps: finalizers may run after the workflow's
	// timeout, so they have to end by themselves.
	MaxFinalizeTimeout = time.Hour
	// DefaultAfterTimeout is how long the `after` of a step may run if it does not tell.
	DefaultAfterTimeout = 10 * time.Minute
	// MaxAfterTimeout caps what it may tell: the finalizers have the rest.
	MaxAfterTimeout = MaxFinalizeTimeout - DefaultFinalizeTimeout
)

// finalizeTimeout is how long the finalizers may run in all: the sum of
// their own timeouts, at least DefaultFinalizeTimeout and at most
// MaxFinalizeTimeout.
func finalizeTimeout(finalizers []*dagCompilerStep) time.Duration {
	var sum time.Duration
	for _, finalizer := range finalizers {
		sum += max(finalizer.step.Timeout, 0)
	}
	return min(max(sum, DefaultFinalizeTimeout), MaxFinalizeTimeout)
}

// compileStages stages steps by their dependencies. The stepNames are all steps
// of the config: a dependency on one of them that is not in steps was
// filtered out by its 'when' conditions. If runs is set, only the steps it takes
// are staged, once all were found to stage.
func compileStages(steps []*dagCompilerStep, stepNames map[string]struct{}, runs func(*backend_types.Step) bool) ([]*backend_types.Stage, error) {
	dag := newDAGCompiler(steps)
	isDAG := dag.isDAG() // compile resolves the dependencies
	stages, err := dag.compile()
	if err != nil {
		// If the missing dep exists in the config but isn't in the surviving
		// step list, it was filtered out by its 'when' conditions. Surface a
		// more actionable error.
		if missingDepErr, ok := errors.AsType[*ErrStepMissingDependency](err); ok {
			if _, inConfig := stepNames[missingDepErr.dep]; inConfig {
				return nil, &ErrStepFilteredDependency{name: missingDepErr.name, dep: missingDepErr.dep}
			}
		}
		return nil, err
	}
	if runs != nil {
		return dag.compileKept(isDAG, runs)
	}
	return stages, nil
}

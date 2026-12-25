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

package linter

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xeipuuv/gojsonschema"
	"go.uber.org/multierr"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter/schema"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/utils"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

// networkModeNone is a const we use to check to allow to drop network completely
// this should be exempt from privileged action as it makes the container even more unprivileged.
const networkModeNone = "none"

// A Linter lints a pipeline configuration.
type Linter struct {
	trusted             TrustedConfiguration
	privilegedPlugins   *[]string
	trustedClonePlugins *[]string
	// variables the run has, if known: see lintCommandVariables
	variables map[string]string
	// cache keeps what the raw text of configs shows (WithCache)
	cache *Cache
}

type TrustedConfiguration struct {
	Network  bool
	Volumes  bool
	Security bool
}

// New creates a new Linter with options.
func New(opts ...Option) *Linter {
	linter := new(Linter)
	for _, opt := range opts {
		opt(linter)
	}
	return linter
}

type WorkflowConfig struct {
	// File is the path to the configuration file.
	File string

	// RawConfig is the raw configuration.
	RawConfig string

	// Config is the parsed configuration.
	Workflow *types.Workflow
}

// Lint lints the configuration.
func (l *Linter) Lint(configs []*WorkflowConfig) error {
	var linterErr error

	for _, config := range configs {
		if err := l.lintFile(config); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
	}

	return linterErr
}

func (l *Linter) lintFile(config *WorkflowConfig) error {
	var linterErr error

	if len(config.Workflow.Steps.ContainerList) == 0 {
		linterErr = multierr.Append(linterErr, newLinterError("Invalid or missing `steps` section", config.File, "steps", false))
	}

	if err := l.lintCloneSteps(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}

	if err := l.lintContainers(config, "clone"); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := l.lintContainers(config, "steps"); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := l.lintContainers(config, "services"); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := lintWorkflowInputs(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := lintUnseen(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := l.lintServiceNames(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}

	raw := l.cache.findings(config)
	if raw.err != nil {
		linterErr = multierr.Append(linterErr, raw.err)
	}
	if err := lintPriority(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := lintCheckout(config); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}
	if err := l.lintCommandVariables(config, raw); err != nil {
		linterErr = multierr.Append(linterErr, err)
	}

	return linterErr
}

// readRaw lints what config's raw text shows, whatever the run. It is
// not a method of Linter: what it finds is kept by file and text alone
// (Cache), so it must not depend on how a linter is configured.
func readRaw(config *WorkflowConfig) *rawFindings {
	found := new(rawFindings)
	if err := lintSchema(config); err != nil {
		found.err = multierr.Append(found.err, err)
	}
	if err := lintDeprecations(config); err != nil {
		found.err = multierr.Append(found.err, err)
	}
	if err := lintBadHabits(config); err != nil {
		found.err = multierr.Append(found.err, err)
	}
	if err := lintParams(config); err != nil {
		found.err = multierr.Append(found.err, err)
	}
	found.commandNames, found.declared = commandVariables(config)
	return found
}

func (l *Linter) lintCloneSteps(config *WorkflowConfig) error {
	if len(config.Workflow.Clone.ContainerList) == 0 {
		return nil
	}

	trustedClonePlugins := constant.TrustedClonePlugins
	if l.trustedClonePlugins != nil {
		trustedClonePlugins = *l.trustedClonePlugins
	}

	var linterErr error
	for _, container := range config.Workflow.Clone.ContainerList {
		if !utils.MatchImageDynamic(container.Image, trustedClonePlugins...) {
			linterErr = multierr.Append(
				linterErr,
				newLinterError(
					"Specified clone image does not match allow list, netrc is not injected",
					config.File, fmt.Sprintf("clone.%s", container.Name), true,
				),
			)
		}
	}
	return linterErr
}

// lintServiceNames rejects services sharing a name. A service's name becomes
// the network alias other containers address it by, so two services with the
// same name make that hostname resolve to either of them at random.
func (l *Linter) lintServiceNames(config *WorkflowConfig) error {
	var linterErr error

	seen := make(map[string]struct{}, len(config.Workflow.Services.ContainerList))
	for _, container := range config.Workflow.Services.ContainerList {
		if _, ok := seen[container.Name]; ok {
			linterErr = multierr.Append(
				linterErr,
				newLinterError(
					fmt.Sprintf("Service names must be unique, `%s` is used more than once", container.Name),
					config.File, fmt.Sprintf("services.%s", container.Name), false,
				),
			)
			continue
		}
		seen[container.Name] = struct{}{}
	}

	return linterErr
}

func (l *Linter) lintContainers(config *WorkflowConfig, area string) error {
	var linterErr error

	var containers []*types.Container

	switch area {
	case "clone":
		containers = config.Workflow.Clone.ContainerList
	case "steps":
		containers = config.Workflow.Steps.ContainerList
	case "services":
		containers = config.Workflow.Services.ContainerList
	}

	for _, container := range containers {
		if area == "clone" && container.Detached {
			linterErr = multierr.Append(linterErr, newLinterError(
				"A clone step cannot be detached: the steps start with what it cloned", config.File, fmt.Sprintf("clone.%s.detach", container.Name), false,
			))
		}
		if err := l.lintImage(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintTrusted(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintSettings(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintPrivilegedPlugins(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintContainerDeprecations(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintDependsOn(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := l.lintOnFinish(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := lintOutputs(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := lintInputs(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := lintAfter(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
		if err := lintOnRestart(config, container, area); err != nil {
			linterErr = multierr.Append(linterErr, err)
		}
	}

	return linterErr
}

// lintOnFinish checks the finalizers: steps only, never detached, and no
// other step depends on one, as they run after all others.
func (l *Linter) lintOnFinish(config *WorkflowConfig, c *types.Container, area string) error {
	field := fmt.Sprintf("%s.%s", area, c.Name)
	if c.OnFinish && area != "steps" {
		return newLinterError("`on_finish` is only allowed on steps", config.File, field+".on_finish", false)
	}
	if c.OnFinish && c.Detached {
		return newLinterError("An `on_finish` step cannot be detached", config.File, field+".detach", false)
	}
	if c.OnFinish || area != "steps" {
		return nil
	}

	var linterErr error
	for _, dep := range c.DependsOn {
		if slices.ContainsFunc(
			config.Workflow.Steps.ContainerList,
			func(step *types.Container) bool { return dep.Name == step.Name && step.OnFinish },
		) {
			linterErr = multierr.Append(
				linterErr,
				newLinterError(
					fmt.Sprintf("Cannot depend on `%s`: an `on_finish` step runs after all other steps", dep.Name),
					config.File, field+".depends_on", false,
				),
			)
		}
	}
	return linterErr
}

// lintOutputs checks the outputs: of steps that end before the workspace is
// removed only.
func lintOutputs(config *WorkflowConfig, c *types.Container, area string) error {
	if c.Outputs == nil {
		return nil
	}
	field := fmt.Sprintf("%s.%s.outputs", area, c.Name)
	if area != "steps" {
		return newLinterError("`outputs` is only allowed on steps", config.File, field, false)
	}
	if c.Detached {
		return newLinterError("A detached step cannot have `outputs`: it is stopped with the workflow", config.File, field, false)
	}
	root, dir := workspaceOf(config.Workflow)
	var linterErr error
	for _, o := range c.Outputs {
		if err := o.Check(); err != nil {
			linterErr = multierr.Append(linterErr, newLinterError(err.Error(), config.File, field+"."+o.Name, false))
			continue
		}
		for _, glob := range o.ReadsAll(root, dir) {
			linterErr = multierr.Append(linterErr, newLinterError(
				fmt.Sprintf("Path `%s` looks at every file of the workspace: start it with a directory", glob),
				config.File, field+"."+o.Name, true,
			))
		}
	}
	return linterErr
}

// workspaceOf gives where the workspace of a workflow is, and the working
// directory in it: if the config does not tell, that is of the repo's address,
// which is not known here.
func workspaceOf(workflow *types.Workflow) (root, dir string) {
	root = cmp.Or(workflow.Workspace.Base, "/woodpecker")
	return path.Clean(root), path.Join(root, cmp.Or(workflow.Workspace.Path, "src/*/*/*"))
}

func (l *Linter) lintDependsOn(config *WorkflowConfig, c *types.Container, area string) error {
	if area != "steps" {
		return nil
	}

	var linterErr error
	for _, dep := range c.DependsOn {
		if slices.ContainsFunc(
			config.Workflow.Steps.ContainerList,
			func(step *types.Container) bool { return dep.Name == step.Name },
		) {
			continue
		}
		if dep.Optional {
			continue
		}
		linterErr = multierr.Append(
			linterErr,
			newLinterError(
				"One or more of the specified dependencies do not exist",
				config.File, fmt.Sprintf("%s.%s.depends_on", area, c.Name), false,
			),
		)
	}
	return linterErr
}

func (l *Linter) lintImage(config *WorkflowConfig, c *types.Container, area string) error {
	if len(c.Image) == 0 {
		return newLinterError("Invalid or missing image", config.File, fmt.Sprintf("%s.%s", area, c.Name), false)
	}
	return nil
}

func (l *Linter) lintPrivilegedPlugins(config *WorkflowConfig, c *types.Container, area string) error {
	// lint for conflicts of https://github.com/woodpecker-ci/woodpecker/pull/3918
	if utils.MatchImage(c.Image, "plugins/docker", "plugins/gcr", "plugins/ecr", "woodpeckerci/plugin-docker-buildx") && !c.Privileged {
		msg := fmt.Sprintf("The formerly privileged plugin `%s` is no longer privileged by default, if required, add it to `WOODPECKER_PLUGINS_PRIVILEGED`", c.Image)
		// check first if user did not add them back
		if l.privilegedPlugins != nil && !utils.MatchImageDynamic(c.Image, *l.privilegedPlugins...) {
			return newLinterError(msg, config.File, fmt.Sprintf("%s.%s", area, c.Name), false)
		} else if l.privilegedPlugins == nil {
			// if linter has no info of current privileged plugins, it's just a warning
			return newLinterError(msg, config.File, fmt.Sprintf("%s.%s", area, c.Name), true)
		}
	}

	return nil
}

func (l *Linter) lintSettings(config *WorkflowConfig, c *types.Container, field string) error {
	if len(c.Settings) == 0 {
		return nil
	}
	if len(c.Commands) != 0 {
		return newLinterError("Cannot configure both `commands` and `settings`", config.File, fmt.Sprintf("%s.%s", field, c.Name), false)
	}
	if len(c.Entrypoint) != 0 {
		return newLinterError("Cannot configure both `entrypoint` and `settings`", config.File, fmt.Sprintf("%s.%s", field, c.Name), false)
	}
	if len(c.Environment) != 0 {
		return newLinterError("Should not configure both `environment` and `settings`", config.File, fmt.Sprintf("%s.%s", field, c.Name), true)
	}
	return nil
}

func (l *Linter) lintContainerDeprecations(config *WorkflowConfig, c *types.Container, field string) error {
	return nil
}

func (l *Linter) lintTrusted(config *WorkflowConfig, c *types.Container, area string) error {
	yamlPath := fmt.Sprintf("%s.%s", area, c.Name)
	errors := []string{}
	if !l.trusted.Security {
		if c.Privileged {
			errors = append(errors, "Insufficient trust level to use `privileged` mode")
		}
	}
	if !l.trusted.Network {
		if len(c.DNS) != 0 {
			errors = append(errors, "Insufficient trust level to use custom `dns`")
		}
		if len(c.DNSSearch) != 0 {
			errors = append(errors, "Insufficient trust level to use `dns_search`")
		}
		if len(c.ExtraHosts) != 0 {
			errors = append(errors, "Insufficient trust level to use `extra_hosts`")
		}
		if len(c.NetworkMode) != 0 && c.NetworkMode != networkModeNone {
			errors = append(errors, "Insufficient trust level to use `network_mode`")
		}
	}
	if !l.trusted.Volumes {
		if len(c.Devices) != 0 {
			errors = append(errors, "Insufficient trust level to use `devices`")
		}
		if len(c.Volumes.Volumes) != 0 {
			errors = append(errors, "Insufficient trust level to use `volumes`")
		}
		if len(c.Tmpfs) != 0 {
			errors = append(errors, "Insufficient trust level to use `tmpfs`")
		}
	}

	if len(errors) > 0 {
		var err error

		for _, e := range errors {
			err = multierr.Append(err, newLinterError(e, config.File, yamlPath, false))
		}

		return err
	}

	return nil
}

func lintSchema(config *WorkflowConfig) error {
	var linterErr error
	schemaErrors, err := schema.LintString(config.RawConfig)
	if err != nil {
		for _, schemaError := range schemaErrors {
			message := schemaError.Description()
			if strings.HasSuffix(schemaError.Field(), ".inputs") && schemaError.Details()["given"] == "null" {
				message += ": write `inputs: []` if the checkout is all it needs"
			}
			linterErr = multierr.Append(linterErr, newLinterError(
				message,
				config.File,
				schemaField(schemaError),
				true, // TODO: let pipelines fail if the schema is invalid
			))
		}
	}
	return linterErr
}

// schemaField is the field an error of the schema is of, a key that is unknown or missing
// itself and not what it is in; none of the whole config.
func schemaField(e gojsonschema.ResultError) string {
	field := e.Field()
	if field == gojsonschema.STRING_ROOT_SCHEMA_PROPERTY {
		field = ""
	}
	key, ok := e.Details()["property"].(string)
	switch {
	case !ok:
		return field
	case field == "":
		return key
	}
	return field + "." + key
}

// lintPriority fails a workflow whose priority is out of range: the schema
// only warns of it, and the queue would not order it as written.
func lintPriority(config *WorkflowConfig) error {
	if p := config.Workflow.Priority; p < types.MinPriority || p > types.MaxPriority {
		msg := fmt.Sprintf("`priority` must be from %d to %d, not %d", types.MinPriority, types.MaxPriority, p)
		return newLinterError(msg, config.File, "priority", false)
	}
	return nil
}

var (
	checkoutRepo = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	checkoutName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	// CheckoutPath is a relative path of plain segments, which the clone
	// takes as written: no .., no space, no leading /.
	checkoutPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
)

// lintCheckout fails a workflow whose checkout the server could not
// resolve or the steps could not tell apart: the schema only warns.
func lintCheckout(config *WorkflowConfig) error {
	var err error
	checkouts := config.Workflow.Checkout
	if len(checkouts) > types.MaxCheckouts {
		err = multierr.Append(err, newLinterError(
			fmt.Sprintf("`checkout` may list %d repositories at most, not %d", types.MaxCheckouts, len(checkouts)),
			config.File, "checkout", false,
		))
	}
	seen := make(map[string]bool, len(checkouts))
	for i, c := range checkouts {
		field := fmt.Sprintf("checkout[%d]", i)
		if !checkoutRepo.MatchString(c.Repo) {
			err = multierr.Append(err, newLinterError("`repo` must be owner/name, not "+strconv.Quote(c.Repo), config.File, field+".repo", false))
			continue
		}
		if c.Name != "" && !checkoutName.MatchString(c.Name) {
			err = multierr.Append(err, newLinterError("`name` must start with a letter and hold letters, digits and _ only, not "+strconv.Quote(c.Name), config.File, field+".name", false))
			continue
		}
		if name := c.EnvName(); seen[name] {
			err = multierr.Append(err, newLinterError("two checkouts are named "+name+": give one a `name`", config.File, field+".name", false))
		} else {
			seen[name] = true
		}
		err = multierr.Append(err, lintCheckoutClone(config, i))
	}
	return err
}

// lintCheckoutClone fails what the clone of a checkout could not do: a
// path out of the workspace, one checkout inside another, a negative
// depth, a submodule path the clone would not take as written.
func lintCheckoutClone(config *WorkflowConfig, i int) error {
	var err error
	c := config.Workflow.Checkout[i]
	field := fmt.Sprintf("checkout[%d]", i)
	if c.Path != "" {
		if !checkoutPath.MatchString(c.Path) {
			err = multierr.Append(err, newLinterError("`path` must be relative to the workspace base, with no . or .. segments, not "+strconv.Quote(c.Path), config.File, field+".path", false))
		}
		if ws := path.Clean(config.Workflow.Workspace.Path); config.Workflow.Workspace.Path != "" && types.PathWithin(c.Path, ws) {
			err = multierr.Append(err, newLinterError("`path` "+strconv.Quote(c.Path)+" is the workspace or inside it: the workflow's own repository is cloned there", config.File, field+".path", false))
		}
		for j, o := range config.Workflow.Checkout[:i] {
			if o.Path != "" && (types.PathWithin(c.Path, o.Path) || types.PathWithin(o.Path, c.Path)) {
				err = multierr.Append(err, newLinterError(fmt.Sprintf("`path` %q and checkout[%d]'s %q overlap", c.Path, j, o.Path), config.File, field+".path", false))
			}
		}
	} else if c.Depth != nil || !c.Submodules.IsZero() {
		err = multierr.Append(err, newLinterError("`depth` and `submodules` need a `path` to clone to", config.File, field+".path", false))
	}
	if c.Depth != nil && *c.Depth < 0 {
		err = multierr.Append(err, newLinterError(fmt.Sprintf("`depth` must be 0 (all) or more, not %d", *c.Depth), config.File, field+".depth", false))
	}
	for _, p := range c.Submodules.Skip {
		if !checkoutPath.MatchString(p) {
			err = multierr.Append(err, newLinterError("a submodule to skip is a path in the repository, not "+strconv.Quote(p), config.File, field+".submodules.skip", false))
		}
	}
	return err
}

func lintDeprecations(config *WorkflowConfig) error {
	parsed := new(types.Workflow)
	err := yaml.Unmarshal([]byte(config.RawConfig), parsed)
	if err != nil {
		return err
	}

	if len(parsed.RunsOn) > 0 { //nolint:staticcheck
		err = multierr.Append(err, &pipeline_errors.PipelineError{
			Type:      pipeline_errors.PipelineErrorTypeDeprecation,
			IsWarning: true,
			Message:   "Usage of `runs_on` is deprecated, use `when.status`",
			Data: &pipeline_errors.DeprecationErrorData{
				File:  config.File,
				Field: "runs_on",
				Docs:  "https://woodpecker-ci.org/docs/usage/workflow-syntax#status",
			},
		})
	}

	for _, dep := range deprecatedEnvVars {
		// TODO in next major: make this a failing lint error (IsWarning: false)
		// instead of a warning; only remove the scan once the env vars themselves
		// are removed (the major after).
		if dep.re.MatchString(config.RawConfig) {
			err = multierr.Append(err, &pipeline_errors.PipelineError{
				Type:      pipeline_errors.PipelineErrorTypeDeprecation,
				IsWarning: true,
				Message:   fmt.Sprintf("Usage of `%s` is deprecated, use `%s`", dep.old, dep.replacement),
				Data: &pipeline_errors.DeprecationErrorData{
					File: config.File,
					Docs: "https://woodpecker-ci.org/docs/usage/environment",
				},
			})
		}
	}

	return err
}

// deprecatedEnvVars lists env vars that are deprecated but still emitted as
// aliases. The linter warns when a config references one of them.
// TODO in next major: escalate the warning above to a failing lint error
// before the env vars are actually removed.
var deprecatedEnvVars = []struct {
	old         string
	replacement string
	re          *regexp.Regexp
}{
	{"CI_COMMIT_PRERELEASE", "CI_PIPELINE_RELEASE_PRE", deprecatedEnvVarRefRegexp("CI_COMMIT_PRERELEASE")},
	{"CI_COMMIT_AUTHOR_AVATAR", "CI_PIPELINE_AVATAR", deprecatedEnvVarRefRegexp("CI_COMMIT_AUTHOR_AVATAR")},
	{"CI_PREV_COMMIT_AUTHOR_AVATAR", "CI_PREV_PIPELINE_AVATAR", deprecatedEnvVarRefRegexp("CI_PREV_COMMIT_AUTHOR_AVATAR")},
}

// deprecatedEnvVarRefRegexp builds a regexp matching the substitution forms of
// an env var reference: $NAME, $$NAME and ${NAME}. A trailing word boundary on
// the bare forms avoids matching longer names (e.g. NAME vs NAME_SUFFIX).
func deprecatedEnvVarRefRegexp(name string) *regexp.Regexp {
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`\$\{` + q + `\}|\$\$?` + q + `\b`)
}

func lintBadHabits(config *WorkflowConfig) (err error) {
	parsed := new(types.Workflow)
	err = yaml.Unmarshal([]byte(config.RawConfig), parsed)
	if err != nil {
		return err
	}

	rootEventFilters := len(parsed.When.Constraints) > 0
	for _, c := range parsed.When.Constraints {
		if len(c.Event) == 0 {
			rootEventFilters = false
			break
		}
	}
	if !rootEventFilters {
		// root whens do not necessarily have an event filter, check steps
		for _, step := range parsed.Steps.ContainerList {
			var field string
			var msg string
			if len(step.When.Constraints) == 0 {
				field = fmt.Sprintf("steps.%s", step.Name)
				msg = "Consider adding a `when` block with an `event` filter to this step or the entire workflow"
			} else {
				stepEventIndex := -1
				for i, c := range step.When.Constraints {
					if len(c.Event) == 0 {
						stepEventIndex = i
						break
					}
				}
				if stepEventIndex > -1 {
					field = fmt.Sprintf("steps.%s.when[%d]", step.Name, stepEventIndex)
					msg = "Set an event filter for all steps or the entire workflow on all items of the `when` block"
				}
			}
			if field != "" {
				err = multierr.Append(err, &pipeline_errors.PipelineError{
					Type:    pipeline_errors.PipelineErrorTypeBadHabit,
					Message: msg,
					Data: &pipeline_errors.BadHabitErrorData{
						File:  config.File,
						Field: field,
						Docs:  "https://woodpecker-ci.org/docs/usage/linter#event-filter-for-all-steps",
					},
					IsWarning: true,
				})
			}
		}
	}

	return err
}

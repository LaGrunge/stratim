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

// Package ciconfig checks this repository's own CI configuration.
package ciconfig

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	go_jsonnet "github.com/google/go-jsonnet"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
	"go.woodpecker-ci.org/woodpecker/v3/server/cronconfig"
)

const (
	configDir     = "../../.woodpecker"
	repoOwner     = "LaGrunge"
	repoName      = "stratim"
	defaultBranch = "main"
)

// codeChange and docsChange are the changed files of a code change and of a
// change to the documentation only; path conditions in .woodpecker/ decide
// which workflows and steps each of them starts.
var (
	codeChange = []string{"server/server.go", "go.mod"}
	docsChange = []string{"docs/README.md"}
	// A file that is no Go code, and only some steps read.
	fixtureChange = []string{"e2e/scenarios/fixtures/01_simple_success.yaml"}

	// Steps of the test workflow that test on MariaDB, including the
	// service they share.
	mariadbSteps = []string{"mariadb", "test-e2e-mariadb", "test-e2e-mariadb-waiting", "codecov"}
)

// workspace is where the agent clones the repository to, as the server tells
// the compiler: the paths of outputs are checked against it.
var workspace = compiler.WithWorkspaceFromURL("/woodpecker", "https://github.com/"+repoOwner+"/"+repoName)

var update = flag.Bool("update", false, "rewrite the golden files of the CI")

// TestWorkflowsBuild builds .woodpecker/ the way the server does, for every
// event the repository's pipelines run on, and fails on errors the server
// would report only when such a pipeline is created: a step that depends on
// a step its conditions filter out, a lint error.
//
// It also pins the MariaDB tests to pushes to main: they once ran on pull
// requests only, and codecov, which depends on them, broke every push.
func TestWorkflowsBuild(t *testing.T) {
	prev := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.WarnLevel) // the builder traces every variable
	t.Cleanup(func() { zerolog.SetGlobalLevel(prev) })

	yamls, secrets := readConfig(t)

	tests := []struct {
		name    string
		event   metadata.Event
		branch  string
		changed []string
		// wantRuns: the event must start at least one workflow
		wantRuns bool
		// wantTest: steps the test workflow must have
		wantTest []string
		// cron is the cron's name; selected the workflow it runs, which
		// runs with its dependencies whatever their when says
		cron, selected string
		// wantWorkflows, if exact, are the workflows that run, all of them
		wantWorkflows []string
		exact         bool
		// wantReports: the perf workflows must post their report
		wantReports bool
	}{
		{name: "push to main", event: metadata.EventPush, changed: codeChange, wantRuns: true, wantTest: mariadbSteps},
		{name: "push to main, docs only", event: metadata.EventPush, changed: docsChange},
		{name: "push to main, no file list", event: metadata.EventPush},
		{name: "push to another branch", event: metadata.EventPush, branch: "feature", changed: codeChange},
		{name: "pull request", event: metadata.EventPull, changed: codeChange, wantRuns: true, wantTest: mariadbSteps},
		{name: "pull request, docs only", event: metadata.EventPull, changed: docsChange, wantRuns: true},
		{name: "pull request, a fixture only", event: metadata.EventPull, changed: fixtureChange, wantRuns: true, wantTest: []string{"test-blob-s3"}},
		{name: "pull request, no file list", event: metadata.EventPull, wantRuns: true, wantReports: true},
		{name: "tag", event: metadata.EventTag, changed: codeChange},
		{name: "cron", event: metadata.EventCron},
		{
			name: "the synthetic cron", event: metadata.EventCron, cron: "synthetic-check/nightly", selected: "synthetic-check",
			wantWorkflows: syntheticWorkflows, exact: true,
		},
		{name: "a cron of the settings", event: metadata.EventCron, cron: "synthetic", exact: true},
		{name: "manual", event: metadata.EventManual},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := metadata.Metadata{}
			m.Repo.Owner, m.Repo.Name, m.Repo.Branch = repoOwner, repoName, defaultBranch
			m.Curr.Event = tt.event
			m.Curr.Commit.Branch = defaultBranch
			if tt.branch != "" {
				m.Curr.Commit.Branch = tt.branch
			}
			m.Curr.Commit.ChangedFiles = tt.changed
			m.Curr.Cron = tt.cron
			if tt.event == metadata.EventTag {
				m.Curr.Commit.Ref = "refs/tags/v0.0.0"
			}

			b := builder.PipelineBuilder{
				Yamls:               yamls,
				RepoTrusted:         &metadata.TrustedConfiguration{},
				CompilerOptions:     []compiler.Option{compiler.WithSecret(secrets...), workspace},
				GetWorkflowMetadata: func(*builder.Workflow) metadata.Metadata { return m },
				SelectedWorkflow:    tt.selected,
				RunSelected:         tt.selected != "",
			}
			items, err := b.Build()
			require.False(t, pipeline_errors.HasBlockingErrors(err), "build: %v", err)
			if tt.wantRuns {
				assert.NotEmpty(t, items, "no workflow runs")
			}
			if tt.exact {
				var names []string
				for _, item := range items {
					names = append(names, item.Workflow.Name)
				}
				assert.ElementsMatch(t, tt.wantWorkflows, names, "the workflows that run")
			}
			if tt.selected == "synthetic-check" {
				// the awk of the big log, as synthetic.jsonnet writes it: its \n
				// once came to the step as a line break and broke the program
				cmds := stepCommands(items, "synthetic-logs", "big-log")
				require.Len(t, cmds, 1)
				assert.Contains(t, cmds[0], `..........\n", i }'`)
				assert.NotContains(t, cmds[0], "\n")
				// the finalizer prints the outcome it is given at run time: the
				// build must leave the variable for the shell
				assert.Equal(t, []string{`echo "STRATIM_PIPELINE_STATUS=$STRATIM_PIPELINE_STATUS"`},
					stepCommands(items, "synthetic-timeout", "report"))
				// the check measures the kill against the timeout the step is
				// built with
				timeouts := syntheticTimeouts(t)
				require.NotEmpty(t, timeouts)
				for _, b := range timeouts {
					step := builtStep(items, b.Workflow, b.Step)
					require.NotNilf(t, step, "%s/%s is built", b.Workflow, b.Step)
					assert.Equalf(t, time.Duration(b.TimeoutSeconds)*time.Second, step.Timeout,
						"%s/%s is built with the timeout of its budget", b.Workflow, b.Step)
				}
			}
			if tt.wantTest != nil {
				assert.Subset(t, stepNames(items, "test"), tt.wantTest, "steps of the test workflow")
			}
			if tt.wantReports {
				for _, w := range perfWorkflows {
					assertPerfReport(t, items, w, metadata.EventPull)
				}
				assertNightBases(t, items, metadata.EventPull)
			}
		})
	}
}

// perfWorkflows are the speed gates of perf.jsonnet.
var perfWorkflows = []string{"perf-server", "perf-load", "perf-bench", "perf-ui"}

// assertPerfReport: on a pull request a perf workflow has the report step,
// which posts the comment with the token on the plugin's image; on its cron
// report-nightly, without the token, and no report.
func assertPerfReport(t *testing.T, items []*builder.Item, workflow string, event metadata.Event) {
	t.Helper()
	names := stepNames(items, workflow)
	require.NotEmptyf(t, names, "%s runs", workflow)
	if event == metadata.EventPull {
		assert.NotContainsf(t, names, "report-nightly", "%s on a pull request", workflow)
		step := builtStep(items, workflow, "report")
		require.NotNilf(t, step, "%s/report is built on a pull request", workflow)
		assert.Truef(t, strings.HasPrefix(step.Image, "docker.io/lagrunge/stratim-perfreport:"), "%s/report image %s", workflow, step.Image)
		assert.Equalf(t, secretPlaceholder, step.Environment["PLUGIN_TOKEN"], "%s/report has the token", workflow)
		return
	}
	assert.NotContainsf(t, names, "report", "%s on its cron", workflow)
	step := builtStep(items, workflow, "report-nightly")
	require.NotNilf(t, step, "%s/report-nightly is built on its cron", workflow)
	assert.NotContainsf(t, step.Environment, "PLUGIN_TOKEN", "%s/report-nightly has no token", workflow)
}

// nightBases are the perf workflows compared with the bases of a night
// (U4e), and the step that reads the bases.
var nightBases = map[string]string{"perf-bench": "base", "perf-ui": "base"}

// assertNightBases: on a pull request the step of the bases has no API
// secret and takes main; on its cron, step-nightly reads the weekly base
// from the API with the cron's name, and no other step has the secret.
func assertNightBases(t *testing.T, items []*builder.Item, event metadata.Event) {
	t.Helper()
	for workflow, name := range nightBases {
		names := stepNames(items, workflow)
		if len(names) == 0 {
			continue // not this cron's workflow
		}
		if event == metadata.EventPull {
			assert.NotContainsf(t, names, name+"-nightly", "%s on a pull request", workflow)
			step := builtStep(items, workflow, name)
			require.NotNilf(t, step, "%s/%s is built on a pull request", workflow, name)
			assert.NotContainsf(t, step.Environment, "STRATIM_API_TOKEN", "%s/%s on a pull request", workflow, name)
			assert.NotContainsf(t, step.Environment, "PERF_NIGHT", "%s/%s on a pull request", workflow, name)
			continue
		}
		assert.NotContainsf(t, names, name, "%s on its cron", workflow)
		for _, other := range names {
			// the benchmarks and page tests never see the API's secrets
			if s := builtStep(items, workflow, other); other != name+"-nightly" && s != nil {
				assert.NotContainsf(t, s.Environment, "STRATIM_API_TOKEN", "%s/%s on its cron", workflow, other)
			}
		}
		step := builtStep(items, workflow, name+"-nightly")
		require.NotNilf(t, step, "%s/%s-nightly is built on its cron", workflow, name)
		assert.Equalf(t, secretPlaceholder, step.Environment["STRATIM_API_TOKEN"], "%s/%s-nightly", workflow, name)
		assert.Equalf(t, "1", step.Environment["PERF_NIGHT"], "%s/%s-nightly", workflow, name)
		assert.Equalf(t, workflow+"/nightly", step.Environment["PERF_CRON"], "%s/%s-nightly", workflow, name)
	}
}

// TestDeclaredCronsBuild builds every cron .woodpecker/ declares the way
// the server runs it (its workflow selected, with its variables), with the
// secrets restricted as secrets.libsonnet says: a secret a cron's step is
// not given to fails the build here, not the nightly run.
func TestDeclaredCronsBuild(t *testing.T) {
	prev := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.WarnLevel) // the builder traces every variable
	t.Cleanup(func() { zerolog.SetGlobalLevel(prev) })

	yamls, secrets := readConfig(t)
	crons, err := cronconfig.Desired(yamls, time.Now())
	require.NoError(t, err)
	require.NotEmpty(t, crons)
	for _, c := range crons {
		t.Run(c.Name, func(t *testing.T) {
			m := metadata.Metadata{}
			m.Repo.Owner, m.Repo.Name, m.Repo.Branch = repoOwner, repoName, defaultBranch
			m.Curr.Event = metadata.EventCron
			m.Curr.Commit.Branch = defaultBranch
			m.Curr.Cron = c.Name
			b := builder.PipelineBuilder{
				Yamls:               yamls,
				RepoTrusted:         &metadata.TrustedConfiguration{},
				CompilerOptions:     []compiler.Option{compiler.WithSecret(secrets...), workspace},
				GetWorkflowMetadata: func(*builder.Workflow) metadata.Metadata { return m },
				AdditionalEnvs:      c.Variables,
				SelectedWorkflow:    c.Workflow,
				RunSelected:         true,
			}
			items, err := b.Build()
			require.False(t, pipeline_errors.HasBlockingErrors(err), "build: %v", err)
			require.NotEmpty(t, stepNames(items, c.Workflow), "the cron's workflow runs")
			if slices.Contains(perfWorkflows, c.Workflow) {
				assertPerfReport(t, items, c.Workflow, metadata.EventCron)
			}
			if _, ok := nightBases[c.Workflow]; ok {
				assertNightBases(t, items, metadata.EventCron)
			}
		})
	}
}

// secretPlaceholder is the value of every secret in the builds here.
const secretPlaceholder = "placeholder"

// restrictedSecrets are the secrets .woodpecker/secrets.libsonnet gives to
// some events and plugin images only, as the repository's settings do: a
// build that hands one to another event or image fails, as on the server.
func restrictedSecrets(t *testing.T) map[string]compiler.Secret {
	t.Helper()
	out, err := go_jsonnet.MakeVM().EvaluateFile(filepath.Join(configDir, "secrets.libsonnet"))
	require.NoError(t, err)
	var declared map[string]struct {
		Events []metadata.Event `json:"events"`
		Images []string         `json:"images"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &declared))
	secrets := make(map[string]compiler.Secret, len(declared))
	for name, d := range declared {
		require.NotEmpty(t, d.Events, "secret %s: the events it is given to", name)
		secrets[name] = compiler.Secret{Name: name, Events: d.Events, AllowedPlugins: d.Images}
	}
	return secrets
}

// readConfig returns the config files and a placeholder for every secret
// the workflows they yield read, available to every event unless
// secrets.libsonnet restricts it.
func readConfig(t *testing.T) ([]*builder.YamlFile, []compiler.Secret) {
	t.Helper()
	var files []string
	for _, pattern := range []string{"*.yaml", "*.jsonnet", "*.libsonnet"} {
		matches, err := filepath.Glob(filepath.Join(configDir, pattern))
		require.NoError(t, err)
		files = append(files, matches...)
	}
	require.NotEmpty(t, files, "no workflows in %s", configDir)

	var yamls []*builder.YamlFile
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		yamls = append(yamls, &builder.YamlFile{Name: filepath.Join(".woodpecker", filepath.Base(f)), Data: data})
	}

	rendered, err := jsonnet.Expand(yamls)
	require.NoError(t, err)
	restricted := restrictedSecrets(t)
	seen := make(map[string]bool)
	var secrets []compiler.Secret
	for _, w := range rendered {
		var workflow any
		require.NoError(t, yaml.Unmarshal(w.Data, &workflow), w.Name)
		for _, name := range secretNames(workflow) {
			if !seen[name] {
				seen[name] = true
				secret := restricted[name]
				secret.Name, secret.Value = name, secretPlaceholder
				secrets = append(secrets, secret)
			}
		}
	}
	return yamls, secrets
}

// secretNames finds the secrets a workflow reads: every from_secret in it.
func secretNames(v any) []string {
	var names []string
	switch x := v.(type) {
	case map[string]any:
		if name, ok := x["from_secret"].(string); ok {
			names = append(names, name)
		}
		for _, e := range x {
			names = append(names, secretNames(e)...)
		}
	case []any:
		for _, e := range x {
			names = append(names, secretNames(e)...)
		}
	}
	return names
}

// TestCIGolden renders .woodpecker/ and compares each workflow with
// testdata/golden/<workflow>.yaml, so that a change to the CI shows as a
// diff of what it runs. The file names are the workflow names, which are
// also the commit status contexts branch protection requires and what the
// nightly log pruning matches (synthetic-%): renaming one is a visible
// change too. Run go test -update to rewrite them.
func TestCIGolden(t *testing.T) {
	yamls, _ := readConfig(t)
	rendered, err := jsonnet.Expand(yamls)
	require.NoError(t, err)

	const golden = "testdata/golden"
	if *update {
		require.NoError(t, os.RemoveAll(golden))
		require.NoError(t, os.MkdirAll(golden, 0o755))
	}
	var names []string
	for _, w := range rendered {
		name := jsonnet.WorkflowName(w.Name) + ".yaml"
		names = append(names, name)
		got, err := yaml.JSONToYAML(w.Data)
		require.NoError(t, err, w.Name)
		if *update {
			require.NoError(t, os.WriteFile(filepath.Join(golden, name), got, 0o600))
		}
		want, err := os.ReadFile(filepath.Join(golden, name))
		require.NoError(t, err, "golden file of %s (go test -update writes them)", w.Name)
		assert.Equal(t, string(want), string(got), "workflow %s", name)
	}
	entries, err := os.ReadDir(golden)
	require.NoError(t, err)
	var stale []string
	for _, e := range entries {
		if !slices.Contains(names, e.Name()) {
			stale = append(stale, e.Name())
		}
	}
	assert.Empty(t, stale, "golden files of workflows that no longer exist")
}

// stepNames returns the names of the steps and services of the named
// workflow, or nil when it does not run.
func stepNames(items []*builder.Item, workflow string) []string {
	var names []string
	for _, item := range items {
		if item.Workflow.Name != workflow || item.Config == nil {
			continue
		}
		for _, stage := range item.Config.Stages {
			for _, step := range stage.Steps {
				names = append(names, step.Name)
			}
		}
	}
	return names
}

// TestBinariesByChange: the UI is in the server alone, so a change of it does not
// build the agent and the CLI; a release, or a change of how binaries are made, builds all.
func TestBinariesByChange(t *testing.T) {
	server := []string{"clone", "build-web-next", "prepare", "cross-compile-server", "build-tarball", "build-deb-rpm", "checksums"}
	all := append([]string{"build-agent", "build-cli", "build-deb-rpm-tools"}, server...)
	yamls, secrets := readConfig(t)
	for _, tt := range []struct {
		name    string
		event   metadata.Event
		changed []string
		want    []string
	}{
		{"the UI", metadata.EventPull, []string{"web-next/src/main.tsx"}, server},
		{"the UI and Go", metadata.EventPull, []string{"web-next/src/main.tsx", "agent/runner.go"}, server},
		{"the Makefile", metadata.EventPull, []string{"Makefile"}, all},
		{"the UI and the config", metadata.EventPull, []string{"web-next/src/main.tsx", ".woodpecker/binaries.jsonnet"}, all},
		{"Go only", metadata.EventPull, []string{"agent/runner.go"}, nil},
		{"a release", metadata.EventTag, nil, all},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := metadata.Metadata{}
			m.Repo.Owner, m.Repo.Name, m.Repo.Branch = repoOwner, repoName, defaultBranch
			m.Curr.Event, m.Curr.Commit.Branch, m.Curr.Commit.ChangedFiles = tt.event, defaultBranch, tt.changed
			if tt.event == metadata.EventTag {
				m.Curr.Commit.Ref = "refs/tags/v0.0.0"
			}
			b := builder.PipelineBuilder{
				Yamls:               yamls,
				RepoTrusted:         &metadata.TrustedConfiguration{},
				CompilerOptions:     []compiler.Option{compiler.WithSecret(secrets...), workspace},
				GetWorkflowMetadata: func(*builder.Workflow) metadata.Metadata { return m },
			}
			items, err := b.Build()
			require.False(t, pipeline_errors.HasBlockingErrors(err), "build: %v", err)
			assert.ElementsMatch(t, tt.want, stepNames(items, "binaries"))
		})
	}
}

// syntheticWorkflows are those the nightly synthetic cron runs.
var syntheticWorkflows = []string{"synthetic-check", "synthetic-logs", "synthetic-parallel-a", "synthetic-parallel-b", "synthetic-stall", "synthetic-tests", "synthetic-timeout"}

// TestCrons: the server makes the crons of .woodpecker/: the synthetic
// one, nightly at 03:00 UTC, and the perf workflows' after it, one after the
// other, at the full scale.
func TestCrons(t *testing.T) {
	yamls, _ := readConfig(t)
	crons, err := cronconfig.Desired(yamls, time.Now())
	require.NoError(t, err)
	want := map[string]string{
		"synthetic-check/nightly": "0 3 * * *",
		"perf-server/nightly":     "30 3 * * *",
		"perf-load/nightly":       "0 4 * * *",
		"perf-bench/nightly":      "30 4 * * *",
		"perf-ui/nightly":         "0 5 * * *",
	}
	got := make(map[string]string, len(crons))
	for _, c := range crons {
		got[c.Name] = c.Schedule
		assert.Equal(t, "UTC", c.Timezone, c.Name)
		workflow, _, _ := strings.Cut(c.Name, "/")
		assert.Equal(t, workflow, c.Workflow)
		if strings.HasPrefix(c.Name, "perf-") {
			assert.Equal(t, map[string]string{"PERF_SCALE": "full"}, c.Variables, c.Name)
		} else {
			assert.Empty(t, c.Variables, c.Name)
		}
	}
	assert.Equal(t, want, got)
}

// stepCommands are the commands of a workflow's step.
func stepCommands(items []*builder.Item, workflow, step string) []string {
	if s := builtStep(items, workflow, step); s != nil {
		return s.Commands
	}
	return nil
}

// builtStep is the step of a workflow as the build made it, or nil.
func builtStep(items []*builder.Item, workflow, step string) *backend_types.Step {
	for _, item := range items {
		if item.Workflow.Name != workflow || item.Config == nil {
			continue
		}
		for _, stage := range item.Config.Stages {
			for _, s := range stage.Steps {
				if s.Name == step {
					return s
				}
			}
		}
	}
	return nil
}

// syntheticTimeouts are the timeout budgets of the synthetic check, as
// much of them as this test reads.
func syntheticTimeouts(t *testing.T) []struct {
	Workflow       string `json:"workflow"`
	Step           string `json:"step"`
	TimeoutSeconds int64  `json:"timeout_seconds"`
} {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(configDir, "synthetic", "budgets.json"))
	require.NoError(t, err)
	var budgets struct {
		Timeouts []struct {
			Workflow       string `json:"workflow"`
			Step           string `json:"step"`
			TimeoutSeconds int64  `json:"timeout_seconds"`
		} `json:"timeouts"`
	}
	require.NoError(t, json.Unmarshal(data, &budgets))
	return budgets.Timeouts
}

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

package builder

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
)

func outlineOf(t *testing.T, vars, files map[string]string) map[string]*Outline {
	t.Helper()
	return outlineBy(t, PipelineBuilder{
		GetWorkflowMetadata: (&testMetadata{pipelineEvent: "manual", branch: "main"}).GetWorkflowMetadata,
		AdditionalEnvs:      vars,
	}, files)
}

func outlineBy(t *testing.T, b PipelineBuilder, files map[string]string) map[string]*Outline {
	t.Helper()
	b.RepoTrusted = &metadata.TrustedConfiguration{}
	for name, data := range files {
		b.Yamls = append(b.Yamls, &YamlFile{Name: name, Data: []byte(data)})
	}
	list, err := b.Outline()
	require.NoError(t, err)
	outlines := make(map[string]*Outline, len(list))
	for _, o := range list {
		outlines[o.Name] = o
	}
	return outlines
}

func TestOutlineUnmet(t *testing.T) {
	t.Parallel()

	const steps = "steps: [{name: a, image: a}]\n"
	files := map[string]string{
		"runs":   "depends_on: [lint, {name: docs, optional: true}]\n" + steps,
		"cron":   "when: {event: cron}\n" + steps,
		"steps":  "steps: [{name: a, image: a, when: {event: push}}, {name: b, image: a, when: {event: [tag, push]}}]\n",
		"one":    "steps: [{name: a, image: a, when: {event: push}}, {name: b, image: a}]\n",
		"full":   "params: {TIER: light}\nwhen: {evaluate: 'TIER == \"full\"'}\n" + steps,
		"matrix": "matrix: {GO: ['1', '2']}\nwhen: {evaluate: 'GO == \"2\"'}\n" + steps,
		"broken": "steps: [{name: a, image: a}\n",
	}
	got := outlineOf(t, nil, files)
	require.Len(t, got, len(files))
	assert.Nil(t, got["runs"].Unmet)
	assert.Equal(t, []string{"lint"}, got["runs"].DependsOn, "what it cannot run without")
	assert.Equal(t, &constraint.Unmet{Kind: constraint.UnmetEvent, Want: []string{"cron"}}, got["cron"].Unmet)
	assert.Equal(t, &constraint.Unmet{Kind: constraint.UnmetEvent, Want: []string{"push", "tag"}}, got["steps"].Unmet, "none of its steps runs")
	assert.Nil(t, got["one"].Unmet, "a step runs")
	assert.Equal(t, &constraint.Unmet{Kind: constraint.UnmetEvaluate, Want: []string{`TIER == "full"`}}, got["full"].Unmet)
	assert.Nil(t, got["matrix"].Unmet, "one of the matrix runs")
	assert.Error(t, got["broken"].Err)
	assert.NoError(t, got["runs"].Err, "the others are told")

	assert.Nil(t, outlineOf(t, map[string]string{"TIER": "full"}, files)["full"].Unmet)
}

func TestOutlineParams(t *testing.T) {
	t.Parallel()

	files := map[string]string{"build": `
params:
  TIER: {default: light, options: [light, full], description: how much}
  TAG: v-${CI_COMMIT_BRANCH}
  IMAGE: {default: 'app:${TAG}', options: ['app:${TAG}', other]}
steps: [{name: a, image: a}]
`}
	params := func(vars map[string]string) []OutlineParam {
		return outlineOf(t, vars, files)["build"].Params
	}
	assert.Equal(t, []OutlineParam{
		{Name: "TIER", Description: "how much", Default: "light", Options: []string{"light", "full"}},
		{Name: "TAG", Default: "v-main"},
		{Name: "IMAGE", Default: "app:v-main", Options: []string{"app:v-main", "other"}},
	}, params(nil))
	got := params(map[string]string{"TIER": "full", "TAG": "v2"})
	assert.Equal(t, "light", got[0].Default, "the default is told, not the value given")
	assert.Equal(t, "v-main", got[1].Default)
	assert.Equal(t, "app:v2", got[2].Default, "it uses the value given")
}

// A cron that picks a workflow runs it, and what it depends on, whatever their
// when says of what started them; that of their steps holds.
func TestOutlineOfACron(t *testing.T) {
	t.Parallel()

	const steps = "steps: [{name: a, image: a}]\n"
	files := map[string]string{
		"build":  "when: {event: push}\n" + steps,
		"full":   "when: {event: cron, cron: nightly, evaluate: 'X == \"1\"'}\ndepends_on: [build]\n" + steps,
		"docs":   "when: {event: push}\n" + steps,
		"weekly": "when: {event: cron, cron: {include: [weekly, 'week-*'], exclude: week-1}}\n" + steps,
		"steps":  "steps: [{name: a, image: a, when: {event: cron, cron: hourly}}, {name: b, image: a, when: [{event: cron, cron: hourly}, {cron: daily}]}, {name: c, image: a, when: {event: push, cron: never}}]\n",
	}
	of := func(selected string) map[string]*Outline {
		md := &testMetadata{pipelineEvent: "cron", branch: "main"}
		return outlineBy(t, PipelineBuilder{
			GetWorkflowMetadata: func(w *Workflow) metadata.Metadata {
				m := md.GetWorkflowMetadata(w)
				m.Curr.Cron = "nightly"
				return m
			},
			SelectedWorkflow: selected, RunSelected: selected != "",
		}, files)
	}
	all := of("")
	assert.Equal(t, constraint.UnmetEvent, all["build"].Unmet.Kind)
	assert.Equal(t, constraint.UnmetEvaluate, all["full"].Unmet.Kind)
	assert.Equal(t, &constraint.Unmet{Kind: constraint.UnmetCron, Want: []string{"weekly", "week-*"}, Except: []string{"week-1"}}, all["weekly"].Unmet)
	assert.Equal(t, &constraint.Unmet{Kind: constraint.UnmetCron, Want: []string{"hourly", "daily"}}, all["steps"].Unmet)

	assert.Equal(t, []OutlineCron{{Name: "nightly"}}, all["full"].Crons)
	assert.Equal(t, []OutlineCron{{Name: "weekly"}, {Name: "week-*"}}, all["weekly"].Crons)
	assert.Equal(t, []OutlineCron{{Name: "hourly", Steps: []string{"a", "b"}}, {Name: "daily", Steps: []string{"b"}}}, all["steps"].Crons,
		"not one of a step that runs on no cron")
	assert.Empty(t, all["docs"].Crons)

	picked := of("full")
	assert.Nil(t, picked["full"].Unmet)
	assert.Nil(t, picked["build"].Unmet, "it is needed")
	assert.Equal(t, constraint.UnmetEvent, picked["docs"].Unmet.Kind)
	assert.Equal(t, constraint.UnmetCron, of("steps")["steps"].Unmet.Kind, "none of its steps runs")
}

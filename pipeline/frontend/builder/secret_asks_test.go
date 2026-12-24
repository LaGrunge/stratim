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
)

func asksOf(t *testing.T, files map[string]string) *SecretAsks {
	t.Helper()
	b := PipelineBuilder{
		GetWorkflowMetadata: (&testMetadata{pipelineEvent: "push", branch: "main"}).GetWorkflowMetadata,
		RepoTrusted:         &metadata.TrustedConfiguration{},
		SecretAsks:          &SecretAsks{},
		ListOnly:            true,
	}
	for name, data := range files {
		b.Yamls = append(b.Yamls, &YamlFile{Name: name, Data: []byte(data)})
	}
	_, err := b.Build()
	require.NoError(t, err)
	return b.SecretAsks
}

func TestSecretAsks(t *testing.T) {
	t.Parallel()

	asks := asksOf(t, map[string]string{
		"never.yaml": `
when: {event: cron, cron: never}
clone: [{name: clone, image: git, settings: {token: {from_secret: CLONE}}}]
services: [{name: db, image: db, environment: {PW: {from_secret: db_pw}}}]
steps:
  - {name: a, image: a, when: {event: tag}, environment: {A: {from_secret: Token}, B: from_secret}}
  - {name: b, image: a, settings: {from_secret: no, deep: {list: [{x: {from_secret: token}}, 1]}}}
`,
		"many.yaml": `
matrix: {STAGE: [dev, prod]}
steps: [{name: a, image: a, settings: {key: {from_secret: "key_${STAGE}"}}}]
`,
		"review.yaml": `
when: {event: pull_request}
steps: [{name: a, image: a, environment: {A: {from_secret: of_reviews}}}]
`,
	})
	assert.Equal(t, []SecretAsk{
		{"clone", "never", "clone"},
		{"db_pw", "never", "db"},
		{"key_dev", "many", "a"},
		{"key_prod", "many", "a"},
		{"of_reviews", "review", "a"},
		{"token", "never", "a"},
		{"token", "never", "b"},
	}, asks.All(), "whether they run or not")
	assert.False(t, asks.NamesVary, "the axes are all known")
	assert.False(t, asks.ReadsVariables)
}

func TestSecretAsksUnsure(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, file, config string
		names, variables   bool
	}{
		{"variable in a name", "a.yaml", "steps: [{name: a, image: a, settings: {k: {from_secret: 'key_${CI_COMMIT_BRANCH}'}}}]", true, false},
		{"on the next line", "a.yaml", "steps:\n  - name: a\n    image: a\n    settings:\n      k:\n        from_secret:\n          k${CI_PIPELINE_EVENT}\n", true, false},
		{"an anchor", "a.yaml", "variables: [&n 'key_${CI_COMMIT_BRANCH}']\nsteps: [{name: a, image: a, settings: {k: {from_secret: *n}}}]", true, false},
		{"a merged map", "a.yaml", "variables: [&n {k: {from_secret: 'key_${X}'}}]\nsteps: [{name: a, image: a, settings: {<<: *n}}]", true, false},
		{"a block", "a.yaml", "steps:\n  - name: a\n    image: a\n    settings:\n      k:\n        from_secret: >-\n          key_${CI_COMMIT_BRANCH}\n", true, false},
		{"after a comment", "a.yaml", "steps:\n  - name: a\n    image: a\n    settings:\n      k:\n        from_secret: # which\n          key_${CI_COMMIT_BRANCH}\n", true, false},
		{"after a space", "a.yaml", "steps: [{name: a, image: a, settings: {k: {from_secret: 'a, b ${CI_COMMIT_BRANCH}'}}}]", true, false},
		{"a whole value", "a.yaml", "steps:\n  - name: a\n    image: a\n    environment:\n      K: ${WHAT}\n", true, false},
		{"a whole value of a list", "a.yaml", "steps:\n  - name: a\n    image: a\n    settings:\n      k:\n        - ${WHAT}\n", true, false},
		{"a whole value of the server", "a.yaml", "steps:\n  - name: a\n    image: a\n    environment:\n      K: ${CI_COMMIT_BRANCH}\n", false, false},
		{"a whole value in quotes", "a.yaml", "steps: [{name: a, image: a, environment: {K: '${WHAT}'}}]", false, false},
		{"known of every axis", "a.yaml", "matrix: {A: [x, y]}\nsteps: [{name: a, image: a, settings: {k: {from_secret: 'key_${A}'}}}]", false, false},
		{"not of the last axis", "a.yaml", "matrix: {include: [{A: x}, {B: y}]}\nsteps: [{name: a, image: a, settings: {k: {from_secret: 'key_${A}'}}}]", true, false},
		{"in a comment", "a.yaml", "# from_secret: k_${X}\nsteps: [{name: a, image: a, settings: {k: {from_secret: key}}}]", false, false},
		{"variables elsewhere", "a.yaml", "steps: [{name: a, image: 'a:${CI_COMMIT_BRANCH}', settings: {k: {from_secret: key}}, commands: ['ls /var/lib']}]", false, false},
		{"jsonnet", "a.jsonnet", "{ steps: [{ name: 'a', image: 'a', commands: ['ls /var/lib'], environment: { K: { from_secret: 'k' } } }] }", false, false},
		{"jsonnet, a whole value", "a.jsonnet", "{ steps: [{ name: 'a', image: 'a', environment: { K: '${WHAT}' }, settings: { k: ['${WHAT}'] } }] }", false, false},
		{"jsonnet, a name", "a.jsonnet", "{ steps: [{ name: 'a', image: 'a', environment: { K: { from_secret: 'k${CI_COMMIT_BRANCH}' } } }] }", true, false},
		{"jsonnet, var", "a.jsonnet", "local s = import 'stratim.libsonnet';\n{ steps: [{ name: 'a', image: 'a' + s.var('X') }] }", false, true},
		{"jsonnet, vars", "a.jsonnet", "local v = (import 'stratim.libsonnet').vars;\n{ steps: [{ name: 'a', image: 'a' }] }", false, true},
		{"jsonnet, by a text", "a.jsonnet", "local s = import 'stratim.libsonnet';\n{ steps: [{ name: 'a', image: 'a' + std.length(s['vars']) }] }", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asks := asksOf(t, map[string]string{tt.file: tt.config})
			assert.Equal(t, tt.names, asks.NamesVary, "names")
			assert.Equal(t, tt.variables, asks.ReadsVariables, "variables")
		})
	}
}

// TestSecretAsksOfABrokenConfig: a build ends at the first error, and what the others ask
// for is told all the same.
func TestSecretAsksOfABrokenConfig(t *testing.T) {
	t.Parallel()

	const good = "steps: [{name: a, image: a, settings: {k: {from_secret: missing}}}]"
	for name, tt := range map[string]struct {
		config string
		broken bool
	}{
		"a secret there is not": {"steps: [{name: a, image: a, settings: {k: {from_secret: nor_this}}}]", false},
		"no yaml":               {"steps: [{name: a", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := PipelineBuilder{
				GetWorkflowMetadata: (&testMetadata{pipelineEvent: "push", branch: "main"}).GetWorkflowMetadata,
				RepoTrusted:         &metadata.TrustedConfiguration{},
				SecretAsks:          &SecretAsks{},
				Yamls:               []*YamlFile{{Name: "a.yaml", Data: []byte(tt.config)}, {Name: "b.yaml", Data: []byte(good)}},
			}
			_, err := b.Build()
			require.Error(t, err)
			b.ReadSecretAsks()
			assert.Equal(t, tt.broken, b.SecretAsks.Broken)
			assert.Contains(t, b.SecretAsks.All(), SecretAsk{"missing", "b", "a"})
		})
	}
}

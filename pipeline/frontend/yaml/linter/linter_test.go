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

package linter_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
)

func TestLint(t *testing.T) {
	testdatas := []struct{ Title, Data string }{{
		Title: "checkout into a path", Data: `
when:
  event: push
workspace:
  base: /mdb
  path: server/storage/columnstore/columnstore
checkout:
  - repo: MariaDB/server
    path: server
    submodules: { skip: [storage/rocksdb/rocksdb, wsrep-lib] }
  - repo: o/tools
    path: tools
    depth: 0
    submodules: true
steps:
  build:
    image: docker
    commands:
      - make
`,
	}, {
		// the default workspace path is the compiler's, which fails a checkout
		// path that holds it: the linter does not know it
		Title: "checkout path at the default workspace", Data: `
when:
  event: push
checkout:
  - repo: a/b
    path: src
steps:
  build:
    image: docker
    commands:
      - make
`,
	}, {
		Title: "map", Data: `
when:
  event: push

steps:
  build:
    image: docker
    volumes:
      - /tmp:/tmp
    commands:
      - go build
      - go test
  publish:
    image: woodpeckerci/plugin-kaniko
    settings:
      repo: foo/bar
      foo: bar
services:
  redis:
    image: redis
`,
	}, {
		Title: "list", Data: `
when:
  event: push

steps:
  - name: build
    image: docker
    volumes:
      - /tmp:/tmp
    commands:
      - go build
      - go test
  - name: publish
    image: woodpeckerci/plugin-kaniko
    settings:
      repo: foo/bar
      foo: bar
services:
  - name: redis
    image: redis
`,
	}, {
		Title: "merge maps", Data: `
when:
  event: push

variables:
  step_template: &base-step
    image: golang:1.19
    commands:
      - go version

steps:
  test base step:
    <<: *base-step
  test base step with latest image:
    <<: *base-step
    image: golang:latest
`,
	}, {
		Title: "explicitly privileged container",
		Data:  "{steps: { build: { image: plugins/docker, privileged: true, settings: { test: 'true' } } }, when: { branch: main, event: push } } }",
	}, {
		Title: "highest priority",
		Data:  "{priority: 10, steps: { build: { image: golang } }, when: { event: push } }",
	}, {
		Title: "lowest priority",
		Data:  "{priority: -10, steps: { build: { image: golang } }, when: { event: push } }",
	}}

	for _, testd := range testdatas {
		t.Run(testd.Title, func(t *testing.T) {
			conf, err := yaml.ParseString(testd.Data)
			assert.NoError(t, err)

			assert.NoError(t, linter.New(linter.WithTrusted(linter.TrustedConfiguration{
				Network:  true,
				Volumes:  true,
				Security: true,
			})).Lint([]*linter.WorkflowConfig{{
				File:      testd.Title,
				RawConfig: testd.Data,
				Workflow:  conf,
			}}), "expected lint returns no errors")
		})
	}
}

func TestLintDeeplyNestedBackendOptions(t *testing.T) {
	config := `
when:
  event: push
steps:
  test:
    image: golang
    backend_options:
      kubernetes:
        affinity:
          nodeAffinity:
            requiredDuringSchedulingIgnoredDuringExecution:
              nodeSelectorTerms:
                - matchExpressions:
                    - key: accelerator
                      operator: In
                      values:
                        - nvidia-tesla-v100
`

	workflow, err := yaml.ParseString(config)
	require.NoError(t, err)

	err = linter.New().Lint([]*linter.WorkflowConfig{{
		File:      "deep.yml",
		RawConfig: config,
		Workflow:  workflow,
	}})
	require.NoError(t, err)
}

func TestLintErrors(t *testing.T) {
	testdata := []struct {
		from string
		want string
	}{
		{
			from: "",
			want: "Invalid or missing `steps` section",
		},
		{
			from: "checkout: [ { repo: server } ]\nsteps: { build: { image: golang } }",
			want: "`repo` must be owner/name, not \"server\"",
		},
		{
			from: "checkout: [ { repo: ../server } ]\nsteps: { build: { image: golang } }",
			want: "`repo` must be owner/name, not \"../server\"",
		},
		{
			from: "checkout: [ { repo: o/.. } ]\nsteps: { build: { image: golang } }",
			want: "`repo` must be owner/name, not \"o/..\"",
		},
		{
			from: "checkout: [ { repo: a/b, name: 1x } ]\nsteps: { build: { image: golang } }",
			want: "`name` must start with a letter and hold letters, digits and _ only, not \"1x\"",
		},
		{
			from: "checkout: [ { repo: a/server }, { repo: b/Server } ]\nsteps: { build: { image: golang } }",
			want: "two checkouts are named SERVER: give one a `name`",
		},
		{
			from: "checkout: [ { repo: a/b, path: ../b } ]\nsteps: { build: { image: golang } }",
			want: "`path` must be relative to the workspace base, with no . or .. segments, not \"../b\"",
		},
		{
			from: "checkout: [ { repo: a/b, path: /b } ]\nsteps: { build: { image: golang } }",
			want: "`path` must be relative to the workspace base, with no . or .. segments, not \"/b\"",
		},
		{
			from: "workspace: { path: src }\ncheckout: [ { repo: a/b, path: src/b } ]\nsteps: { build: { image: golang } }",
			want: "`path` \"src/b\" is the workspace or inside it: the workflow's own repository is cloned there",
		},
		{
			from: "checkout: [ { repo: a/b, path: deps }, { repo: a/c, path: deps/c } ]\nsteps: { build: { image: golang } }",
			want: "`path` \"deps/c\" and checkout[0]'s \"deps\" overlap",
		},
		{
			from: "checkout: [ { repo: a/b, depth: 5 } ]\nsteps: { build: { image: golang } }",
			want: "`depth` and `submodules` need a `path` to clone to",
		},
		{
			from: "checkout: [ { repo: a/b, path: b, depth: -1 } ]\nsteps: { build: { image: golang } }",
			want: "`depth` must be 0 (all) or more, not -1",
		},
		{
			from: "checkout: [ { repo: a/b, path: b, submodules: { skip: ['x y'] } } ]\nsteps: { build: { image: golang } }",
			want: "a submodule to skip is a path in the repository, not \"x y\"",
		},
		{
			from: "checkout: [ {repo: a/b1}, {repo: a/b2}, {repo: a/b3}, {repo: a/b4}, {repo: a/b5}, {repo: a/b6}, {repo: a/b7}, {repo: a/b8}, {repo: a/b9}, {repo: a/b10}, {repo: a/b11} ]\nsteps: { build: { image: golang } }",
			want: "`checkout` may list 10 repositories at most, not 11",
		},
		{
			from: "steps: { build: { image: '' }  }",
			want: "Invalid or missing image",
		},
		{
			from: "steps: { build: { image: golang, privileged: true }  }",
			want: "Insufficient trust level to use `privileged` mode",
		},
		{
			from: "steps: { build: { image: golang, dns: [ 8.8.8.8 ] }  }",
			want: "Insufficient trust level to use custom `dns`",
		},

		{
			from: "steps: { build: { image: golang, dns_search: [ example.com ] }  }",
			want: "Insufficient trust level to use `dns_search`",
		},
		{
			from: "steps: { build: { image: golang, devices: [ '/dev/tty0:/dev/tty0' ] }  }",
			want: "Insufficient trust level to use `devices`",
		},
		{
			from: "steps: { build: { image: golang, extra_hosts: [ 'somehost:162.242.195.82' ] }  }",
			want: "Insufficient trust level to use `extra_hosts`",
		},
		{
			from: "steps: { build: { image: golang, network_mode: host }  }",
			want: "Insufficient trust level to use `network_mode`",
		},
		{
			from: "steps: { build: { image: golang, volumes: [ '/opt/data:/var/lib/mysql' ] }  }",
			want: "Insufficient trust level to use `volumes`",
		},
		{
			from: "steps: { build: { image: golang, network_mode: 'container:name' }  }",
			want: "Insufficient trust level to use `network_mode`",
		},
		{
			from: "steps: { build: { image: golang, settings: { test: 'true' }, commands: [ 'echo ja', 'echo nein' ] } }",
			want: "Cannot configure both `commands` and `settings`",
		},
		{
			from: "steps: { build: { image: golang, settings: { test: 'true' }, entrypoint: [ '/bin/fish' ] } }",
			want: "Cannot configure both `entrypoint` and `settings`",
		},
		{
			from: "steps: { build: { image: golang, settings: { test: 'true' }, environment: { 'TEST': 'true' } } }",
			want: "Should not configure both `environment` and `settings`",
		},
		{
			from: "{pipeline: { build: { image: golang, settings: { test: 'true' } } }, when: { branch: main, event: push } }",
			want: "Additional property pipeline is not allowed",
		},
		{
			from: "{steps: { build: { image: plugins/docker, settings: { test: 'true' } } }, when: { branch: main, event: push } } }",
			want: "The formerly privileged plugin `plugins/docker` is no longer privileged by default, if required, add it to `WOODPECKER_PLUGINS_PRIVILEGED`",
		},
		{
			from: "{steps: { build: { image: golang, settings: { test: 'true' } } }, when: { branch: main, event: push }, clone: { git: { image: some-other/plugin-git:v1.1.0 } } }",
			want: "Specified clone image does not match allow list, netrc is not injected",
		},
		{
			from: "steps: { build: { image: golang }, publish: { image: golang, depends_on: [ binary ] } }",
			want: "One or more of the specified dependencies do not exist",
		},
		{
			from: "{steps: { build: { image: golang } }, services: [ { name: database, image: mysql }, { name: database, image: postgres } ] }",
			want: "Service names must be unique, `database` is used more than once",
		},
		{
			from: "{steps: { build: { image: golang } }, services: [ { name: database, image: mysql, on_finish: true } ] }",
			want: "`on_finish` is only allowed on steps",
		},
		{
			from: "steps: { build: { image: golang }, logs: { image: golang, on_finish: true, detach: true } }",
			want: "An `on_finish` step cannot be detached",
		},
		{
			from: "steps: { build: { image: golang, on_restart: never } }",
			want: "`on_restart` must be run or alone, not \"never\"",
		},
		{
			from: "{steps: { build: { image: golang } }, services: [ { name: database, image: mysql, on_restart: run } ] }",
			want: "`on_restart` is only allowed on steps",
		},
		{
			from: "steps: { build: { image: golang }, serve: { image: golang, detach: true, on_restart: run } }",
			want: "`on_restart` does nothing for a detached step: it is always started again",
		},
		{
			from: "steps: { build: { image: golang, on_restart: alone } }",
			want: "`on_restart: alone` is for a step that runs after a success and a failure, or an `on_finish` step: it does nothing for others",
		},
		{
			from: "steps: { build: { image: golang }, logs: { image: golang, on_finish: true, on_restart: run } }",
			want: "`on_restart: run` does nothing for an `on_finish` step: it always runs",
		},
		{
			from: "steps: { logs: { image: golang, on_finish: true }, build: { image: golang, depends_on: [ logs ] } }",
			want: "Cannot depend on `logs`: an `on_finish` step runs after all other steps",
		},
		{
			from: "{steps: { build: { image: golang } }, services: [ { name: database, image: mysql, outputs: { logs: a/log } } ] }",
			want: "`outputs` is only allowed on steps",
		},
		{
			from: "{ clone: { git: { image: woodpeckerci/plugin-git, detach: true } }, steps: { build: { image: golang } } }",
			want: "A clone step cannot be detached: the steps start with what it cloned",
		},
		{
			from: "steps: { build: { image: golang, detach: true, outputs: { logs: a/log } } }",
			want: "A detached step cannot have `outputs`: it is stopped with the workflow",
		},
		{
			from: "steps: { build: { image: golang, outputs: { Logs: a/log } } }",
			want: "the name of an output has lowercase letters, digits, `.`, `_` and `-` only, 64 at most, and starts with a letter or a digit, not \"Logs\"",
		},
		{
			from: "steps: { build: { image: golang, outputs: { logs: { path: a/log, when: never } } } }",
			want: "`when` of output \"logs\" is always, success or failure, not \"never\"",
		},
		{
			from: "steps: { build: { image: golang, outputs: { logs: [ '!a/log' ] } } }",
			want: "output \"logs\" has no path",
		},
		{
			from: "steps: { build: { image: golang, outputs: { logs: 'core.*' } } }",
			want: "Path `core.*` looks at every file of the workspace: start it with a directory",
		},
		{
			from: "{workspace: {base: /w, path: a/b}, steps: { build: { image: golang, outputs: { logs: '/w/a/*.log' } } } }",
			want: "Path `/w/a/*.log` looks at every file of the workspace: start it with a directory",
		},
		{
			from: "steps: { build: { image: golang, outputs: { logs: '/woodpecker/src/github.com/octocat/hello/**' } } }",
			want: "Path `/woodpecker/src/github.com/octocat/hello/**` looks at every file of the workspace: start it with a directory",
		},
		{
			from: "{steps: { build: { image: golang, outputs: { p: a/p } } }, services: [ { name: database, image: mysql, inputs: [ build/p ] } ] }",
			want: "`inputs` is only allowed on steps",
		},
		{
			from: "{steps: { build: { image: golang } }, services: [ { name: database, image: mysql, inputs: [] } ] }",
			want: "`inputs` is only allowed on steps",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, serve: { image: golang, detach: true, inputs: [ build/p ] } }",
			want: "A detached step cannot have `inputs`",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ build/p, { step: build, output: p } ] } }",
			want: "input \"build/p\": it is there twice",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ build/p, { step: build, output: p, optional: true } ] } }",
			want: "input \"build/p\": it is there twice",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ { step: build, output: q, optional: true } ] } }",
			want: "input \"build/q\": the step has no such output",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ build/q ] } }",
			want: "input \"build/q\": the step has no such output",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ make/p ] } }",
			want: "input \"make/p\": there is no such step",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p }, inputs: [ build/p ] } }",
			want: "input \"build/p\" is of the step itself",
		},
		{
			from: "steps: [ { name: build, image: golang, outputs: { q: a/p } }, { name: build, image: golang }, { name: test, image: golang, inputs: [ build/p ] } ]",
			want: "input \"build/p\": the step has no such output",
		},
		{
			from: "steps: { logs: { image: golang, on_finish: true, outputs: { p: a/p } }, test: { image: golang, inputs: [ logs/p ] } }",
			want: "input \"logs/p\": an `on_finish` step runs after all other steps",
		},
		{
			from: "steps: { build: { image: golang, outputs: { p: a/p } }, test: { image: golang, inputs: [ { step: build, output: p, path: /etc } ] } }",
			want: "input \"build/p\": path \"/etc\" is not in the workspace /woodpecker",
		},
		{
			from: "steps: { test: { image: golang, inputs: [ build/Pkg ] } }",
			want: "input \"build/Pkg\": no output has the name \"Pkg\"",
		},
		{
			from: "{priority: 11, steps: { build: { image: golang } } }",
			want: "`priority` must be from -10 to 10, not 11",
		},
		{
			from: "{priority: -11, steps: { build: { image: golang } } }",
			want: "`priority` must be from -10 to 10, not -11",
		},
	}

	for _, tt := range testdata {
		conf, err := yaml.ParseString(tt.from)
		require.NoError(t, err)

		lerr := linter.New().Lint([]*linter.WorkflowConfig{{
			File:      tt.from,
			RawConfig: tt.from,
			Workflow:  conf,
		}})
		assert.Error(t, lerr, "expected lint error for configuration", tt.from)

		lerrors := errors.GetPipelineErrors(lerr)
		found := false
		for _, lerr := range lerrors {
			if lerr.Message == tt.want {
				found = true
				break
			}
		}
		assert.True(t, found, "Expected error %q, got %q", tt.want, lerrors)
	}
}

func TestDeprecations(t *testing.T) {
	testdata := []struct {
		from string
		want string // empty = expect no deprecation warning
	}{
		{from: `steps: { build: { image: golang, commands: ["echo $CI_COMMIT_PRERELEASE"] } }`, want: "Usage of `CI_COMMIT_PRERELEASE` is deprecated, use `CI_PIPELINE_RELEASE_PRE`"},
		{from: `steps: { build: { image: golang, commands: ["echo $$CI_COMMIT_PRERELEASE"] } }`, want: "Usage of `CI_COMMIT_PRERELEASE` is deprecated, use `CI_PIPELINE_RELEASE_PRE`"},
		{from: `steps: { build: { image: golang, commands: ["echo ${CI_COMMIT_PRERELEASE}"] } }`, want: "Usage of `CI_COMMIT_PRERELEASE` is deprecated, use `CI_PIPELINE_RELEASE_PRE`"},
		{from: `steps: { build: { image: golang, commands: ["echo ${CI_COMMIT_AUTHOR_AVATAR}"] } }`, want: "Usage of `CI_COMMIT_AUTHOR_AVATAR` is deprecated, use `CI_PIPELINE_AVATAR`"},
		{from: `steps: { build: { image: golang, commands: ["echo $CI_PREV_COMMIT_AUTHOR_AVATAR"] } }`, want: "Usage of `CI_PREV_COMMIT_AUTHOR_AVATAR` is deprecated, use `CI_PREV_PIPELINE_AVATAR`"},
		// new names must not warn
		{from: `steps: { build: { image: golang, commands: ["echo $CI_PIPELINE_RELEASE_PRE"] } }`, want: ""},
		{from: `steps: { build: { image: golang, commands: ["echo $CI_PIPELINE_AVATAR"] } }`, want: ""},
		// must not match a longer var name
		{from: `steps: { build: { image: golang, commands: ["echo $CI_COMMIT_PRERELEASE_FOO"] } }`, want: ""},
		// CI_COMMIT_AUTHOR_AVATAR regexp must not fire on CI_PREV_COMMIT_AUTHOR_AVATAR only
		{from: `steps: { build: { image: golang, commands: ["echo $CI_PREV_COMMIT_AUTHOR_AVATAR"] } }`, want: "Usage of `CI_PREV_COMMIT_AUTHOR_AVATAR` is deprecated, use `CI_PREV_PIPELINE_AVATAR`"},
	}

	for _, tt := range testdata {
		conf, err := yaml.ParseString(tt.from)
		assert.NoError(t, err)

		lerr := linter.New().Lint([]*linter.WorkflowConfig{{
			File:      tt.from,
			RawConfig: tt.from,
			Workflow:  conf,
		}})

		found := ""
		for _, e := range errors.GetPipelineErrors(lerr) {
			if e.Type == errors.PipelineErrorTypeDeprecation && !strings.Contains(e.Message, "runs_on") {
				found = e.Message
				break
			}
		}
		assert.Equal(t, tt.want, found, "config %q", tt.from)
	}
}

func TestBadHabits(t *testing.T) {
	testdata := []struct {
		from string
		want string
	}{
		{
			from: "steps: { build: { image: golang } }",
			want: "Consider adding a `when` block with an `event` filter to this step or the entire workflow",
		},
		{
			from: "when: [{branch: xyz}, {event: push}]\nsteps: { build: { image: golang } }",
			want: "Consider adding a `when` block with an `event` filter to this step or the entire workflow",
		},
		{
			from: "steps: { build: { image: golang, when: [{branch: main}] } }",
			want: "Set an event filter for all steps or the entire workflow on all items of the `when` block",
		},
	}

	for _, tt := range testdata {
		conf, err := yaml.ParseString(tt.from)
		assert.NoError(t, err)

		lerr := linter.New().Lint([]*linter.WorkflowConfig{{
			File:      tt.from,
			RawConfig: tt.from,
			Workflow:  conf,
		}})
		assert.Error(t, lerr, "expected lint error for configuration", tt.from)

		lerrors := errors.GetPipelineErrors(lerr)
		found := false
		for _, lerr := range lerrors {
			if lerr.Message == tt.want {
				found = true
				break
			}
		}
		assert.True(t, found, "Expected error %q, got %q", tt.want, lerrors)
	}
}

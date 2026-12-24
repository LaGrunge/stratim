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
	"bytes"
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler/settings"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/matrix"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// SecretAsks are the secrets a config asks for by name: those of every step, clone
// step and service of the workflows a build reads, whether they run or not. A nil one
// is told nothing.
type SecretAsks struct {
	// Read: the config was looked at.
	Read bool
	// Broken: some of the config cannot be read, and may ask for others.
	Broken bool
	// ReadsVariables: a jsonnet config names the variables of the run, and may have
	// other workflows with others.
	ReadsVariables bool
	// NamesVary: the name of a secret is made of variables other than the axes of
	// the matrix.
	NamesVary bool

	asks map[SecretAsk]struct{}
	// last is the file read last, and variables what its names are made of: they are the
	// same for all axes
	last      *YamlFile
	variables []string
}

// SecretAsk is a step of a workflow that asks for a secret.
type SecretAsk struct {
	// Secret is the name in lower case: a step asks for it in any.
	Secret, Workflow, Step string
}

var (
	// It finds s.vars, s.var('X') and s['vars'].
	jsonnetVariables = regexp.MustCompile(`\.vars?\b|['"]vars?['"]`)
	variableNamed    = regexp.MustCompile(`\$\{[^A-Za-z_]*([A-Za-z_][A-Za-z0-9_]*)`)
)

// readSources reads the files before they are evaluated.
func (a *SecretAsks) readSources(files []*YamlFile) {
	if a == nil {
		return
	}
	a.Read = true
	for _, f := range files {
		if (jsonnet.IsConfig(f.Name) || jsonnet.IsLibrary(f.Name)) && jsonnetVariables.Match(f.Data) {
			a.ReadsVariables = true
		}
	}
}

// readWorkflow reads a workflow of an axis, and the file it was parsed from.
func (a *SecretAsks) readWorkflow(file *YamlFile, parsed *yaml_types.Workflow, axis matrix.Axis) {
	if a == nil {
		return
	}
	name := SanitizePath(file.Name)
	if a.asks == nil {
		a.asks = make(map[SecretAsk]struct{})
	}
	for _, list := range []yaml_types.ContainerList{parsed.Clone, parsed.Steps, parsed.Services} {
		for _, step := range list.ContainerList {
			found := func(secret string) {
				a.asks[SecretAsk{Secret: strings.ToLower(secret), Workflow: name, Step: step.Name}] = struct{}{}
			}
			settings.SecretNames(step.Settings, found)
			settings.SecretNames(step.Environment, found)
		}
	}
	if file != a.last {
		a.last, a.variables = file, secretVariables(file)
	}
	for _, variable := range a.variables {
		if _, ok := axis[variable]; !ok {
			a.NamesVary = true
		}
	}
}

// secretVariables are the variables that the names of the secrets a workflow asks for
// are made of, "" for any: what it says before it is substituted.
func secretVariables(file *YamlFile) []string {
	if !bytes.Contains(file.Data, []byte("${")) {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(file.Data, &doc); err != nil {
		return []string{""}
	}
	w := &variablesWalk{text: !file.FromJsonnet(), seen: make(map[variablesAt]bool)}
	w.walk(&doc, false)
	return w.found
}

// variablesWalk goes over a document, with its aliases.
type variablesWalk struct {
	// text: the document is substituted as text, where a value may become a map; one of
	// jsonnet is string by string.
	text  bool
	seen  map[variablesAt]bool
	found []string
}

type variablesAt struct {
	node *yaml.Node
	env  bool
}

// walk looks at what is under n; env tells that it is of settings or an environment.
func (w *variablesWalk) walk(n *yaml.Node, env bool) {
	at := variablesAt{n, env}
	if n == nil || w.seen[at] {
		return
	}
	w.seen[at] = true
	switch n.Kind {
	case yaml.AliasNode:
		w.walk(n.Alias, env)
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i].Value, n.Content[i+1]
			if key == "from_secret" {
				w.name(value)
			}
			w.walk(value, env || key == "settings" || key == "environment")
		}
	case yaml.ScalarNode:
		// a value that is not quoted may be one with a from_secret once substituted;
		// what the server itself tells of a run is none
		if w.text && env && n.Style == 0 && strings.HasPrefix(n.Value, "${") && strings.HasSuffix(n.Value, "}") {
			for _, variable := range variablesOf(n.Value) {
				if !strings.HasPrefix(variable, "CI_") {
					w.found = append(w.found, variable)
				}
			}
		}
	default:
		for _, c := range n.Content {
			w.walk(c, env)
		}
	}
}

func (w *variablesWalk) name(n *yaml.Node) {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	w.found = append(w.found, variablesOf(n.Value)...)
}

func variablesOf(s string) (names []string) {
	for _, match := range variableNamed.FindAllStringSubmatch(s, -1) {
		names = append(names, match[1])
	}
	return names
}

// ReadSecretAsks tells SecretAsks what the whole config asks for, after a build that
// ended at the first workflow with an error.
func (b *PipelineBuilder) ReadSecretAsks() {
	outlines, err := b.Outline()
	b.SecretAsks.Broken = err != nil || slices.ContainsFunc(outlines, func(o *Outline) bool { return o.Err != nil })
}

// All are the asks, sorted by secret, workflow and step.
func (a *SecretAsks) All() []SecretAsk {
	return slices.SortedFunc(maps.Keys(a.asks), func(x, y SecretAsk) int {
		return cmp.Or(cmp.Compare(x.Secret, y.Secret), cmp.Compare(x.Workflow, y.Workflow), cmp.Compare(x.Step, y.Step))
	})
}

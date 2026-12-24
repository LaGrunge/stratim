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

package yaml

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Lines tells the lines of the fields of a workflow config, which it parsed once.
type Lines struct {
	root *yaml.Node // nil of a config that is no YAML
}

// ParseLines parses a workflow config to tell the lines of its fields.
func ParseLines(data []byte) Lines {
	doc := new(yaml.Node)
	if err := yaml.Unmarshal(data, doc); err != nil || len(doc.Content) == 0 {
		return Lines{}
	}
	return Lines{root: doc.Content[0]}
}

// Of is the line, from 1, that a field is on, as the linter names fields:
// steps.build.image, steps.build.when[0]. A step is found by its name, whether the steps
// are a map or a list. Of a field that is not there it is the line of the nearest part
// above that is; 0 if there is none, or the config is no YAML.
func (l Lines) Of(field string) int {
	if l.root == nil {
		return 0
	}
	return lineIn(l.root, field)
}

func lineIn(n *yaml.Node, field string) int {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	field = strings.TrimPrefix(field, ".")
	if field == "" {
		return 0
	}
	var at, value *yaml.Node
	rest, longest := "", 0
	// a name may have dots: the longest that fits is meant
	try := func(name string, line, of *yaml.Node) {
		if after, ok := cutSegment(field, name); ok && len(name) > longest {
			at, value, rest, longest = line, of, after, len(name)
		}
	}
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			try(n.Content[i].Value, n.Content[i], n.Content[i+1])
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			try("["+strconv.Itoa(i)+"]", item, item)
			try(strconv.Itoa(i), item, item)
			try(nameIn(item), item, item)
		}
	}
	if at == nil {
		return 0
	}
	if line := lineIn(value, rest); line > 0 {
		return line
	}
	return at.Line
}

// cutSegment gives what follows the name the field starts with.
func cutSegment(field, name string) (string, bool) {
	rest, ok := strings.CutPrefix(field, name)
	return rest, ok && name != "" && (rest == "" || rest[0] == '.' || rest[0] == '[')
}

// nameIn is the name of a step in a list of them.
func nameIn(item *yaml.Node) string {
	if item.Kind == yaml.AliasNode {
		item = item.Alias
	}
	if item.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(item.Content); i += 2 {
		if item.Content[i].Value == "name" {
			return item.Content[i+1].Value
		}
	}
	return ""
}

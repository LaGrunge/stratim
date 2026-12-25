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

package types

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
)

// MaxInputs are the most inputs of a step.
const MaxInputs = 50

// Input is an output of another step whose files a step has before it starts.
// In a config it is <step>/<output>, neither with a slash and the step without
// a colon or an @, or a map with these.
type Input struct {
	Step   string `yaml:"step"`
	Output string `yaml:"output"`
	// Workflow is the workflow of the step, the one of this step if empty.
	Workflow string `yaml:"workflow,omitempty"`
	// Path is the directory the files are put in, each at its own path in it,
	// relative to the working directory of the workflow. If empty they are put
	// where they were.
	Path string `yaml:"path,omitempty"`
	// Optional: the step starts without the files if there are none.
	Optional bool `yaml:"optional,omitempty"`

	// Default tells that the step names no inputs, and has this one of its workflow.
	Default bool `yaml:"-"`
	// Matched tells that EachStep named the step.
	Matched bool `yaml:"-"`
}

// EachStep as the step of an input is every other step with the output.
const EachStep = "*"

// OfEachStep tells whether the input is of every step with the output.
func (in *Input) OfEachStep() bool { return in.Step == EachStep }

// Inputs are the inputs of a step, in the order of the config.
type Inputs []*Input

// UnmarshalYAML implements the Unmarshaler interface.
func (in *Inputs) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.SequenceNode {
		return fmt.Errorf("line %d: inputs is a list of <step>/<output>", value.Line)
	}
	if n := len(value.Content); n > MaxInputs {
		return fmt.Errorf("line %d: a step has %d inputs, more than %d", value.Line, n, MaxInputs)
	}
	inputs := make(Inputs, 0, len(value.Content))
	for _, node := range value.Content {
		for node.Kind == yaml.AliasNode {
			node = node.Alias
		}
		input := new(Input)
		switch node.Kind {
		case yaml.ScalarNode:
			// no more than that, so that more can get a meaning: a step whose name
			// has such a character is named in the map
			step, output, both := strings.Cut(node.Value, "/")
			if !both || strings.ContainsAny(step, ":@") || strings.Contains(output, "/") {
				return fmt.Errorf("line %d: input %q is no <step>/<output>: use a map with step and output if a name has a /, : or @", node.Line, node.Value)
			}
			input.Step, input.Output = step, output
		case yaml.MappingNode:
			if err := node.Decode(input); err != nil {
				return fmt.Errorf("line %d: an input is <step>/<output> or a map with step, output, workflow, path and optional: %w", node.Line, err)
			}
		default:
			return fmt.Errorf("line %d: an input is <step>/<output> or a map with step, output, workflow, path and optional", node.Line)
		}
		inputs = append(inputs, input)
	}
	*in = inputs
	return nil
}

// String names the input for people.
func (in *Input) String() string {
	name := in.Step + "/" + in.Output
	if in.Workflow != "" {
		name += " of workflow " + in.Workflow
	}
	return name
}

// Check tells what is wrong with the input, whatever the steps and the workspace
// are.
func (in *Input) Check() error {
	switch {
	case in.Step == "" || in.Output == "":
		return fmt.Errorf("input %q has to name a step and an output of it", in)
	case in.OfEachStep() && in.Workflow != "":
		return fmt.Errorf("input %q: a step of another workflow is given by its name", in)
	case len(in.Output) > maxOutputName || !outputName.MatchString(in.Output):
		return fmt.Errorf("input %q: no output has the name %q", in, in.Output)
	case len(in.Path) > maxPathBytes:
		return fmt.Errorf("input %q: its path has %d bytes, more than %d", in, len(in.Path), maxPathBytes)
	case strings.Contains(in.Path, `\`) || strings.ContainsFunc(in.Path, unicode.IsControl):
		return fmt.Errorf("input %q: path %q is not that of a directory", in, in.Path)
	}
	return nil
}

// Resolve gives the path as relative to root, the workspace, which has dir in
// it, the working directory of the workflow: "." for root itself, "" without a
// path.
func (in *Input) Resolve(root, dir string) (string, error) {
	if in.Path == "" {
		return "", nil
	}
	at := path.Clean(in.Path)
	if !path.IsAbs(at) {
		at = path.Join(dir, at)
	}
	if !within(at, root) {
		return "", fmt.Errorf("input %q: path %q is not in the workspace %s", in, in.Path, root)
	}
	if at = below(at, root); at == "" {
		at = "."
	}
	return at, nil
}

// ErrInputTwice is an input a step has already.
var ErrInputTwice = errors.New("it is there twice")

// CheckAll tells what is wrong with the inputs: each by itself, and that none is
// there twice.
func (in Inputs) CheckAll() error {
	seen := make(map[Input]struct{}, len(in))
	for _, input := range in {
		if err := input.Check(); err != nil {
			return err
		}
		is := *input
		is.Optional, is.Default, is.Matched = false, false, false
		if _, twice := seen[is]; twice {
			return fmt.Errorf("input %q: %w", input, ErrInputTwice)
		}
		seen[is] = struct{}{}
	}
	return nil
}

// Offers are the steps an input of each step may be of, by the name of an output they
// have. Neither finalizers, which run after all others, are among them nor detached steps.
type Offers map[string][]string

// OffersOf are those of the steps, each name once.
func OffersOf(steps []*Container) Offers {
	type offer struct{ output, step string }
	offers, seen := make(Offers), make(map[offer]bool)
	for _, step := range steps {
		if step.OnFinish || step.Detached {
			continue
		}
		for _, o := range step.Outputs {
			if of := (offer{o.Name, step.Name}); !seen[of] {
				seen[of] = true
				offers[o.Name] = append(offers[o.Name], step.Name)
			}
		}
	}
	return offers
}

// ToOthers tells whether a step but that with the name has the output.
func (o Offers) ToOthers(name, output string) bool {
	of := o[output]
	return len(of) > 1 || len(of) == 1 && of[0] != name
}

// Expand gives the inputs of the step with the name: one of each step is one of every
// other step that offers the output, but those named beside it. It is none if there are
// none. It gives no more than one over MaxInputs, which are too many.
func (in Inputs) Expand(name string, offers Offers) Inputs {
	if !slices.ContainsFunc(in, (*Input).OfEachStep) {
		return in
	}
	all := make(Inputs, 0, len(in))
	for _, input := range in {
		if !input.OfEachStep() {
			all = append(all, input)
			continue
		}
		for _, from := range offers[input.Output] {
			if len(all) > MaxInputs {
				return all
			}
			if from == name || slices.ContainsFunc(in, func(other *Input) bool {
				return other.Workflow == "" && other.Step == from && other.Output == input.Output
			}) {
				continue
			}
			one := *input
			one.Step, one.Matched = from, true
			all = append(all, &one)
		}
	}
	return all
}

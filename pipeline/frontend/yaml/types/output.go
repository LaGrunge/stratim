// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"go.yaml.in/yaml/v4"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types/base"
)

// The outcomes of a step its files are kept after.
const (
	OutputAlways  = "always"
	OutputSuccess = "success"
	OutputFailure = "failure"
)

// MaxOutputKeep is the longest files may be kept, minOutputKeep the shortest.
const (
	MaxOutputKeep = 365 * day
	minOutputKeep = time.Hour
	day           = 24 * time.Hour
)

const (
	maxOutputName = 64
	// MaxOutputs are the most outputs of a step, maxPaths the most paths of one.
	maxOutputs = 50
	maxPaths   = 100
	// The bytes of a path, the pairs of braces in it, and what these stand for.
	maxPathBytes  = 4096
	maxBraces     = 32
	maxBracePaths = 1000
)

var outputName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Output are files a step leaves to keep, under a name. In a config it is a
// glob, a list of them, or a map with a path.
type Output struct {
	Name string `yaml:"-"`
	// Path are globs of files and directories, relative to the working
	// directory of the workflow; one after a ! leaves out what it matches.
	Path base.StringOrSlice `yaml:"path"`
	// When is the outcome of the step the files are kept after, any if empty.
	When string `yaml:"when,omitempty"`
	// Keep is for how long they are kept, the server's default if empty.
	Keep Keep `yaml:"keep,omitempty"`
}

// Outputs are the outputs of a step, in the order of the config; empty but not nil if it
// names none, `outputs: {}`: it leaves nothing for others.
type Outputs []*Output

// None tells that the config says there are none, not that it does not tell.
func (o Outputs) None() bool { return o != nil && len(o) == 0 }

// IsZero tells what is left out as it is written.
func (o Outputs) IsZero() bool { return o == nil }

// UnmarshalYAML implements the Unmarshaler interface.
func (o *Outputs) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: outputs is a map of names to paths", value.Line)
	}
	if n := len(value.Content) / 2; n > maxOutputs { //nolint:mnd // a key and its value
		return fmt.Errorf("line %d: a step has %d outputs, more than %d", value.Line, n, maxOutputs)
	}
	outputs := make(Outputs, 0, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		key, val := value.Content[i], value.Content[i+1]
		for val.Kind == yaml.AliasNode {
			val = val.Alias
		}
		if slices.ContainsFunc(outputs, func(o *Output) bool { return o.Name == key.Value }) {
			return fmt.Errorf("line %d: output %q is there twice", key.Line, key.Value)
		}
		if err := checkQuoted(val); err != nil {
			return fmt.Errorf("output %q: %w", key.Value, err)
		}
		output := new(Output)
		var err error
		if val.Kind == yaml.MappingNode {
			err = val.Decode(output)
		} else {
			err = val.Decode(&output.Path)
		}
		if err != nil {
			return fmt.Errorf("line %d: output %q is a path, a list of paths or a map with path, when and keep: %w", key.Line, key.Value, err)
		}
		output.Name = key.Value
		outputs = append(outputs, output)
	}
	*o = outputs
	return nil
}

// checkQuoted finds a path left out with an exclamation mark but without quotes:
// YAML takes it for the type of what comes after it.
func checkQuoted(node *yaml.Node) error {
	if tag := node.Tag; strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!") {
		path := tag
		if node.Kind == yaml.ScalarNode && node.Value != "" {
			path += " " + node.Value
		}
		return fmt.Errorf("line %d: a path after a ! has to be quoted: '%s'", node.Line, path)
	}
	for _, inner := range node.Content {
		if err := checkQuoted(inner); err != nil {
			return err
		}
	}
	return nil
}

// MarshalYAML implements the Marshaler interface.
func (o Outputs) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, output := range o {
		value := new(yaml.Node)
		if err := value.Encode(*output); err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: output.Name}, value)
	}
	return node, nil
}

// Keep is for how long outputs are kept: days or hours, as 14d or 12h.
type Keep time.Duration

// UnmarshalYAML implements the Unmarshaler interface.
func (k *Keep) UnmarshalYAML(value *yaml.Node) error {
	text := value.Value
	unit := day
	number, inDays := strings.CutSuffix(text, "d")
	if !inDays {
		var inHours bool
		if number, inHours = strings.CutSuffix(text, "h"); !inHours {
			number = ""
		}
		unit = time.Hour
	}
	n, err := strconv.ParseUint(number, 10, 16)
	d := time.Duration(n) * unit
	if value.Kind != yaml.ScalarNode || err != nil || d < minOutputKeep || d > MaxOutputKeep {
		return fmt.Errorf("line %d: keep is a number of days or hours, as 14d or 12h, from 1h to %dd, not %q", value.Line, MaxOutputKeep/day, text)
	}
	*k = Keep(d)
	return nil
}

// MarshalYAML implements the Marshaler interface.
func (k Keep) MarshalYAML() (any, error) {
	if d := time.Duration(k); d%day != 0 {
		return fmt.Sprintf("%dh", d/time.Hour), nil
	}
	return fmt.Sprintf("%dd", time.Duration(k)/day), nil
}

// Check tells what is wrong with the output, whatever the workspace is.
func (o *Output) Check() error {
	if len(o.Name) > maxOutputName || !outputName.MatchString(o.Name) {
		return fmt.Errorf("the name of an output has lowercase letters, digits, `.`, `_` and `-` only, %d at most, and starts with a letter or a digit, not %q", maxOutputName, o.Name)
	}
	if !slices.Contains([]string{"", OutputAlways, OutputSuccess, OutputFailure}, o.When) {
		return fmt.Errorf("`when` of output %q is %s, %s or %s, not %q", o.Name, OutputAlways, OutputSuccess, OutputFailure, o.When)
	}
	if len(o.Path) > maxPaths {
		return fmt.Errorf("output %q has %d paths, more than %d", o.Name, len(o.Path), maxPaths)
	}
	wanted := false
	for _, glob := range o.Path {
		glob, not := strings.CutPrefix(glob, "!")
		wanted = wanted || !not
		if err := checkGlob(glob); err != nil {
			return fmt.Errorf("output %q: %w", o.Name, err)
		}
	}
	if !wanted {
		return fmt.Errorf("output %q has no path", o.Name)
	}
	return nil
}

func checkGlob(glob string) error {
	switch {
	case glob == "":
		return errors.New("a path is empty")
	case len(glob) > maxPathBytes:
		return fmt.Errorf("a path has %d bytes, more than %d", len(glob), maxPathBytes)
	case strings.Contains(glob, `\`):
		return fmt.Errorf("path %q: use / between directories, and [*] for a file with a * in its name", glob)
	case !doublestar.ValidatePattern(glob):
		return fmt.Errorf("path %q is no valid glob", glob)
	}
	_, rest := ascend(glob)
	if err := checkPlain(rest); err != nil {
		return fmt.Errorf("path %q: %w", glob, err)
	}
	return nil
}

// ascend takes the dots off the start of a relative glob, and gives how many
// directories up they go.
func ascend(glob string) (up int, rest string) {
	for {
		part, after, _ := strings.Cut(glob, "/")
		switch part {
		case "..":
			up++
		case ".":
		default:
			return up, glob
		}
		glob = strings.TrimLeft(after, "/")
	}
}

// checkPlain tells whether no part of what the glob stands for is only dots, and
// it is quick to match.
func checkPlain(glob string) error {
	// a class is one letter, which may be a dot
	plain := globClass.ReplaceAllStringFunc(glob, func(class string) string {
		if doublestar.MatchUnvalidated(class, ".") {
			return "."
		}
		return "-"
	})
	paths := 1
	for i, group := range strings.Split(plain, "{")[1:] {
		inside, _, closed := strings.Cut(group, "}")
		if !closed {
			return errors.New("braces in braces are not allowed")
		}
		paths *= strings.Count(inside, ",") + 1
		if i >= maxBraces || paths > maxBracePaths {
			return fmt.Errorf("it has more than %d pairs of braces, or they stand for more than %d paths", maxBraces, maxBracePaths)
		}
	}
	// where parts are put together of pieces, one of only dots has such pieces
	for _, piece := range strings.FieldsFunc(plain, func(r rune) bool { return strings.ContainsRune("/{,}", r) }) {
		if strings.Trim(piece, ".") == "" {
			return errors.New(". and .. are allowed only at its start, and no dot alone beside braces")
		}
	}
	return nil
}

var globClass = regexp.MustCompile(`\\.|\[[!^]?\]?[^\]]*\]`)

// ReadsAll gives the paths that look at every file of the working directory dir
// of the workflow, or of more: they do not start with a directory in it. Root is
// as in Resolve; a part of dir that is a * is not known, and may be any.
func (o *Output) ReadsAll(root, dir string) []string {
	globs, fromRoot, err := o.Resolve(root, dir)
	if err != nil {
		return nil // the compiler tells of it
	}
	within := splitPath(below(dir, root))
	var all []string
	for i, glob := range globs {
		if strings.HasPrefix(o.Path[i], "!") {
			continue
		}
		var at []string // the directory that is looked at
		if !fromRoot {
			at = slices.Clone(within)
		}
		for _, part := range splitPath(glob) {
			if globMeta.MatchString(globEscape.ReplaceAllString(part, "")) {
				break
			}
			at = append(at, strings.ReplaceAll(part, `\`, ""))
		}
		above := len(at) <= len(within)
		for j := 0; above && j < len(at); j++ {
			above = at[j] == within[j] || within[j] == "*"
		}
		if above {
			all = append(all, o.Path[i])
		}
	}
	return all
}

func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

// Resolve gives the globs as relative to dir, the working directory of the
// workflow, or, if one of them points out of it, all as relative to root, which
// has dir in it: two files of an output never get the same path so. Neither
// root nor dir is a glob.
func (o *Output) Resolve(root, dir string) (globs []string, fromRoot bool, err error) {
	if !within(dir, root) {
		return nil, false, fmt.Errorf("the working directory %s is not in the workspace %s", dir, root)
	}
	// each as a directory, which is no glob, and a glob in it
	type place struct{ dir, glob string }
	places := make([]place, len(o.Path))
	for i, text := range o.Path {
		glob, _ := strings.CutPrefix(text, "!")
		at := dir
		if path.IsAbs(glob) {
			glob = path.Clean(glob)
			switch {
			case within(glob, dir):
				glob = below(glob, dir)
			case within(glob, root):
				at, glob = root, below(glob, root)
			default:
				at = ""
			}
		} else {
			var up int
			up, glob = ascend(glob)
			for ; up > 0; up-- {
				if at == root {
					at = ""
					break
				}
				at = path.Dir(at)
			}
			glob = strings.TrimPrefix(path.Clean("/"+glob), "/")
		}
		if at == "" {
			return nil, false, fmt.Errorf("output %q: path %q is not in the workspace %s", o.Name, text, root)
		}
		places[i] = place{at, glob}
		fromRoot = fromRoot || at != dir
	}
	for i, p := range places {
		glob := p.glob
		if glob == "" {
			glob = "**"
		}
		if prefix := below(p.dir, root); fromRoot && prefix != "" {
			glob = globMeta.ReplaceAllString(prefix, `\$0`) + "/" + glob
		}
		if err := checkPlain(glob); err != nil || strings.HasPrefix(glob, "/") || !doublestar.ValidatePattern(glob) {
			return nil, false, fmt.Errorf("output %q: path %q cannot be found in the workspace", o.Name, o.Path[i])
		}
		if strings.HasPrefix(o.Path[i], "!") {
			glob = "!" + glob
		} else if strings.HasPrefix(glob, "!") {
			glob = `\` + glob // a name with one, after a ./ say
		}
		globs = append(globs, glob)
	}
	return globs, fromRoot, nil
}

var globEscape = regexp.MustCompile(`\\.`)

var globMeta = regexp.MustCompile(`[*?\[\]{},\\]`)

func within(p, dir string) bool {
	return dir == "/" || PathWithin(p, dir)
}

// below is p, which is within dir, relative to it, "" if they are the same.
func below(p, dir string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, strings.TrimSuffix(dir, "/")), "/")
}

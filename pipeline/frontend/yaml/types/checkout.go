// Copyright 2026 LaGrunge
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

package types

import (
	"errors"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxCheckouts is the most repositories a workflow may check out.
const MaxCheckouts = 10

// Checkout is a repository a workflow builds with, beside its own: the
// server resolves its revision once, when the pipeline is created, and
// every workflow and restart of the pipeline gets that one.
type Checkout struct {
	// Repo is owner/name on the forge of the pipeline's repository.
	Repo string `yaml:"repo"`
	// Name names it in the steps' environment: CI_CHECKOUT_<NAME>_SHA; the
	// repository's name, upper-cased, if left out.
	Name string `yaml:"name,omitempty"`
	// Ref is the branch or the 40-hex commit to take, in place of the rule:
	// the pipeline's branch if the repository has it, else Fallback, else
	// its default branch.
	Ref string `yaml:"ref,omitempty"`
	// Fallback is the branch taken when the repository has no branch of
	// the pipeline's name, in place of its default branch.
	Fallback string `yaml:"fallback,omitempty"`
	// Path, relative to the workspace base, is where the pipeline clones it
	// at its revision, before its own repository; none, and steps only get
	// its variables. The workflow's own repository may lie inside it.
	Path string `yaml:"path,omitempty"`
	// Depth is how many commits the clone fetches; 0 is all, 1 if left out.
	Depth *int `yaml:"depth,omitempty"`
	// Submodules are initialized after the clone when set.
	Submodules CheckoutSubmodules `yaml:"submodules,omitempty"`
}

// DefaultCheckoutDepth is the depth of a checkout's clone that names none.
const DefaultCheckoutDepth = 1

// CloneDepth is the depth of the checkout's clone: Depth, or 1.
func (c Checkout) CloneDepth() int {
	if c.Depth == nil {
		return DefaultCheckoutDepth
	}
	return *c.Depth
}

// CheckoutSubmodules is `submodules:` of a checkout: true, or the
// submodules to leave out, `{skip: [path, ...]}`, which inits the rest.
type CheckoutSubmodules struct {
	Init bool     `yaml:"-"`
	Skip []string `yaml:"skip,omitempty"`
}

// UnmarshalYAML takes a bool or a map with skip.
func (s *CheckoutSubmodules) UnmarshalYAML(value *yaml.Node) error {
	var on bool
	if value.Kind == yaml.ScalarNode {
		if err := value.Decode(&on); err != nil {
			return errors.New("submodules is true, false or {skip: [paths]}")
		}
		*s = CheckoutSubmodules{Init: on}
		return nil
	}
	var m struct {
		Skip []string `yaml:"skip"`
	}
	if err := value.Decode(&m); err != nil {
		return errors.New("submodules is true, false or {skip: [paths]}")
	}
	*s = CheckoutSubmodules{Init: true, Skip: m.Skip}
	return nil
}

// MarshalYAML writes it back as it was read.
func (s CheckoutSubmodules) MarshalYAML() (any, error) {
	if len(s.Skip) == 0 {
		return s.Init, nil
	}
	return map[string]any{"skip": s.Skip}, nil
}

// IsZero leaves submodules: false out when written.
func (s CheckoutSubmodules) IsZero() bool { return !s.Init && len(s.Skip) == 0 }

var notEnvChar = regexp.MustCompile(`[^A-Z0-9_]`)

// CheckoutPathPattern is a checkout's path, and a submodule's to skip: a
// relative path of plain segments, without dot segments, spaces or a
// leading slash.
// The schema spells the same.
const CheckoutPathPattern = `^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`

// CheckoutEnvPrefix starts the steps' variables of the checkout named
// envName: CI_CHECKOUT_<NAME>_SHA, _REF, _REMOTE and _REPO.
func CheckoutEnvPrefix(envName string) string {
	return "CI_CHECKOUT_" + envName + "_"
}

// PathWithin tells whether the slash path p is dir or lies inside it.
func PathWithin(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// EnvName is the part of the steps' variables that names the checkout:
// Name, or the repository's name, upper-cased, with any other character
// than a letter, a digit or _ made _.
func (c Checkout) EnvName() string {
	name := c.Name
	if name == "" {
		name = c.Repo[strings.LastIndex(c.Repo, "/")+1:]
	}
	return notEnvChar.ReplaceAllString(strings.ToUpper(name), "_")
}

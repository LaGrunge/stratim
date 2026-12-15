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
	"regexp"
	"strings"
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
}

var notEnvChar = regexp.MustCompile(`[^A-Z0-9_]`)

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

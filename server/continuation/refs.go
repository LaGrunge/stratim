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

package continuation

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/compiler"
)

// Refs name the steps of a workflow among all of a pipeline, in their order, for
// a request to name one again: pkg/build, of a matrix pkg(ARCH=amd64)/build, the
// second of a name pkg/test#2 and a finalizer pkg/clean@finalizer.
func Refs(workflow string, matrix map[string]string, steps []Step) []string {
	of := escape(workflow)
	if len(matrix) > 0 {
		var variant []string
		for _, name := range slices.Sorted(maps.Keys(matrix)) {
			variant = append(variant, escape(name)+"="+escape(matrix[name]))
		}
		of += "(" + strings.Join(variant, ";") + ")"
	}
	many := make(map[compiler.StepRef]int)
	for _, s := range steps {
		s.N = 0
		many[s.StepRef]++
	}
	refs := make([]string, len(steps))
	for i, s := range steps {
		ref := of + "/" + escape(s.Name)
		if s.Kind != compiler.StepKindStep {
			ref += "@" + string(s.Kind)
		}
		if n := s.N; n > 0 || many[compiler.StepRef{Kind: s.Kind, Name: s.Name}] > 1 {
			ref += fmt.Sprintf("#%d", n+1)
		}
		refs[i] = ref
	}
	return refs
}

// escape has a name never read as what is around it; a request may give refs with
// commas between them.
var escape = strings.NewReplacer("%", "%25", "/", "%2F", "(", "%28", ")", "%29", "@", "%40", "#", "%23", ",", "%2C", ";", "%3B", "=", "%3D").Replace

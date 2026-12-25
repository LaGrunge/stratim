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

package yaml

import (
	"errors"
	"fmt"
	"regexp"

	"codeberg.org/6543/xyaml/v2"
	"go.yaml.in/yaml/v4"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

const (
	// Set to allow deeply nested k8s backend_options for node affinity.
	maxMergeDepth uint16 = 15
)

// ParseBytes parses the configuration from bytes b.
func ParseBytes(b []byte) (*types.Workflow, error) {
	out := new(types.Workflow)
	err := Unmarshal(b, out)
	if err != nil {
		return nil, err
	}
	out.GiveInputs()
	return out, nil
}

// Unmarshal resolves YAML sequence merges with Woodpecker's supported maximum
// nesting depth before unmarshalling into out.
func Unmarshal(b []byte, out any) error {
	err := xyaml.NewParser(xyaml.WithDepth(maxMergeDepth)).Unmarshal(b, out)
	if err != nil && bareStar.MatchString(err.Error()) {
		return fmt.Errorf("%w: a text that starts with a * has to be quoted, as '*/name'", err)
	}
	return err
}

// bareStar is how the parser tells of a * without quotes, which it takes for the start
// of the name of an anchor.
var bareStar = regexp.MustCompile(`unknown anchor '/|while scanning an alias`)

// CompilerError is err, of a config that cannot be read, with the line it tells.
func CompilerError(err error) *pipeline_errors.PipelineError {
	data := new(pipeline_errors.CompilerErrorData)
	if at, ok := errors.AsType[*yaml.LoadError](err); ok {
		data.Line = at.Mark.Line
	}
	return &pipeline_errors.PipelineError{Message: err.Error(), Type: pipeline_errors.PipelineErrorTypeCompiler, Data: data}
}

// ParseString parses the configuration from string s.
func ParseString(s string) (*types.Workflow, error) {
	return ParseBytes(
		[]byte(s),
	)
}

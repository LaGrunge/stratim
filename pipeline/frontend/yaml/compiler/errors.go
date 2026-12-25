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

package compiler

import "fmt"

type ErrExtraHostFormat struct {
	host string
}

func (err *ErrExtraHostFormat) Error() string {
	return fmt.Sprintf("extra host %s is in wrong format", err.host)
}

func (*ErrExtraHostFormat) Is(target error) bool {
	_, ok := target.(*ErrExtraHostFormat)
	return ok
}

type ErrStepMissingDependency struct {
	name,
	dep string
}

func (err *ErrStepMissingDependency) Error() string {
	return fmt.Sprintf("step '%s' depends on unknown step '%s'", err.name, err.dep)
}

func (*ErrStepMissingDependency) Is(target error) bool {
	_, ok := target.(*ErrStepMissingDependency)
	return ok
}

type ErrStepFilteredDependency struct {
	name,
	dep string
}

func (err *ErrStepFilteredDependency) Error() string {
	return fmt.Sprintf("step '%s' depends on step '%s' which is filtered out by its conditions", err.name, err.dep)
}

func (*ErrStepFilteredDependency) Is(target error) bool {
	_, ok := target.(*ErrStepFilteredDependency)
	return ok
}

// ErrStepDependsOnFinalizer is a step depending on an on_finish step, which
// runs only after all other steps.
type ErrStepDependsOnFinalizer struct {
	name,
	dep string
}

func (err *ErrStepDependsOnFinalizer) Error() string {
	return fmt.Sprintf("step '%s' depends on step '%s', which is on_finish and runs after all other steps", err.name, err.dep)
}

func (*ErrStepDependsOnFinalizer) Is(target error) bool {
	_, ok := target.(*ErrStepDependsOnFinalizer)
	return ok
}

// ErrStepInputOrder is a step with an output of one as input that does not run
// before it.
type ErrStepInputOrder struct {
	name,
	from string
}

func (err *ErrStepInputOrder) Error() string {
	return fmt.Sprintf("step '%s' has an input from step '%s', which does not run before it", err.name, err.from)
}

func (*ErrStepInputOrder) Is(target error) bool {
	_, ok := target.(*ErrStepInputOrder)
	return ok
}

type ErrStepDuplicateName struct {
	name string
}

func (err *ErrStepDuplicateName) Error() string {
	return fmt.Sprintf("step name '%s' is used more than once, step names must be unique to be referenced by 'depends_on'", err.name)
}

func (*ErrStepDuplicateName) Is(target error) bool {
	_, ok := target.(*ErrStepDuplicateName)
	return ok
}

type ErrStepDependencyCycle struct {
	path []string
}

func (err *ErrStepDependencyCycle) Error() string {
	return fmt.Sprintf("cycle detected: %v", err.path)
}

func (*ErrStepDependencyCycle) Is(target error) bool {
	_, ok := target.(*ErrStepDependencyCycle)
	return ok
}

// ErrStepInputAmbiguous is an input of a step whose name more than one step that
// runs has.
type ErrStepInputAmbiguous struct {
	name, from string
}

func (err *ErrStepInputAmbiguous) Error() string {
	return fmt.Sprintf("step '%s' has an input of step '%s', and more than one step that runs has the name", err.name, err.from)
}

func (*ErrStepInputAmbiguous) Is(target error) bool {
	_, ok := target.(*ErrStepInputAmbiguous)
	return ok
}

// ErrStepInputOfNone is an input of each step with an output that no step has.
type ErrStepInputOfNone struct {
	name, output string
}

func (err *ErrStepInputOfNone) Error() string {
	return fmt.Sprintf("step '%s' has the input '*/%s', and no other step has such an output", err.name, err.output)
}

func (*ErrStepInputOfNone) Is(target error) bool {
	_, ok := target.(*ErrStepInputOfNone)
	return ok
}

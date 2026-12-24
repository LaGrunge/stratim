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

// OnRestart tells what a restart of a failed workflow does with a step, if not what it
// does with others.
type OnRestart string

// OnRestartRun runs the step again before the steps to run that come after it: it
// prepares what is not a file, as a login or the data of a service.
const OnRestartRun OnRestart = "run"

// OnRestartAlone has a step that runs after a failure too, or a finalizer, run again
// without the steps before it if it did not pass: it needs nothing they left on the
// machine, as one that notifies or cleans up.
const OnRestartAlone OnRestart = "alone"

// Valid tells whether it is one of the values, or not set.
func (o OnRestart) Valid() bool { return o == "" || o == OnRestartRun || o == OnRestartAlone }

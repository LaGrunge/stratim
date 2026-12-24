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

package rpc

const (
	// HostnameHeader is the metadata of an agent's calls that has the name of its
	// machine.
	HostnameHeader = "hostname"
	// CapabilitiesHeader is the metadata of an agent's calls that has a value
	// for each thing it does which not every agent of the protocol's version
	// does.
	CapabilitiesHeader = "capabilities"
	// CapabilityOutputs is that of an agent that keeps the outputs of steps.
	CapabilityOutputs = "outputs"
	// CapabilityInputs is that of an agent that gives a step that names inputs a
	// folder of its own, with what was cloned and the files of these. Only the Docker
	// backend can, where the daemon has overlays, and no agent that may keep no files
	// on its disk.
	CapabilityInputs = "inputs"
)

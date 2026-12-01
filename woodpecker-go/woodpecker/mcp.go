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

package woodpecker

// The MCP server of Stratim: its routes, and the headers that tell it the
// checkout of the agent, which its tools take when not told.
const (
	MCPPath         = "/api/v2/mcp"
	MCPReadOnlyPath = MCPPath + "/readonly"
	// MCPRepoHeader names the repos the checkout may be of, by full name,
	// comma-separated: the server takes the first the token may read.
	MCPRepoHeader   = "X-Stratim-Repo"
	MCPBranchHeader = "X-Stratim-Branch"
	MCPCommitHeader = "X-Stratim-Commit"
)

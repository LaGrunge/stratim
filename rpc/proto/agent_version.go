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

package proto

// cspell:words errdetails

import (
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// VersionHeader is the metadata of an agent's calls that has its Version.
	VersionHeader = "proto-version"

	agentVersionReason = "AGENT_VERSION"
	agentVersionDomain = "woodpecker"
)

// AgentVersionStatus is the answer to any call of an agent whose Version is not
// the one of the server: spoken is what it told, "" for nothing.
func AgentVersionStatus(spoken string) error {
	speaks := "speaks version " + spoken
	if spoken == "" {
		speaks = "does not tell which version it speaks"
	}
	st := status.New(codes.FailedPrecondition, fmt.Sprintf(
		"the server speaks version %d of the agents' protocol and this agent %s: it gets no work until it is of the server's release",
		Version, speaks,
	))
	if detailed, err := st.WithDetails(&errdetails.ErrorInfo{Reason: agentVersionReason, Domain: agentVersionDomain}); err == nil {
		st = detailed
	}
	return st.Err()
}

// IsAgentVersion tells an AgentVersionStatus.
func IsAgentVersion(err error) bool {
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.FailedPrecondition {
		return false
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetReason() == agentVersionReason {
			return true
		}
	}
	return false
}

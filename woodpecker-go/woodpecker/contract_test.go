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

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contractFile is the contract of API v2 the server keeps, see
// cmd/server/contract_test.go.
const contractFile = "../../cmd/server/testdata/api-v2.contract.json"

// TestTypesFollowTheContract: the types of the client have the fields of the
// definitions of the contract of API v2 they decode, no more, no fewer.
func TestTypesFollowTheContract(t *testing.T) {
	data, err := os.ReadFile(contractFile)
	require.NoError(t, err)
	var contract struct {
		Definitions map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	require.NoError(t, json.Unmarshal(data, &contract))

	for name, ty := range map[string]reflect.Type{
		"ForgeList":        reflect.TypeFor[ForgesSet](),
		"ForgeRow":         reflect.TypeFor[ForgeSet](),
		"Event":            reflect.TypeFor[PipelineEvent](),
		"EventCause":       reflect.TypeFor[StepFailureCause](),
		"EventLine":        reflect.TypeFor[LogLine](),
		"EventsHello":      reflect.TypeFor[EventsHello](),
		"EventsReset":      reflect.TypeFor[EventsReset](),
		"EventsEnd":        reflect.TypeFor[EventsEnd](),
		"PipelineView":     reflect.TypeFor[PipelineView](),
		"ApprovalView":     reflect.TypeFor[ApprovalView](),
		"StepView":         reflect.TypeFor[StepView](),
		"CanceledView":     reflect.TypeFor[CanceledView](),
		"StepCause":        reflect.TypeFor[StepCause](),
		"StepInput":        reflect.TypeFor[StepInput](),
		"InputFrom":        reflect.TypeFor[InputFrom](),
		"Waiting":          reflect.TypeFor[Waiting](),
		"WorkflowView":     reflect.TypeFor[WorkflowView](),
		"PipelinePage":     reflect.TypeFor[PipelinePage](),
		"RepoView":         reflect.TypeFor[RepoView](),
		"RepoForge":        reflect.TypeFor[RepoForge](),
		"RepoRights":       reflect.TypeFor[RepoRights](),
		"WhoamiToken":      reflect.TypeFor[WhoamiToken](),
		"WhoamiBot":        reflect.TypeFor[WhoamiBot](),
		"SettingsView":     reflect.TypeFor[SettingsView](),
		"SettingsChange":   reflect.TypeFor[SettingsChange](),
		"SettingsChanged":  reflect.TypeFor[SettingsChanged](),
		"SettingChange":    reflect.TypeFor[SettingChange](),
		"SettingValue":     reflect.TypeFor[SettingValue](),
		"Ticket":           reflect.TypeFor[Ticket](),
		"RepoList":         reflect.TypeFor[RepoViewList](),
		"WaitResult":       reflect.TypeFor[PipelineWaitResult](),
		"BotToken":         reflect.TypeFor[BotToken](),
		"BotTokenCall":     reflect.TypeFor[BotTokenCall](),
		"BotTokenPage":     reflect.TypeFor[BotTokenPage](),
		"BotTokenCallPage": reflect.TypeFor[BotTokenCallPage](),
		"Meta":             reflect.TypeFor[Meta](),
		"MetaStatus":       reflect.TypeFor[MetaStatus](),
		"MetaRange":        reflect.TypeFor[MetaRange](),
		"Whoami":           reflect.TypeFor[Whoami](),
		"PullView":         reflect.TypeFor[PullView](),
		"PullReviewer":     reflect.TypeFor[PullReviewer](),
		"WorkflowChip":     reflect.TypeFor[WorkflowChip](),
		"PullCounts":       reflect.TypeFor[PullCounts](),
		"RepoError":        reflect.TypeFor[RepoError](),
		"PullList":         reflect.TypeFor[PullList](),
		"PullDetail":       reflect.TypeFor[PullDetail](),
		"PullCommit":       reflect.TypeFor[PullCommit](),
		"PullAttempt":      reflect.TypeFor[PullAttempt](),
		"WorkflowCell":     reflect.TypeFor[WorkflowCell](),
		"FailedStepRef":    reflect.TypeFor[FailedStepRef](),
		"HeadView":         reflect.TypeFor[HeadView](),
		"HeadCommit":       reflect.TypeFor[HeadCommit](),
		"HeadBreak":        reflect.TypeFor[HeadBreak](),
		"BreakRun":         reflect.TypeFor[BreakRun](),
		"BreakSuspect":     reflect.TypeFor[BreakSuspect](),
		"PipelineRef":      reflect.TypeFor[PipelineRef](),
		"RunCell":          reflect.TypeFor[RunCell](),
		"PersonView":       reflect.TypeFor[PersonView](),
		"PeopleList":       reflect.TypeFor[PeopleList](),
		"HeadList":         reflect.TypeFor[HeadList](),
		"RepoState":        reflect.TypeFor[RepoState](),
		"RepoStateList":    reflect.TypeFor[RepoStateList](),
		"CronList":         reflect.TypeFor[CronList](),
		"CronView":         reflect.TypeFor[CronView](),
		"CronPreview":      reflect.TypeFor[CronPreview](),
		"CronProblem":      reflect.TypeFor[CronProblem](),
		"CronNameUse":      reflect.TypeFor[CronNameUse](),
		"RunPreview":       reflect.TypeFor[RunPreview](),
		"RunWorkflow":      reflect.TypeFor[RunWorkflow](),
		"RunLeftOut":       reflect.TypeFor[RunLeftOut](),
		"RunParam":         reflect.TypeFor[RunParam](),
		"RunParamDefault":  reflect.TypeFor[RunParamDefault](),
		"ErrorBody":        reflect.TypeFor[apiError]().Field(0).Type,

		"PipelineConfig":         reflect.TypeFor[PipelineConfig](),
		"PipelineConfigFile":     reflect.TypeFor[ConfigFile](),
		"PipelineConfigPlace":    reflect.TypeFor[ConfigPlace](),
		"PipelineConfigCompared": reflect.TypeFor[ConfigCompared](),

		"RestartPlan":         reflect.TypeFor[RestartPlan](),
		"RestartPlanWorkflow": reflect.TypeFor[RestartPlanWorkflow](),
		"RestartPlanNote":     reflect.TypeFor[RestartPlanNote](),
		"RestartPlanStep":     reflect.TypeFor[RestartPlanStep](),
	} {
		def, ok := contract.Definitions[name]
		require.True(t, ok, "the contract has %s", name)
		assert.Equal(t, slices.Sorted(maps.Keys(def.Properties)), jsonNames(ty), "%s and %s", name, ty)
	}
}

// jsonNames are the sorted JSON names of the fields of a struct.
func jsonNames(ty reflect.Type) []string {
	var out []string
	for _, f := range reflect.VisibleFields(ty) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "-" && name != "" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// The routes of MCP the SDK names are those of the contract.
func TestMCPPathsInContract(t *testing.T) {
	data, err := os.ReadFile(contractFile)
	require.NoError(t, err)
	var contract struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(data, &contract))
	// the paths of the contract are below /api
	for _, path := range []string{MCPPath, MCPReadOnlyPath} {
		assert.Contains(t, contract.Paths, strings.TrimPrefix(path, "/api"), path)
	}
}

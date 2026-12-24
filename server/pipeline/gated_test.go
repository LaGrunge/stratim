// Copyright 2024 Woodpecker Authors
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

package pipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

func TestSetGatedState(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		set           []model.SettingsPatch
		pipeline      *model.Pipeline
		expectBlocked bool
	}{
		{
			name: "by-pass for cron",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents)},
			pipeline: &model.Pipeline{
				Event: model.EventCron,
			},
			expectBlocked: false,
		},
		{
			name: "by-pass for manual pipeline",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents)},
			pipeline: &model.Pipeline{
				Event: model.EventManual,
			},
			expectBlocked: false,
		},
		{
			name: "require approval for fork PRs",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalForks)},
			pipeline: &model.Pipeline{
				Event:    model.EventPull,
				FromFork: true,
			},
			expectBlocked: true,
		},
		{
			name: "require approval for PRs",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalPullRequests)},
			pipeline: &model.Pipeline{
				Event:    model.EventPull,
				FromFork: false,
			},
			expectBlocked: true,
		},
		{
			name: "require approval for edited PRs",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalPullRequests)},
			pipeline: &model.Pipeline{
				Event:    model.EventPullMetadata,
				FromFork: false,
			},
			expectBlocked: true,
		},
		{
			name: "require approval for everything",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents)},
			pipeline: &model.Pipeline{
				Event: model.EventPush,
			},
			expectBlocked: true,
		},
		{
			name: "require approval for everything with allowed user",
			set:  []model.SettingsPatch{model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents), model.ApprovalNeverFor.Patch([]string{"user"})},
			pipeline: &model.Pipeline{
				Event:  model.EventPush,
				Author: "user",
			},
			expectBlocked: false,
		},
	}

	for _, tt := range testCases {
		is := storetest.InForce(t, tt.set...)
		setApprovalState(is, tt.pipeline)
		assert.Equal(t, tt.expectBlocked, tt.pipeline.Status == model.StatusBlocked)
		if tt.expectBlocked {
			assert.Equal(t, &model.PipelineApproval{RequiredFor: model.ApprovalRequiredFor.In(is), Level: model.SettingsRepo}, tt.pipeline.Approval, tt.name)
		} else {
			assert.Nil(t, tt.pipeline.Approval, tt.name)
		}
	}
}

// TestApprovalLevel: a pipeline that waits tells which level had it wait.
func TestApprovalLevel(t *testing.T) {
	stored, err := model.ApprovalRequiredFor.Patch(model.RequireApprovalAllEvents).Apply("")
	require.NoError(t, err)
	for _, level := range []model.SettingsLevel{model.SettingsRepo, model.SettingsOrg, model.SettingsDefault} {
		levels := []model.LevelSettings{
			{Level: model.SettingsRepo, ID: 1},
			{Level: model.SettingsOrg, ID: 2},
		}
		for i := range levels {
			if levels[i].Level == level {
				levels[i].Settings, err = model.ReadSettings(level, stored)
				require.NoError(t, err)
			}
		}
		// by default those from forks wait
		p := &model.Pipeline{Event: model.EventPull, FromFork: true}
		setApprovalState(model.ResolveSettings(levels), p)
		require.NotNil(t, p.Approval, level)
		assert.Equal(t, level, p.Approval.Level)
	}
}

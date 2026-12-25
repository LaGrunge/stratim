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

package pipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

func TestAsDeployment(t *testing.T) {
	by := &model.User{Login: "deployer", Avatar: "a.png", Email: "d@example.com"}
	const (
		commit     = "https://github.com/o/r/commit/abc"
		deployment = "https://api.github.com/repos/o/r/deployments/5"
	)
	for name, tt := range map[string]struct {
		event     model.WebhookEvent
		url, want string
	}{
		"of a push":                           {model.EventPush, commit, commit},
		"of a deployment the forge asked for": {model.EventDeploy, deployment, ""},
	} {
		p := &model.Pipeline{Event: tt.event, ForgeURL: tt.url, Author: "x", Sender: "x", SelectedWorkflow: "build", Commit: "abc"}
		AsDeployment(p, by)
		assert.Equal(t, &model.Pipeline{
			Event: model.EventDeploy, ForgeURL: tt.want, Commit: "abc",
			Author: "deployer", Sender: "deployer", Avatar: "a.png", Email: "d@example.com",
		}, p, name)
	}
}

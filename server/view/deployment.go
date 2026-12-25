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

package view

import (
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// DeploymentView is what a deployment deploys to.
type DeploymentView struct {
	To   string `json:"to"`
	Task string `json:"task,omitempty"`
} //	@name	DeploymentView

func deploymentOf(p *model.Pipeline) *DeploymentView {
	if p.Event != model.EventDeploy {
		return nil
	}
	return &DeploymentView{To: p.DeployTo, Task: p.DeployTask}
}

// Deployable refuses the deployment of a pipeline of a fork, and of one that did not pass,
// over each API.
func Deployable(p *model.Pipeline) error {
	if err := ofFork(p); err != nil {
		return err
	}
	if p.Status != model.StatusSuccess {
		return Errorf(Conflict, "#%d did not pass: only a pipeline that passed can be deployed", p.Number)
	}
	return nil
}

func ofFork(p *model.Pipeline) error {
	if p.FromFork {
		return Errorf(Conflict, "#%d is of a fork: a pipeline of a fork cannot be deployed", p.Number)
	}
	return nil
}

// RestartOfDeployment refuses the restart of a deployment by who could not deploy it: with
// a bot token, in a repo that allows no deployments, or of a fork. That the user may push
// is for the caller to check. Of another pipeline it reads nothing.
func RestartOfDeployment(st store.Store, repo *model.Repo, p *model.Pipeline, bot *model.BotToken) error {
	if p.Event != model.EventDeploy {
		return nil
	}
	is, deploys := "a deployment", "is a deployment"
	if p.DeployTo != "" {
		is, deploys = "a deployment to "+p.DeployTo, "deploys to "+p.DeployTo
	}
	if bot != nil {
		return Errorf(Forbidden, "a bot token cannot restart a deployment: #%d %s. Somebody who may push to the repo has to restart it.", p.Number, deploys)
	}
	if err := ofFork(p); err != nil {
		return err
	}
	settings, err := store.SettingsOf(st, repo)
	if err != nil {
		return err
	}
	if !model.AcceptDeployments.In(settings) {
		return Errorf(Conflict, "#%d is %s, and the repo does not allow deployments. "+
			"Who administers the repo can allow them in its settings.", p.Number, is)
	}
	return nil
}

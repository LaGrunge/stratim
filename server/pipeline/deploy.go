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

import "go.woodpecker-ci.org/woodpecker/v3/server/model"

// AsDeployment turns the pipeline, read to be restarted, into a deployment by the user:
// its restart is one, of the same commit and config. Where to is for the caller to set.
func AsDeployment(p *model.Pipeline, by *model.User) {
	if p.Event == model.EventDeploy {
		// the forge knows a deployment by its address: this is another one
		p.ForgeURL = ""
	}
	p.Event = model.EventDeploy
	// it is of whoever deploys, not of the author of the pipeline
	p.Author, p.Sender, p.Avatar, p.Email = by.Login, by.Login, by.Avatar, by.Email
	// a workflow picked for a manual run must not narrow the deployment
	p.SelectedWorkflow = ""
}

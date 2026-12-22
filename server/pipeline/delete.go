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
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Delete deletes the pipeline of the repo: the one way to, as the pull request
// it was of has another newest one then.
func Delete(_store store.Store, repo *model.Repo, pipeline *model.Pipeline) error {
	if err := _store.DeletePipeline(pipeline); err != nil {
		return err
	}
	if pulls := server.Config.Services.Pulls; pulls != nil {
		pulls.Refold(repo, pipeline)
	}
	return nil
}

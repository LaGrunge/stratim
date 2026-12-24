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
	"slices"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// secretAsksToRead is what a build of the pipeline is to tell of the secrets its config
// asks for once it is not blocked; nil when that is not the whole config the branch has now: that of a pull
// request or one that waits for an approval is only proposed, a tag or a deployment may
// be of an old commit, a selected workflow is read alone.
func secretAsksToRead(pipeline *model.Pipeline, fetchErr error) *builder.SecretAsks {
	ofBranch := []model.WebhookEvent{model.EventPush, model.EventCron, model.EventManual}
	if fetchErr != nil || pipeline.Branch == "" || pipeline.SelectedWorkflow != "" ||
		pipeline.Status == model.StatusBlocked || !slices.Contains(ofBranch, pipeline.Event) {
		return nil
	}
	return &builder.SecretAsks{}
}

func withSecretAsks(asks *builder.SecretAsks) func(*builder.PipelineBuilder) error {
	return func(b *builder.PipelineBuilder) error {
		b.SecretAsks = asks
		return nil
	}
}

// keepSecretAsks stores what was read, for the lists of secrets to tell who asks for
// each. They do without it if that fails. Gone tells that the pipeline is deleted, as
// nothing in it is to run.
func keepSecretAsks(s store.Store, repo *model.Repo, pipeline *model.Pipeline, read *builder.SecretAsks, extended, gone bool) {
	if read == nil || !read.Read {
		return
	}
	if len(pipeline.AdditionalVariables) > 0 && (read.ReadsVariables || read.NamesVary) {
		return // others than those of a push, which may ask for others
	}
	asks := &model.SecretAsks{Branch: pipeline.Branch, PipelineID: pipeline.ID, Pipeline: pipeline.Number, Created: pipeline.Created}
	if gone {
		asks.Pipeline = 0
	}
	for _, unsure := range []struct {
		is  bool
		why model.SecretAsksUnsure
	}{
		{read.ReadsVariables, model.SecretAsksVariables},
		{read.NamesVary, model.SecretAsksNames},
		{read.Broken, model.SecretAsksBroken},
		{extended, model.SecretAsksExtension},
	} {
		if unsure.is {
			asks.Unsure = append(asks.Unsure, unsure.why)
		}
	}
	for _, ask := range read.All() {
		if last := len(asks.Asks) - 1; last >= 0 && asks.Asks[last].Secret == ask.Secret && asks.Asks[last].Workflow == ask.Workflow {
			asks.Asks[last].Steps = append(asks.Asks[last].Steps, ask.Step)
			continue
		}
		asks.Asks = append(asks.Asks, model.SecretAsk{Secret: ask.Secret, Workflow: ask.Workflow, Steps: []string{ask.Step}})
	}
	if err := s.SecretAsksPut(repo, asks); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot keep which secrets the config asks for")
	}
}

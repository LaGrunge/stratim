// Copyright 2022 Woodpecker Authors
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
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Decline ends a blocked pipeline: it does not run. The error is an *ErrConflict
// if it does not wait for an approval any more, given then as it is stored now.
func Decline(ctx context.Context, store store.Store, blocked *model.Pipeline, user *model.User, repo *model.Repo) (*model.Pipeline, error) {
	if blocked.Status != model.StatusBlocked {
		return decided(store, blocked)
	}
	declined := *blocked
	declined.Status, declined.Reviewer, declined.Reviewed = model.StatusDeclined, user.Login, time.Now().Unix()
	won, err := store.PipelineDecline(&declined)
	if err != nil {
		return nil, err
	}
	if !won {
		return decided(store, blocked)
	}
	// the end is told as of now, not after its workflows are read
	declined.EndedAt = time.Now()

	if declined.Workflows, err = store.WorkflowGetTree(&declined); err != nil {
		log.Error().Err(err).Msg("cannot build tree from step list")
	}
	publishPipeline(ctx, &declined, repo)
	return &declined, nil
}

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
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline/line"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Approve lets a blocked pipeline run, as the reviewer allows it. It is built as
// one just created is, as the owner of the repo, and only then written: until that
// nothing of it changed, and it can be approved again.
//
// The error is an *ErrConflict if the pipeline does not wait for an approval any
// more, given then as it is stored now, if a newer one took its place, or a newer
// commit that of its own, or if the repo is Unsettled; an *ErrUnavailable if what it is built from cannot be read now.
func Approve(ctx context.Context, store store.Store, blocked *model.Pipeline, reviewer *model.User, repo *model.Repo) (*model.Pipeline, error) {
	if blocked.Status != model.StatusBlocked {
		return decided(store, blocked)
	}
	if err := Unsettled(repo); err != nil {
		return nil, err
	}
	is, err := settingsOf(store, repo)
	if err != nil {
		return nil, err
	}
	if newer, err := line.Newer(store, repo, is, blocked); err != nil {
		return nil, err
	} else if newer != nil {
		return nil, &ErrConflict{Msg: fmt.Sprintf("#%d is newer and takes its place: approve or decline that one", newer.Number)}
	}

	defer hold(blocked.ID)()

	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		msg := fmt.Sprintf("failure to load forge for repo '%s'", repo.FullName)
		log.Error().Err(err).Str("repo", repo.FullName).Msg(msg)
		return nil, errors.New(msg)
	}
	owner, err := store.GetUser(repo.UserID)
	if err != nil {
		return nil, fmt.Errorf("failure to find repo owner via id '%d': %w", repo.UserID, err)
	}
	forge.Refresh(ctx, _forge, store, owner)
	if err := stillTheHead(ctx, _forge, owner, repo, blocked); err != nil {
		return nil, err
	}

	// fetch the pipeline file from the database
	configs, err := store.ConfigsForPipeline(blocked.ID)
	if err != nil {
		msg := fmt.Sprintf("failure to get pipeline config for %s", repo.FullName)
		log.Error().Err(err).Msg(msg)
		return nil, ErrNotFound{Msg: msg}
	}
	var yamls []*forge_types.FileMeta
	for _, y := range configs {
		yamls = append(yamls, &forge_types.FileMeta{Data: y.Data, Name: y.Name})
	}

	// the state of the workflows and steps is that of the pipeline
	approved := *blocked
	approved.Status, approved.Reviewer, approved.Reviewed = model.StatusPending, reviewer.Login, time.Now().Unix()

	if err := reloadOpenPushes(store, repo, &approved); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot approve a pipeline")
		return nil, err
	}

	asks := secretAsksToRead(&approved, nil)
	items, parseErr := parsePipeline(ctx, _forge, store, &approved, owner, repo, is, yamls, nil, withSecretAsks(asks))
	if away, ok := errors.AsType[*errUnavailable](parseErr); ok {
		log.Error().Err(away).Str("repo", repo.FullName).Msg("cannot approve a pipeline")
		return nil, away.toRequest()
	}
	broken := handleParseErrors(&approved, parseErr)
	if !broken && len(items) == 0 {
		return nil, &ErrConflict{Msg: "the config of the pipeline selects none of its workflows any more"}
	}

	var workflows []*model.Workflow
	if !broken {
		enrichPipelineItemSteps(items, repo)
		workflows = workflowsFromPipelineBuilder(&approved, items)
	}
	won, err := store.PipelineApprove(&approved, workflows)
	if err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msgf("cannot write that pipeline %s#%d is approved", repo.FullName, approved.Number)
		return nil, err
	}
	if !won {
		return decided(store, blocked)
	}
	if asks != nil {
		keepSecretAsks(store, repo, &approved, asks, config.Extended(server.Config.Services.Manager.ConfigServiceOf(is)), false)
	}
	if broken {
		if err := updatePipelineWithErr(ctx, store, &approved, repo, parseErr); err != nil {
			log.Error().Err(err).Msgf("error setting error status of pipeline for %s#%d after approval", repo.FullName, approved.Number)
		}
		return &approved, nil // its errors tell why it does not run
	}
	approved.Workflows = workflows
	setPipelineItemWorkflowIDs(items, workflows)
	publishPipeline(ctx, &approved, repo)

	started, err := start(ctx, _forge, store, &approved, owner, repo, is, items)
	if err != nil {
		log.Error().Err(err).Msgf("failure to start pipeline %s#%d after approval", repo.FullName, approved.Number)
		if err := failUnstartedPipeline(context.WithoutCancel(ctx), store, &approved, repo, err); err != nil {
			return nil, fmt.Errorf("cannot end pipeline %s#%d: %w", repo.FullName, approved.Number, err)
		}
		return &approved, nil // as above
	}

	// approved, the config of a push to the default branch says which crons
	// the workflows have, unless a newer one's did already. The forge is asked
	// for it, so the pipeline is started before.
	if warnings := reconcileCrons(ctx, store, _forge, owner, repo, started, yamls); len(warnings) > 0 {
		started.Errors = append(started.Errors, warnings...)
		if _, err := store.PipelineErrorsUpdate(started); err != nil {
			log.Error().Err(err).Msgf("cannot write the warnings of pipeline %s#%d", repo.FullName, started.Number)
		}
	}
	return started, nil
}

// decided reads the pipeline again and tells what became of it, as it does not
// wait for an approval any more.
func decided(store store.Store, was *model.Pipeline) (*model.Pipeline, error) {
	p, err := store.GetPipeline(was.ID)
	if err != nil {
		return nil, err
	}
	var what string
	switch {
	case p.Status == model.StatusDeclined:
		what = p.Reviewer + " declined it already"
	case p.CancelInfo != nil && p.CancelInfo.SupersededBy != 0:
		what = fmt.Sprintf("#%d took its place", p.CancelInfo.SupersededBy)
	case p.CancelInfo != nil && p.CancelInfo.CanceledByUser != "":
		what = p.CancelInfo.CanceledByUser + " canceled it"
	case p.Reviewer != "":
		what = p.Reviewer + " approved it already"
	default:
		what = fmt.Sprintf("it is %s", p.Status)
	}
	return p, &ErrConflict{Msg: "the pipeline does not wait for an approval: " + what}
}

// maxHeadWait is how long the forge may take to tell the head of a pull request.
const maxHeadWait = 10 * time.Second

// stillTheHead refuses an approval of a commit that is not the newest of its pull
// request any more, as its forge tells it now: whether that one made a pipeline or not.
// So it does while that is not known. A closed pull request keeps its head, and the
// pipelines of that commit can be approved.
func stillTheHead(ctx context.Context, _forge forge.Forge, owner *model.User, repo *model.Repo, blocked *model.Pipeline) error {
	if !blocked.OfPull() {
		return nil
	}
	number := blocked.AnyPullNumber()
	if number == 0 || blocked.Commit == "" {
		return &ErrConflict{Msg: "it is not known which commit of which pull request this pipeline is of: it can only be declined"}
	}
	ctx, cancel := context.WithTimeout(ctx, maxHeadWait)
	defer cancel()
	head, err := forge.PullHead(ctx, _forge, owner, repo, number, blocked.Event)
	switch {
	case errors.Is(err, forge_types.ErrPullHeadUntold):
		return &ErrConflict{Msg: "the forge does not tell the newest commit of a pull request, so none of its pipelines can be approved: it can only be declined"}
	case errors.Is(err, forge_types.ErrPullRequestNotFound):
		return &ErrConflict{Msg: fmt.Sprintf("its pull request #%d is not there any more", number)}
	case err != nil:
		log.Error().Err(err).Str("repo", repo.FullName).Msgf("cannot read the head of pull request %d, to approve a pipeline", number)
		return (&errUnavailable{cause: err, told: fmt.Sprintf("the forge does not tell now what the newest commit of pull request #%d is", number)}).toRequest()
	case head == "":
		return &ErrUnavailable{Msg: "the forge did not tell the head of the pull request: try again", RetryAfter: askAgainAfter}
	case blocked.IsCommit(head):
		return nil
	}
	return &ErrConflict{Msg: fmt.Sprintf("pull request #%d has a newer commit, %.7s: this pipeline is of %.7s, and only one of the newest commit can be approved", number, head, blocked.Commit)}
}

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

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/constraint"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// CreateOption changes how Create creates a pipeline.
type CreateOption func(*createOptions)

type createOptions struct {
	beforeStore func() error
	onStored    func(*model.Pipeline)
	stoppable   bool
}

// Stoppable has Create return the error of its context once that ended while the
// config was read, not store it as one of the config: the pipeline is left as it
// is, for the caller to drop (DropUnstarted).
func Stoppable() CreateOption {
	return func(o *createOptions) { o.stoppable = true }
}

// BeforeStore has Create call fn right before it stores the pipeline, and store
// none but return the error if fn gives one.
func BeforeStore(fn func() error) CreateOption {
	return func(o *createOptions) { o.beforeStore = fn }
}

// OnStored has Create call fn once the pipeline is stored, before its
// config is fetched: what made it can tell it made it, should it stop before
// Create returns. A pipeline filtered after is deleted.
func OnStored(fn func(*model.Pipeline)) CreateOption {
	return func(o *createOptions) { o.onStored = fn }
}

// Create a new pipeline and start it.
func Create(ctx context.Context, _store store.Store, repo *model.Repo, pipeline *model.Pipeline, opts ...CreateOption) (*model.Pipeline, error) {
	var options createOptions
	for _, opt := range opts {
		opt(&options)
	}
	if err := Unsettled(repo); err != nil {
		return nil, err
	}

	repoUser, err := _store.GetUser(repo.UserID)
	if err != nil {
		msg := fmt.Sprintf("failure to find repo owner via id '%d'", repo.UserID)
		log.Error().Err(err).Str("repo", repo.FullName).Msg(msg)
		return nil, errors.New(msg)
	}

	if constraint.IsSkipCommitMessage(metadata.Event(pipeline.Event), pipeline.Message) {
		ref := pipeline.Commit
		if len(ref) == 0 {
			ref = pipeline.Ref
		}
		log.Debug().Str("repo", repo.FullName).Msgf("ignoring pipeline as skip-ci was found in the commit (%s) message '%s'", ref, pipeline.Message)
		keepUnrun(_store, repo, pipeline, false)
		return nil, ErrFiltered
	}

	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		msg := fmt.Sprintf("failure to load forge for repo '%s'", repo.FullName)
		log.Error().Err(err).Str("repo", repo.FullName).Msg(msg)
		return nil, errors.New(msg)
	}

	// read once: the pipeline is made by one state of them
	is, err := store.SettingsOf(_store, repo)
	if err != nil {
		return nil, err
	}

	// If the repoUser has a refresh token, the current access token
	// may be stale. Therefore, we should refresh prior to dispatching
	// the pipeline.
	forge.Refresh(ctx, _forge, _store, repoUser)

	// update some pipeline fields
	pipeline.RepoID = repo.ID
	pipeline.Status = model.StatusCreated
	pipeline.Version = version.String()
	setApprovalState(is, pipeline)
	if scopesPaths(repo, pipeline) {
		pipeline.PathScope = unsettledScope(pipeline)
	}
	if options.beforeStore != nil {
		if err := options.beforeStore(); err != nil {
			return nil, err
		}
	}
	err = _store.CreatePipeline(pipeline)
	if err != nil {
		msg := fmt.Errorf("failed to save pipeline for %s", repo.FullName)
		log.Error().Str("repo", repo.FullName).Err(err).Msg(msg.Error())
		return nil, msg
	}
	defer hold(pipeline.ID)()
	if options.onStored != nil {
		options.onStored(pipeline)
	}
	if err := settlePathScope(_store, repo, pipeline); err != nil {
		log.Error().Str("repo", repo.FullName).Err(err).Msg("failed to tell what the path filters of a pipeline count")
		return nil, updatePipelineWithErr(ctx, _store, pipeline, repo, err)
	}

	// fetch the pipeline file from the forge
	configService := server.Config.Services.Manager.ConfigServiceOf(is)
	forgeYamlConfigs, configFetchErr := configService.Fetch(ctx, _forge, repoUser, repo, model.ConfigFile.In(is), pipeline, nil, false)
	if options.stoppable && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch {
	case errors.Is(configFetchErr, &forge_types.ErrConfigNotFound{}):
		log.Debug().Str("repo", repo.FullName).Err(configFetchErr).Msgf("cannot find config '%s' in '%s' with user: '%s'", model.ConfigFile.In(is), pipeline.Ref, repoUser.Login)
		// no config changes no crons: a forge answers so for a token that
		// lost access too
		keepUnrun(_store, repo, pipeline, false)
		if err := Delete(_store, repo, pipeline); err != nil {
			log.Error().Str("repo", repo.FullName).Err(err).Msg("failed to delete pipeline without config")
		}

		return nil, ErrNoConfig
	case configFetchErr != nil && forgeYamlConfigs != nil:
		// unexpected status code from config endpoint - using previous config as fallback
		log.Warn().Str("repo", repo.FullName).Err(configFetchErr).Msgf("error while fetching config '%s' in '%s' with user: '%s', will fallback to old config", model.ConfigFile.In(is), pipeline.Ref, repoUser.Login)
	case configFetchErr != nil:
		// error while fetching config - not using the old config
		log.Error().Str("repo", repo.FullName).Err(configFetchErr).Msgf("error while fetching config '%s' in '%s' with user: '%s', and did not get any config", model.ConfigFile.In(is), pipeline.Ref, repoUser.Login)
		return nil, updatePipelineWithErr(ctx, _store, pipeline, repo, fmt.Errorf("could not load config from forge: %w", configFetchErr))
	}

	// persist the pipeline config for historical correctness, restarts, etc
	var configs []*model.Config
	for _, forgeYamlConfig := range forgeYamlConfigs {
		config, err := findOrPersistPipelineConfig(_store, pipeline, forgeYamlConfig)
		if err != nil {
			msg := fmt.Sprintf("failed to find or persist pipeline config for %s", repo.FullName)
			log.Error().Err(err).Msg(msg)
			return nil, errors.New(msg)
		}
		configs = append(configs, config)
	}
	// link pipeline to persisted configs
	if err := linkPipelineConfigs(_store, configs, pipeline.ID); err != nil {
		msg := fmt.Sprintf("failed to find or persist pipeline config for %s", repo.FullName)
		log.Error().Err(err).Msg(msg)
		return nil, errors.New(msg)
	}

	asks := secretAsksToRead(pipeline, configFetchErr)
	currentPipeline, pipelineItems, parseErr, err := createPipelineItems(ctx, _forge, _store, pipeline, repoUser, repo, is, forgeYamlConfigs, nil,
		withSecretAsks(asks))
	*pipeline = *currentPipeline
	if options.stoppable && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	keepSecretAsks(_store, repo, pipeline, asks, config.Extended(configService),
		err == nil && len(pipelineItems) == 0 && !pipeline_errors.HasBlockingErrors(parseErr))
	if handleParseErrors(pipeline, parseErr) {
		log.Debug().Str("repo", repo.FullName).Err(parseErr).Msg("failed to parse yaml")
		return pipeline, updatePipelineWithErr(ctx, _store, pipeline, repo, parseErr)
	}
	if err != nil {
		return nil, fmt.Errorf("createPipelineItems failed: %w", err)
	}

	// the config of the default branch, if any and once it parses, says which crons
	// its workflows have. A pipeline with no workflow to run is deleted
	// below: its warnings reach the server's log only.
	if configFetchErr == nil {
		pipeline.Errors = append(pipeline.Errors, reconcileCrons(ctx, _store, _forge, repoUser, repo, pipeline, forgeYamlConfigs)...)
	}

	if len(pipelineItems) == 0 {
		log.Debug().Str("repo", repo.FullName).Msg(ErrFiltered.Error())
		keepUnrun(_store, repo, pipeline, true)
		if err := Delete(_store, repo, pipeline); err != nil {
			log.Error().Str("repo", repo.FullName).Err(err).Msg("failed to delete empty pipeline")
		}

		if len(forgeYamlConfigs) == 0 {
			return nil, ErrNoConfig
		}
		if pipeline.NeverRuns {
			return nil, ErrNeverRuns
		}
		return nil, ErrFiltered
	}

	publishPipeline(ctx, pipeline, repo)

	if pipeline.Status == model.StatusBlocked {
		return pipeline, nil
	}

	if err := updatePipelinePending(ctx, _store, pipeline, repo); err != nil {
		return nil, err
	}

	pipeline, err = start(ctx, _forge, _store, pipeline, repoUser, repo, is, pipelineItems)
	if err != nil {
		msg := fmt.Sprintf("failed to start pipeline for %s", repo.FullName)
		log.Error().Err(err).Msg(msg)
		return nil, errors.New(msg)
	}

	return pipeline, nil
}

func updatePipelineWithErr(ctx context.Context, _store store.Store, pipeline *model.Pipeline, repo *model.Repo, err error) error {
	_pipeline, err := UpdateToStatusError(ctx, _store, *pipeline, err)
	if err != nil {
		return err
	}
	// update value in ref
	*pipeline = *_pipeline

	publishPipeline(ctx, pipeline, repo)

	return nil
}

func updatePipelinePending(ctx context.Context, _store store.Store, pipeline *model.Pipeline, repo *model.Repo) error {
	_pipeline, err := UpdateToStatusPending(_store, *pipeline)
	if err != nil {
		return err
	}
	// update value in ref
	*pipeline = *_pipeline

	publishPipeline(ctx, pipeline, repo)

	return nil
}

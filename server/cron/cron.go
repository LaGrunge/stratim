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

package cron

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

const (
	// Specifies the interval woodpecker checks for new crons to exec.
	checkTime = time.Minute

	// Specifies the batch size of crons to retrieve per check from database.
	checkItems = 10
)

// Run starts the cron scheduler loop. The pipelines it creates get ctx:
// what it carries (the server's end of workflows, for the cancel of
// previous pipelines) reaches them.
func Run(ctx context.Context, store store.Store) error {
	// the runs started are waited for: a stopping server closes the store
	// after Run returns
	var runs sync.WaitGroup
	defer runs.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(checkTime):
			runs.Go(func() { RunDue(ctx, store, time.Now()) })
		}
	}
}

// RunDue runs the crons due at now, and those that could not start and are to be
// tried again, as Run does every checkTime.
func RunDue(ctx context.Context, store store.Store, now time.Time) {
	log.Trace().Msg("cron: fetch next crons")

	r := &round{store: store, now: now, began: time.Now()}
	crons, err := store.CronListNextExecute(now.Unix(), checkItems)
	if err != nil {
		log.Error().Err(err).Int64("now", now.Unix()).Msg("obtain cron list")
		return
	}
	for _, cron := range crons {
		if err := r.start(ctx, cron); err != nil {
			log.Error().Err(err).Int64("cronID", cron.ID).Msg("run cron failed")
		}
	}

	crons, err = store.CronListRetry(now.Unix(), checkItems)
	if err != nil {
		log.Error().Err(err).Int64("now", now.Unix()).Msg("obtain list of crons to try again")
		return
	}
	for _, cron := range crons {
		if err := r.retry(ctx, cron); err != nil {
			log.Error().Err(err).Int64("cronID", cron.ID).Msg("run cron again failed")
		}
	}
}

// CalcNewNext parses a cron string and calculates the next exec time based on it.
func CalcNewNext(schedule, tzLoc string, now time.Time) (time.Time, error) {
	return model.NextAfter(schedule, tzLoc, now)
}

// CreatePipeline gives the pipeline of a run of the cron that was due at due, not
// stored. Its errors tell why the cron cannot start (missedError).
func CreatePipeline(ctx context.Context, store store.Store, cron *model.Cron, due int64) (*model.Repo, *model.Pipeline, error) {
	repo, err := store.GetRepo(cron.RepoID)
	if err != nil {
		return nil, nil, missed(model.CronMissedStore, err)
	}
	if err := pipeline.Unsettled(repo); err != nil {
		return nil, nil, missed(model.CronMissedUnsettled, err)
	}

	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		return nil, nil, missed(model.CronMissedForge, err)
	}

	branch := cron.Branch
	if branch == "" {
		// fallback to the repos default branch
		branch = repo.Branch
	}

	repoUser, err := store.GetUser(repo.UserID)
	if errors.Is(err, store_types.ErrRecordNotExist) {
		return nil, nil, missed(model.CronMissedOwner, err)
	}
	if err != nil {
		return nil, nil, missed(model.CronMissedStore, err)
	}

	// If the forge has a refresh token, the current access token
	// may be stale. Therefore, we should refresh prior to dispatching
	// the pipeline.
	forge.Refresh(ctx, _forge, store, repoUser)

	commit, err := _forge.BranchHead(ctx, repoUser, repo, branch)
	switch {
	case errors.Is(err, forge_types.ErrTokenRefused):
		return nil, nil, missed(model.CronMissedToken, err)
	case errors.Is(err, forge_types.ErrRepoNotFound):
		return nil, nil, missed(model.CronMissedRepo, err)
	case errors.Is(err, forge_types.ErrBranchNotFound):
		return nil, nil, missed(model.CronMissedBranch, err)
	case err != nil:
		return nil, nil, missed(model.CronMissedForge, err)
	case commit == nil:
		return nil, nil, missed(model.CronMissedForge, errors.New("the forge told no head of the branch"))
	}

	return repo, &model.Pipeline{
		Event:               model.EventCron,
		Commit:              commit.SHA,
		Ref:                 "refs/heads/" + branch,
		Branch:              branch,
		Timestamp:           due,
		Cron:                cron.Name,
		ForgeURL:            commit.ForgeURL,
		AdditionalVariables: cron.Variables,
		// a cron of a workflow's config runs that workflow
		SelectedWorkflow: cron.Workflow,
	}, nil
}

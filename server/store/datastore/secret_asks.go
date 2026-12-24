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

package datastore

import (
	"errors"
	"maps"
	"slices"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) SecretAsksPut(repo *model.Repo, asks *model.SecretAsks) error {
	asks.RepoID = repo.ID
	if err := asks.Keyed(); err != nil {
		return err
	}
	return retryWrite(func() error {
		update := func() (int64, error) {
			return s.engine.Where("repo_id = ? AND branch_key = ? AND pipeline_id < ?", repo.ID, asks.BranchKey, asks.PipelineID).
				Cols("pipeline_id", "pipeline", "created", "unsure", "asks_key", "asks").Update(asks)
		}
		if n, err := update(); err != nil || n > 0 {
			return err
		}
		asks.ID = 0
		_, err := s.engine.Insert(asks)
		if errors.Is(wrapInsert(0, err), types.ErrInsertDuplicateDetected) {
			// a newer pipeline wrote it before, or an older one just now
			_, err = update()
			return err
		}
		if err != nil {
			return err
		}
		return s.pruneSecretAsks(repo)
	})
}

// pruneSecretAsks empties what is kept of the branches built longest ago. That there
// are such stays known, for nobody to be told then that no step asks for a secret.
func (s storage) pruneSecretAsks(repo *model.Repo) error {
	var older []*model.SecretAsks
	if err := s.engine.Cols("id", "branch", "asks_key", "pipeline_id").Where("repo_id = ?", repo.ID).Desc("pipeline_id").
		Limit(perPage, model.MaxSecretAsks).Find(&older); err != nil {
		return err
	}
	var ids []int64
	for _, asks := range older {
		if asks.Branch != repo.Branch && asks.AsksKey != "" {
			ids = append(ids, asks.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// one built meanwhile is not old any more
	_, err := s.engine.In("id", ids).And("pipeline_id <= ?", older[0].PipelineID).Cols("unsure", "asks_key", "asks").
		Update(&model.SecretAsks{Unsure: []model.SecretAsksUnsure{model.SecretAsksBranches}})
	return err
}

// SecretAsksForget drops what is kept of a branch that was deleted at the time.
func (s storage) SecretAsksForget(repo *model.Repo, branch string, at int64) error {
	return retryWrite(func() error {
		_, err := s.engine.Where("repo_id = ? AND branch_key = ? AND created <= ?", repo.ID, model.SecretAsksBranchKey(branch), at).
			Delete(new(model.SecretAsks))
		return err
	})
}

// SecretAsks are what is kept of the branches built last, one more than are to be told,
// and of the default branch.
func (s storage) SecretAsks(repo *model.Repo) ([]*model.SecretAsks, error) {
	var all []*model.SecretAsks
	if err := s.engine.Omit("asks").Where("repo_id = ?", repo.ID).Desc("pipeline_id").Limit(model.MaxSecretAsks + 1).Find(&all); err != nil || len(all) == 0 {
		return nil, err
	}
	if len(all) > model.MaxSecretAsks && !slices.ContainsFunc(all, func(asks *model.SecretAsks) bool { return asks.Branch == repo.Branch }) {
		if err := s.engine.Omit("asks").Where("repo_id = ? AND branch_key = ?", repo.ID, model.SecretAsksBranchKey(repo.Branch)).Find(&all); err != nil {
			return nil, err
		}
	}
	// what branches ask for alike is read once
	first := make(map[string]int64)
	for _, asks := range all {
		if _, ok := first[asks.AsksKey]; !ok {
			first[asks.AsksKey] = asks.ID
		}
	}
	read, err := s.secretAsksOf(slices.Collect(maps.Values(first)))
	if err != nil {
		return nil, err
	}
	byKey := make(map[string][]model.SecretAsk, len(read))
	for _, asks := range read {
		byKey[asks.AsksKey] = asks.Asks
	}
	// a pipeline made meanwhile may have written others: those are as they are now
	var changed []int64
	for _, asks := range all {
		var ok bool
		if asks.Asks, ok = byKey[asks.AsksKey]; !ok {
			changed = append(changed, asks.ID)
		}
	}
	if len(changed) == 0 {
		return all, nil
	}
	if read, err = s.secretAsksOf(changed); err != nil {
		return nil, err
	}
	for _, now := range read {
		*all[slices.IndexFunc(all, func(asks *model.SecretAsks) bool { return asks.ID == now.ID })] = *now
	}
	return all, nil
}

func (s storage) secretAsksOf(ids []int64) ([]*model.SecretAsks, error) {
	var some []*model.SecretAsks
	return some, s.engine.In("id", ids).Find(&some)
}
